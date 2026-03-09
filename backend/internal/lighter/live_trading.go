package internal

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"io"
	"math"
	"mime/multipart"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	lighterclient "github.com/elliottech/lighter-go/client"
	lighterhttp "github.com/elliottech/lighter-go/client/http"
	lightertypes "github.com/elliottech/lighter-go/types"
	txtypes "github.com/elliottech/lighter-go/types/txtypes"
)

const (
	lighterMainnetChainID = 304
	lighterTestnetChainID = 300
)

type LiveOrderRequest struct {
	Symbol           string
	Side             string
	Type             string
	Price            float64
	HasPrice         bool
	SizeUSD          float64
	HasSizeUSD       bool
	SizeContracts    float64
	HasSizeContracts bool
	Leverage         float64
	ReduceOnly       bool
	ClientID         string
	Protection       *ProtectionOrders
}

type ProtectionOrders struct {
	StopLossPrice float64
	TakeProfit1   float64
	TakeProfit2   float64
}

type LiveOrderReceipt struct {
	Symbol                   string
	MarketID                 int
	ClientOrderIndex         int64
	TxHash                   string
	RequestedPrice           float64
	SubmittedPrice           float64
	BaseAmount               float64
	SizeUSD                  float64
	Leverage                 float64
	LeverageTxHash           string
	PredictedExecutionTimeMS int64
	VolumeQuotaRemaining     int64
	Message                  string
	ProtectionAttached       bool
	StopLossPrice            float64
	TakeProfit1              float64
}

type marketExecutionMeta struct {
	Symbol                       string
	MarketID                     int
	Status                       string
	PriceDecimals                int
	SizeDecimals                 int
	LastTradePrice               float64
	MinBaseAmount                float64
	MinQuoteAmount               float64
	DefaultInitialMarginFraction int
	MinInitialMarginFraction     int
}

type sendTxResponse struct {
	Code                     int      `json:"code"`
	Message                  string   `json:"message"`
	TxHash                   string   `json:"tx_hash"`
	TxHashes                 []string `json:"tx_hashes"`
	PredictedExecutionTimeMS int64    `json:"predicted_execution_time_ms"`
	VolumeQuotaRemaining     int64    `json:"volume_quota_remaining"`
}

type LighterLiveTrader struct {
	client         *LighterClient
	signer         *lighterclient.TxClient
	nonceClient    lighterclient.MinimalHTTPClient
	baseURL        string
	accountIndex   int64
	apiKeyIndex    uint8
	chainID        uint32
	marketSlippage float64

	mu      sync.RWMutex
	catalog map[string]marketExecutionMeta
}

func NewLighterLiveTraderFromEnv(client *LighterClient) (*LighterLiveTrader, error) {
	mode := strings.ToLower(strings.TrimSpace(os.Getenv("LIGHTER_EXECUTION_MODE")))
	if mode == "" || mode == "paper" {
		return nil, nil
	}
	if mode != "live" {
		return nil, fmt.Errorf("invalid LIGHTER_EXECUTION_MODE %q", mode)
	}

	privateKey := strings.TrimSpace(os.Getenv("LIGHTER_API_PRIVATE_KEY"))
	if privateKey == "" {
		return nil, fmt.Errorf("LIGHTER_API_PRIVATE_KEY is required for live execution")
	}

	accountIndexStr := strings.TrimSpace(os.Getenv("LIGHTER_ACCOUNT_INDEX"))
	if accountIndexStr == "" {
		return nil, fmt.Errorf("LIGHTER_ACCOUNT_INDEX is required for live execution")
	}
	accountIndex, err := strconv.ParseInt(accountIndexStr, 10, 64)
	if err != nil {
		return nil, fmt.Errorf("invalid LIGHTER_ACCOUNT_INDEX: %w", err)
	}

	apiKeyIndexStr := strings.TrimSpace(os.Getenv("LIGHTER_API_KEY_INDEX"))
	if apiKeyIndexStr == "" {
		return nil, fmt.Errorf("LIGHTER_API_KEY_INDEX is required for live execution")
	}
	apiKeyIndex64, err := strconv.ParseUint(apiKeyIndexStr, 10, 8)
	if err != nil {
		return nil, fmt.Errorf("invalid LIGHTER_API_KEY_INDEX: %w", err)
	}
	apiKeyIndex := uint8(apiKeyIndex64)

	baseURL := client.baseURL
	if baseURL == "" {
		baseURL = "https://mainnet.zklighter.elliot.ai"
	}

	chainID := uint32(envInt("LIGHTER_CHAIN_ID", 0))
	if chainID == 0 {
		chainID = inferLighterChainID(baseURL)
	}

	nonceClient := lighterhttp.NewClient(baseURL)
	if nonceClient == nil {
		return nil, fmt.Errorf("failed to initialize Lighter nonce client")
	}

	signer, err := lighterclient.CreateClient(nonceClient, privateKey, chainID, apiKeyIndex, accountIndex)
	if err != nil {
		return nil, fmt.Errorf("failed to initialize Lighter signer: %w", err)
	}
	if err := signer.Check(); err != nil {
		return nil, fmt.Errorf("failed to validate Lighter signer against API key: %w", err)
	}

	slippage := envFloat("LIGHTER_MARKET_ORDER_SLIPPAGE_PCT", 0.01)
	if slippage <= 0 {
		slippage = 0.01
	}

	return &LighterLiveTrader{
		client:         client,
		signer:         signer,
		nonceClient:    nonceClient,
		baseURL:        strings.TrimRight(baseURL, "/"),
		accountIndex:   accountIndex,
		apiKeyIndex:    apiKeyIndex,
		chainID:        chainID,
		marketSlippage: slippage,
		catalog:        map[string]marketExecutionMeta{},
	}, nil
}

func (t *LighterLiveTrader) PlaceOrder(ctx context.Context, req LiveOrderRequest) (LiveOrderReceipt, error) {
	meta, err := t.lookupMarket(ctx, req.Symbol)
	if err != nil {
		return LiveOrderReceipt{}, err
	}
	if !strings.EqualFold(meta.Status, "active") {
		return LiveOrderReceipt{}, fmt.Errorf("%s is not active", meta.Symbol)
	}

	referencePrice := req.Price
	if !req.HasPrice || referencePrice <= 0 {
		referencePrice = meta.LastTradePrice
	}
	if referencePrice <= 0 {
		return LiveOrderReceipt{}, fmt.Errorf("missing usable price for %s", meta.Symbol)
	}
	if req.Protection != nil {
		if req.ReduceOnly {
			return LiveOrderReceipt{}, fmt.Errorf("protected entry orders cannot be reduce_only")
		}
		if err := validateProtection(req.Side, referencePrice, *req.Protection); err != nil {
			return LiveOrderReceipt{}, err
		}
	}

	orderType := uint8(txtypes.LimitOrder)
	timeInForce := uint8(txtypes.GoodTillTime)
	orderExpiry := time.Now().Add(7 * 24 * time.Hour).UnixMilli()
	priceProtection := false
	submittedPrice := referencePrice

	if strings.EqualFold(req.Type, "market") {
		orderType = uint8(txtypes.MarketOrder)
		timeInForce = uint8(txtypes.ImmediateOrCancel)
		orderExpiry = txtypes.NilOrderExpiry
		submittedPrice = aggressivePrice(referencePrice, req.Side, t.marketSlippage)
		priceProtection = true
	} else if !req.HasPrice || req.Price <= 0 {
		return LiveOrderReceipt{}, fmt.Errorf("live limit orders require a positive price")
	}

	baseAmount := req.SizeContracts
	if !req.HasSizeContracts || baseAmount <= 0 {
		if !req.HasSizeUSD || req.SizeUSD <= 0 {
			return LiveOrderReceipt{}, fmt.Errorf("size_usd or size_contracts must be > 0")
		}
		baseAmount = req.SizeUSD / referencePrice
	}
	if baseAmount <= 0 {
		return LiveOrderReceipt{}, fmt.Errorf("base amount must be > 0")
	}
	if baseAmount+1e-12 < meta.MinBaseAmount {
		return LiveOrderReceipt{}, fmt.Errorf("base amount %.8f is below min_base_amount %.8f", baseAmount, meta.MinBaseAmount)
	}

	notional := baseAmount * referencePrice
	if notional+1e-9 < meta.MinQuoteAmount {
		return LiveOrderReceipt{}, fmt.Errorf("order notional %.6f is below min_quote_amount %.6f", notional, meta.MinQuoteAmount)
	}

	baseAmountScaled := scaleAmountDown(baseAmount, meta.SizeDecimals)
	if baseAmountScaled <= 0 {
		return LiveOrderReceipt{}, fmt.Errorf("scaled base amount is 0 after applying %d size decimals", meta.SizeDecimals)
	}

	priceScaled := scalePrice(submittedPrice, meta.PriceDecimals, req.Side, strings.EqualFold(req.Type, "market"))
	if priceScaled <= 0 {
		return LiveOrderReceipt{}, fmt.Errorf("scaled price is 0 after applying %d price decimals", meta.PriceDecimals)
	}

	nextNonce, err := t.nonceClient.GetNextNonce(t.accountIndex, t.apiKeyIndex)
	if err != nil {
		return LiveOrderReceipt{}, fmt.Errorf("failed to fetch next nonce: %w", err)
	}

	receipt := LiveOrderReceipt{
		Symbol:           meta.Symbol,
		MarketID:         meta.MarketID,
		RequestedPrice:   referencePrice,
		SubmittedPrice:   submittedPrice,
		BaseAmount:       baseAmount,
		SizeUSD:          baseAmount * referencePrice,
		Leverage:         math.Max(req.Leverage, 1),
		ClientOrderIndex: clientOrderIndex(req.ClientID),
	}

	if req.Leverage > 0 {
		leverageNonce := nextNonce
		leverageTx, err := t.signer.GetUpdateLeverageTransaction(&lightertypes.UpdateLeverageTxReq{
			MarketIndex:           int16(meta.MarketID),
			InitialMarginFraction: leverageToInitialMarginFraction(req.Leverage, meta.MinInitialMarginFraction, meta.DefaultInitialMarginFraction),
			MarginMode:            uint8(txtypes.CrossMargin),
		}, &lightertypes.TransactOpts{Nonce: &leverageNonce})
		if err != nil {
			return LiveOrderReceipt{}, fmt.Errorf("failed to build leverage update transaction: %w", err)
		}
		leverageResp, err := t.sendTx(ctx, leverageTx, false)
		if err != nil {
			return LiveOrderReceipt{}, fmt.Errorf("failed to submit leverage update: %w", err)
		}
		receipt.LeverageTxHash = pickTxHash(leverageResp, leverageTx.GetTxHash())
		nextNonce++
	}

	orderNonce := nextNonce
	if req.Protection != nil {
		groupedReq, err := t.buildProtectedOrder(meta, req, receipt.ClientOrderIndex, baseAmountScaled, uint32(priceScaled), orderType, timeInForce, orderExpiry)
		if err != nil {
			return LiveOrderReceipt{}, err
		}
		groupedTx, err := t.signer.GetCreateGroupedOrdersTransaction(groupedReq, &lightertypes.TransactOpts{Nonce: &orderNonce})
		if err != nil {
			return LiveOrderReceipt{}, fmt.Errorf("failed to build protected grouped-order transaction: %w", err)
		}
		sendResp, err := t.sendTx(ctx, groupedTx, priceProtection)
		if err != nil {
			return LiveOrderReceipt{}, fmt.Errorf("failed to submit protected order: %w", err)
		}
		receipt.TxHash = pickTxHash(sendResp, groupedTx.GetTxHash())
		receipt.PredictedExecutionTimeMS = sendResp.PredictedExecutionTimeMS
		receipt.VolumeQuotaRemaining = sendResp.VolumeQuotaRemaining
		receipt.ProtectionAttached = true
		receipt.StopLossPrice = req.Protection.StopLossPrice
		receipt.TakeProfit1 = req.Protection.TakeProfit1
		receipt.Message = liveOrderMessage(receipt, strings.EqualFold(req.Type, "market"))
		return receipt, nil
	}

	orderTx, err := t.signer.GetCreateOrderTransaction(&lightertypes.CreateOrderTxReq{
		MarketIndex:      int16(meta.MarketID),
		ClientOrderIndex: receipt.ClientOrderIndex,
		BaseAmount:       baseAmountScaled,
		Price:            uint32(priceScaled),
		IsAsk:            sideToIsAsk(req.Side),
		Type:             orderType,
		TimeInForce:      timeInForce,
		ReduceOnly:       boolToUint8(req.ReduceOnly),
		TriggerPrice:     txtypes.NilOrderTriggerPrice,
		OrderExpiry:      orderExpiry,
	}, &lightertypes.TransactOpts{Nonce: &orderNonce})
	if err != nil {
		return LiveOrderReceipt{}, fmt.Errorf("failed to build create-order transaction: %w", err)
	}

	sendResp, err := t.sendTx(ctx, orderTx, priceProtection)
	if err != nil {
		return LiveOrderReceipt{}, fmt.Errorf("failed to submit order: %w", err)
	}
	receipt.TxHash = pickTxHash(sendResp, orderTx.GetTxHash())
	receipt.PredictedExecutionTimeMS = sendResp.PredictedExecutionTimeMS
	receipt.VolumeQuotaRemaining = sendResp.VolumeQuotaRemaining
	receipt.Message = liveOrderMessage(receipt, strings.EqualFold(req.Type, "market"))
	return receipt, nil
}

func (t *LighterLiveTrader) buildProtectedOrder(
	meta marketExecutionMeta,
	req LiveOrderRequest,
	clientOrderIndex int64,
	baseAmountScaled int64,
	priceScaled uint32,
	orderType uint8,
	timeInForce uint8,
	orderExpiry int64,
) (*lightertypes.CreateGroupedOrdersTxReq, error) {
	if req.Protection == nil {
		return nil, fmt.Errorf("missing protection config")
	}
	if req.Protection.TakeProfit2 > 0 {
		return nil, fmt.Errorf("native Lighter grouped protection currently supports one take-profit; take_profit_2 is not supported in live mode")
	}

	childExpiry := orderExpiry
	if childExpiry == txtypes.NilOrderExpiry {
		childExpiry = time.Now().Add(7 * 24 * time.Hour).UnixMilli()
	}
	exitSide := oppositeSide(req.Side)
	stopTrigger := scaleTriggerPrice(req.Protection.StopLossPrice, meta.PriceDecimals)
	takeProfitTrigger := scaleTriggerPrice(req.Protection.TakeProfit1, meta.PriceDecimals)
	if stopTrigger == 0 || takeProfitTrigger == 0 {
		return nil, fmt.Errorf("invalid scaled trigger price for protection orders")
	}

	stopPrice := uint32(scalePrice(aggressivePrice(req.Protection.StopLossPrice, exitSide, t.marketSlippage), meta.PriceDecimals, exitSide, true))
	takeProfitPrice := uint32(scalePrice(aggressivePrice(req.Protection.TakeProfit1, exitSide, t.marketSlippage), meta.PriceDecimals, exitSide, true))
	if stopPrice == 0 || takeProfitPrice == 0 {
		return nil, fmt.Errorf("invalid scaled execution price for protection orders")
	}

	return &lightertypes.CreateGroupedOrdersTxReq{
		GroupingType: uint8(txtypes.GroupingType_OneTriggersAOneCancelsTheOther),
		Orders: []*lightertypes.CreateOrderTxReq{
			{
				MarketIndex:      int16(meta.MarketID),
				ClientOrderIndex: clientOrderIndex,
				BaseAmount:       baseAmountScaled,
				Price:            priceScaled,
				IsAsk:            sideToIsAsk(req.Side),
				Type:             orderType,
				TimeInForce:      timeInForce,
				ReduceOnly:       0,
				TriggerPrice:     txtypes.NilOrderTriggerPrice,
				OrderExpiry:      orderExpiry,
			},
			{
				MarketIndex:      int16(meta.MarketID),
				ClientOrderIndex: clientOrderIndex + 1,
				BaseAmount:       txtypes.NilOrderBaseAmount,
				Price:            stopPrice,
				IsAsk:            sideToIsAsk(exitSide),
				Type:             uint8(txtypes.StopLossOrder),
				TimeInForce:      uint8(txtypes.ImmediateOrCancel),
				ReduceOnly:       1,
				TriggerPrice:     stopTrigger,
				OrderExpiry:      childExpiry,
			},
			{
				MarketIndex:      int16(meta.MarketID),
				ClientOrderIndex: clientOrderIndex + 2,
				BaseAmount:       txtypes.NilOrderBaseAmount,
				Price:            takeProfitPrice,
				IsAsk:            sideToIsAsk(exitSide),
				Type:             uint8(txtypes.TakeProfitOrder),
				TimeInForce:      uint8(txtypes.ImmediateOrCancel),
				ReduceOnly:       1,
				TriggerPrice:     takeProfitTrigger,
				OrderExpiry:      childExpiry,
			},
		},
	}, nil
}

func (t *LighterLiveTrader) lookupMarket(ctx context.Context, symbol string) (marketExecutionMeta, error) {
	key := strings.ToUpper(strings.TrimSpace(symbol))
	if key == "" {
		return marketExecutionMeta{}, fmt.Errorf("symbol is required")
	}

	t.mu.RLock()
	meta, ok := t.catalog[key]
	t.mu.RUnlock()
	if ok {
		return meta, nil
	}

	raw, err := t.client.OrderBookDetails(ctx)
	if err != nil {
		return marketExecutionMeta{}, fmt.Errorf("failed to load market catalog: %w", err)
	}

	var resp struct {
		OrderBookDetails []struct {
			Symbol                       string  `json:"symbol"`
			MarketID                     int     `json:"market_id"`
			Status                       string  `json:"status"`
			PriceDecimals                int     `json:"price_decimals"`
			SizeDecimals                 int     `json:"size_decimals"`
			LastTradePrice               float64 `json:"last_trade_price"`
			MinBaseAmount                string  `json:"min_base_amount"`
			MinQuoteAmount               string  `json:"min_quote_amount"`
			DefaultInitialMarginFraction int     `json:"default_initial_margin_fraction"`
			MinInitialMarginFraction     int     `json:"min_initial_margin_fraction"`
		} `json:"order_book_details"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return marketExecutionMeta{}, fmt.Errorf("failed to decode market catalog: %w", err)
	}

	nextCatalog := make(map[string]marketExecutionMeta, len(resp.OrderBookDetails))
	for _, market := range resp.OrderBookDetails {
		minBase, err := strconv.ParseFloat(market.MinBaseAmount, 64)
		if err != nil {
			continue
		}
		minQuote, err := strconv.ParseFloat(market.MinQuoteAmount, 64)
		if err != nil {
			continue
		}

		meta := marketExecutionMeta{
			Symbol:                       market.Symbol,
			MarketID:                     market.MarketID,
			Status:                       market.Status,
			PriceDecimals:                market.PriceDecimals,
			SizeDecimals:                 market.SizeDecimals,
			LastTradePrice:               market.LastTradePrice,
			MinBaseAmount:                minBase,
			MinQuoteAmount:               minQuote,
			DefaultInitialMarginFraction: market.DefaultInitialMarginFraction,
			MinInitialMarginFraction:     market.MinInitialMarginFraction,
		}
		nextCatalog[strings.ToUpper(market.Symbol)] = meta
	}

	t.mu.Lock()
	t.catalog = nextCatalog
	meta, ok = t.catalog[key]
	t.mu.Unlock()
	if !ok {
		return marketExecutionMeta{}, fmt.Errorf("market %s not found on Lighter", symbol)
	}
	return meta, nil
}

func (t *LighterLiveTrader) sendTx(ctx context.Context, tx txtypes.TxInfo, priceProtection bool) (sendTxResponse, error) {
	txInfo, err := tx.GetTxInfo()
	if err != nil {
		return sendTxResponse{}, fmt.Errorf("failed to encode tx info: %w", err)
	}

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	if err := writer.WriteField("tx_type", strconv.Itoa(int(tx.GetTxType()))); err != nil {
		return sendTxResponse{}, err
	}
	if err := writer.WriteField("tx_info", txInfo); err != nil {
		return sendTxResponse{}, err
	}
	if priceProtection {
		if err := writer.WriteField("price_protection", "true"); err != nil {
			return sendTxResponse{}, err
		}
	}
	if err := writer.Close(); err != nil {
		return sendTxResponse{}, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.baseURL+"/api/v1/sendTx", &body)
	if err != nil {
		return sendTxResponse{}, err
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.Header.Set("Accept", "application/json")

	resp, err := t.client.http.Do(req)
	if err != nil {
		return sendTxResponse{}, err
	}
	defer resp.Body.Close()

	payload, err := io.ReadAll(resp.Body)
	if err != nil {
		return sendTxResponse{}, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return sendTxResponse{}, fmt.Errorf("sendTx returned %d: %s", resp.StatusCode, strings.TrimSpace(string(payload)))
	}

	var out sendTxResponse
	if err := json.Unmarshal(payload, &out); err != nil {
		return sendTxResponse{}, fmt.Errorf("failed to decode sendTx response: %w", err)
	}
	if out.Code != 0 && out.Code != 200 {
		msg := strings.TrimSpace(out.Message)
		if msg == "" {
			msg = strings.TrimSpace(string(payload))
		}
		return sendTxResponse{}, fmt.Errorf("sendTx rejected transaction: %s", msg)
	}
	return out, nil
}

func inferLighterChainID(baseURL string) uint32 {
	if strings.Contains(strings.ToLower(baseURL), "testnet") {
		return lighterTestnetChainID
	}
	return lighterMainnetChainID
}

func scaleAmountDown(value float64, decimals int) int64 {
	factor := math.Pow10(decimals)
	return int64(math.Floor((value * factor) + 1e-9))
}

func scalePrice(value float64, decimals int, side string, aggressive bool) int64 {
	factor := math.Pow10(decimals)
	scaled := value * factor
	if aggressive {
		if strings.EqualFold(side, "buy") {
			return int64(math.Ceil(scaled - 1e-9))
		}
		return int64(math.Floor(scaled + 1e-9))
	}
	return int64(math.Round(scaled))
}

func aggressivePrice(referencePrice float64, side string, slippage float64) float64 {
	if strings.EqualFold(side, "buy") {
		return referencePrice * (1 + slippage)
	}
	return referencePrice * math.Max(0.01, 1-slippage)
}

func scaleTriggerPrice(value float64, decimals int) uint32 {
	scaled := scalePrice(value, decimals, "buy", false)
	if scaled <= 0 {
		return 0
	}
	return uint32(scaled)
}

func sideToIsAsk(side string) uint8 {
	if strings.EqualFold(side, "sell") {
		return 1
	}
	return 0
}

func oppositeSide(side string) string {
	if strings.EqualFold(side, "sell") {
		return "buy"
	}
	return "sell"
}

func boolToUint8(value bool) uint8 {
	if value {
		return 1
	}
	return 0
}

func leverageToInitialMarginFraction(leverage float64, minFraction int, defaultFraction int) uint16 {
	if leverage <= 0 {
		leverage = 1
	}
	fraction := int(math.Ceil(10000 / leverage))
	if fraction < minFraction {
		fraction = minFraction
	}
	if fraction <= 0 {
		fraction = defaultFraction
	}
	if fraction <= 0 {
		fraction = minFraction
	}
	return uint16(fraction)
}

func clientOrderIndex(clientID string) int64 {
	const maxClientOrderIndex = int64((1 << 48) - 1)
	if clientID == "" {
		return (time.Now().UnixMilli() % maxClientOrderIndex) + 1
	}
	if value, err := strconv.ParseInt(clientID, 10, 64); err == nil && value > 0 && value <= maxClientOrderIndex {
		return value
	}

	hasher := fnv.New64a()
	_, _ = hasher.Write([]byte(clientID))
	return int64(hasher.Sum64()%uint64(maxClientOrderIndex)) + 1
}

func pickTxHash(resp sendTxResponse, fallback string) string {
	if strings.TrimSpace(resp.TxHash) != "" {
		return strings.TrimSpace(resp.TxHash)
	}
	if len(resp.TxHashes) > 0 && strings.TrimSpace(resp.TxHashes[0]) != "" {
		return strings.TrimSpace(resp.TxHashes[0])
	}
	return strings.TrimSpace(fallback)
}

func liveOrderMessage(receipt LiveOrderReceipt, marketOrder bool) string {
	orderKind := "limit"
	if marketOrder {
		orderKind = "market"
	}
	if receipt.ProtectionAttached {
		return fmt.Sprintf(
			"live protected %s order submitted on Lighter (tx=%s, stop=%.6f, take_profit=%.6f, eta=%dms)",
			orderKind,
			receipt.TxHash,
			receipt.StopLossPrice,
			receipt.TakeProfit1,
			receipt.PredictedExecutionTimeMS,
		)
	}
	if receipt.LeverageTxHash != "" {
		return fmt.Sprintf(
			"live %s order submitted on Lighter (tx=%s, leverage_tx=%s, eta=%dms)",
			orderKind,
			receipt.TxHash,
			receipt.LeverageTxHash,
			receipt.PredictedExecutionTimeMS,
		)
	}
	return fmt.Sprintf(
		"live %s order submitted on Lighter (tx=%s, eta=%dms)",
		orderKind,
		receipt.TxHash,
		receipt.PredictedExecutionTimeMS,
	)
}

func validateProtection(side string, entry float64, protection ProtectionOrders) error {
	if protection.StopLossPrice <= 0 || protection.TakeProfit1 <= 0 {
		return fmt.Errorf("protected live orders require positive stop_loss and take_profit")
	}
	if protection.TakeProfit2 < 0 {
		return fmt.Errorf("take_profit_2 cannot be negative")
	}
	switch {
	case strings.EqualFold(side, "buy"):
		if protection.StopLossPrice >= entry {
			return fmt.Errorf("long stop_loss must be below entry reference price")
		}
		if protection.TakeProfit1 <= entry {
			return fmt.Errorf("long take_profit must be above entry reference price")
		}
	case strings.EqualFold(side, "sell"):
		if protection.StopLossPrice <= entry {
			return fmt.Errorf("short stop_loss must be above entry reference price")
		}
		if protection.TakeProfit1 >= entry {
			return fmt.Errorf("short take_profit must be below entry reference price")
		}
	default:
		return fmt.Errorf("invalid side %q", side)
	}
	return nil
}
