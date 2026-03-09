// backend/cmd/api/main.go
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	adapterlighter "github.com/SpaceCadetOG/lighter-cloud-bot/backend/adapters/lighter"
	"github.com/SpaceCadetOG/lighter-cloud-bot/backend/internal/inplay"
	internal "github.com/SpaceCadetOG/lighter-cloud-bot/backend/internal/lighter"
	"github.com/SpaceCadetOG/lighter-cloud-bot/backend/internal/livelite"
	"github.com/SpaceCadetOG/lighter-cloud-bot/backend/internal/market"
	"github.com/gorilla/websocket"
	"github.com/joho/godotenv"
)

// ---------- Account Types (positions + orders) ----------

type PositionRow struct {
	Symbol           string  `json:"symbol"`
	Side             string  `json:"side"` // "long" or "short"
	SizeUsd          float64 `json:"size_usd"`
	SizeContracts    float64 `json:"size_contracts"`
	EntryPrice       float64 `json:"entry_price"`
	MarkPrice        float64 `json:"mark_price"`
	Leverage         float64 `json:"leverage"`
	UnrealizedPnlUsd float64 `json:"unrealized_pnl_usd"`
	RealizedPnlUsd   float64 `json:"realized_pnl_usd"`
	MarginUsedUsd    float64 `json:"margin_used_usd"`
}

type AccountSummary struct {
	AccountID          string  `json:"account_id"`
	BalanceUsd         float64 `json:"balance_usd"`          // sum of collateral across all subaccts
	EquityUsd          float64 `json:"equity_usd"`           // balance + unrealized (for now same)
	UnrealizedPnlUsd   float64 `json:"unrealized_pnl_usd"`   // TODO: aggregate from positions
	RealizedPnlUsd     float64 `json:"realized_pnl_usd"`     // TODO: from PnL history
	MarginUsedUsd      float64 `json:"margin_used_usd"`      // ∑ allocated_margin (later)
	MarginAvailableUsd float64 `json:"margin_available_usd"` // equity - margin_used
	EffectiveLeverage  float64 `json:"effective_leverage"`   // equity / margin_used
	Sharpe30d          float64 `json:"sharpe_30d"`           // placeholder
}

type OrderRow struct {
	OrderID        string  `json:"order_id"`
	Symbol         string  `json:"symbol"`
	Side           string  `json:"side"`   // buy / sell
	Type           string  `json:"type"`   // market / limit
	Status         string  `json:"status"` // open / filled / cancelled
	Price          float64 `json:"price,omitempty"`
	SizeUsd        float64 `json:"size_usd,omitempty"`
	SizeContracts  float64 `json:"size_contracts,omitempty"`
	Leverage       float64 `json:"leverage"`
	ReduceOnly     bool    `json:"reduce_only"`
	ClientID       string  `json:"client_id,omitempty"`
	CreatedAtEpoch int64   `json:"created_at_epoch"`
}

// in-memory order log to drive "Working & Recent Orders" UI
var (
	orderLogMu sync.Mutex
	orderLog   []OrderRow
)

// ---------- Market Types ----------

type MarketRow struct {
	Symbol       string  `json:"symbol"`
	MarketID     int     `json:"market_id"`
	Status       string  `json:"status"`
	TakerFee     string  `json:"taker_fee"`
	MakerFee     string  `json:"maker_fee"`
	OpenInterest float64 `json:"open_interest"`

	IndexPrice   float64 `json:"index_price"`
	MarkPrice    float64 `json:"mark_price"`
	Change24hPct float64 `json:"change_24h_pct"`

	OpenInterestUsd float64 `json:"open_interest_usd"`
	Volume24hUsd    float64 `json:"volume_24h_usd"`
	FundingRate8h   float64 `json:"funding_rate_8h"`
}

type lighterMarketsResponse struct {
	Code             int         `json:"code"`
	OrderBookDetails []MarketRow `json:"order_book_details"`
}

type exchangeStat struct {
	Symbol                string  `json:"symbol"`
	LastTradePrice        float64 `json:"last_trade_price"`
	DailyPriceChange      float64 `json:"daily_price_change"`
	DailyBaseTokenVolume  float64 `json:"daily_base_token_volume"`
	DailyQuoteTokenVolume float64 `json:"daily_quote_token_volume"`
}

type exchangeStatsResponse struct {
	Code           int            `json:"code"`
	Total          int            `json:"total"`
	OrderBookStats []exchangeStat `json:"order_book_stats"`
}

type fundingRateRow struct {
	MarketID int     `json:"market_id"`
	Exchange string  `json:"exchange"`
	Symbol   string  `json:"symbol"`
	Rate     float64 `json:"rate"`
}

type fundingRatesResponse struct {
	Code         int              `json:"code"`
	FundingRates []fundingRateRow `json:"funding_rates"`
}

// ---------- Trade / Order Types ----------

type OrderRequest struct {
	Symbol        string   `json:"symbol"`
	Side          string   `json:"side"` // "buy" | "sell"
	Type          string   `json:"type"` // "market" | "limit"
	Price         *float64 `json:"price,omitempty"`
	SizeUSD       *float64 `json:"size_usd,omitempty"`
	SizeContracts *float64 `json:"size_contracts,omitempty"`
	Leverage      float64  `json:"leverage"`
	ReduceOnly    bool     `json:"reduce_only"`
	ClientID      string   `json:"client_id"`

	StopLoss    *float64 `json:"stop_loss,omitempty"`
	TakeProfit  *float64 `json:"take_profit,omitempty"`
	TakeProfit2 *float64 `json:"take_profit_2,omitempty"`
}

type OrderResponse struct {
	OrderID string       `json:"order_id"`
	Status  string       `json:"status"`
	Message string       `json:"message,omitempty"`
	Request OrderRequest `json:"request"`
}

// ---------- Helpers ----------

func loadEnv() {
	candidates := []string{
		".env",
		filepath.Join("backend", ".env"),
		filepath.Join("..", ".env"),
	}

	loaded := false
	for _, candidate := range candidates {
		if _, err := os.Stat(candidate); err != nil {
			continue
		}
		if err := godotenv.Load(candidate); err != nil {
			log.Printf("failed to load %s: %v", candidate, err)
			continue
		}
		log.Printf(".env loaded from %s", candidate)
		loaded = true
	}

	if !loaded {
		log.Println("No .env file found in .env, backend/.env, or ../.env")
	}
}

func withCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Dev: Next.js runs on 3000
		w.Header().Set("Access-Control-Allow-Origin", "http://localhost:3000")
		w.Header().Set("Access-Control-Allow-Methods", "GET,POST,OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type,Authorization")

		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}

		next.ServeHTTP(w, r)
	})
}
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

var upgrader = websocket.Upgrader{
	CheckOrigin: func(r *http.Request) bool {
		return true
	},
}

// --- exchange stats (prices, 24h %, volume) ---

func fetchStatsMap(ctx context.Context, lc *internal.LighterClient) (map[string]exchangeStat, error) {
	raw, err := lc.ExchangeStats(ctx)
	if err != nil {
		return nil, err
	}

	var resp exchangeStatsResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, err
	}

	stats := make(map[string]exchangeStat, len(resp.OrderBookStats))
	for _, st := range resp.OrderBookStats {
		stats[st.Symbol] = st
	}
	return stats, nil
}

// --- funding rates ---

func fetchFundingMap(ctx context.Context, lc *internal.LighterClient) (map[string]float64, error) {
	raw, err := lc.FundingRates(ctx)
	if err != nil {
		return nil, err
	}

	var resp fundingRatesResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, err
	}

	m := make(map[string]float64, len(resp.FundingRates))
	for _, fr := range resp.FundingRates {
		m[fr.Symbol] = fr.Rate
	}
	return m, nil
}

// Combine orderBookDetails + exchangeStats + funding into []MarketRow.
func loadMarketsMerged(ctx context.Context, client *adapterlighter.Client) ([]MarketRow, error) {
	markets, err := client.Markets(ctx)
	if err != nil {
		return nil, err
	}
	rows := make([]MarketRow, 0, len(markets))
	for _, market := range markets {
		rows = append(rows, MarketRow{
			Symbol:          market.Symbol,
			MarketID:        market.MarketID,
			Status:          market.Status,
			IndexPrice:      market.IndexPrice,
			MarkPrice:       market.MarkPrice,
			Change24hPct:    market.Change24h,
			OpenInterestUsd: market.OIUSD,
			Volume24hUsd:    market.VolumeUSD,
			FundingRate8h:   market.FundingRate,
		})
	}
	return rows, nil
}

func buildOriginalScanner(rows []MarketRow, now time.Time) internal.MarketScannerResponse {
	inputs := make([]internal.MarketScannerInput, 0, len(rows))
	for _, row := range rows {
		inputs = append(inputs, internal.MarketScannerInput{
			Symbol:          row.Symbol,
			MarketID:        row.MarketID,
			Status:          row.Status,
			IndexPrice:      row.IndexPrice,
			MarkPrice:       row.MarkPrice,
			Change24hPct:    row.Change24hPct,
			OpenInterestUsd: row.OpenInterestUsd,
			Volume24hUsd:    row.Volume24hUsd,
			FundingRate8h:   row.FundingRate8h,
		})
	}
	return internal.BuildMarketScanner(inputs, now)
}

func buildLiveLiteScanner(snapshot livelite.Snapshot, now time.Time) internal.MarketScannerResponse {
	rows := make([]internal.MarketScannerRow, 0, len(snapshot.Markets))
	bySymbol := make(map[string]internal.MarketScannerRow, len(snapshot.Markets))
	longEntries := make(map[string]liveliteEntryView, len(snapshot.LongEntries))
	shortEntries := make(map[string]liveliteEntryView, len(snapshot.ShortEntries))
	for _, entry := range snapshot.LongEntries {
		longEntries[strings.ToUpper(entry.Symbol)] = liveliteEntryView{entry}
	}
	for _, entry := range snapshot.ShortEntries {
		shortEntries[strings.ToUpper(entry.Symbol)] = liveliteEntryView{entry}
	}
	for _, row := range snapshot.Markets {
		scannerRow := toScannerRow(row, longEntries[strings.ToUpper(row.Symbol)], shortEntries[strings.ToUpper(row.Symbol)])
		rows = append(rows, scannerRow)
		bySymbol[strings.ToUpper(scannerRow.Symbol)] = scannerRow
	}

	qualified := make([]internal.MarketScannerRow, 0, len(rows))
	for i := range rows {
		rows[i].Qualified = scannerSoftQualified(rows[i])
		bySymbol[strings.ToUpper(rows[i].Symbol)] = rows[i]
		if rows[i].Qualified {
			qualified = append(qualified, rows[i])
		}
	}
	sort.Slice(qualified, func(i, j int) bool {
		if qualified[i].InPlayScore == qualified[j].InPlayScore {
			return qualified[i].Volume24hUsd > qualified[j].Volume24hUsd
		}
		return qualified[i].InPlayScore > qualified[j].InPlayScore
	})

	inPlay := mapCandidatesToScannerRows(snapshot.Candidates, bySymbol, "")
	longs := mapCandidatesToScannerRows(snapshot.Candidates, bySymbol, "LONG")
	shorts := mapCandidatesToScannerRows(snapshot.Candidates, bySymbol, "SHORT")
	if len(inPlay) == 0 {
		inPlay = softTopScannerRows(rows, 6, func(row internal.MarketScannerRow) bool {
			return row.InPlayScore > 0
		}, func(left, right internal.MarketScannerRow) bool {
			if left.InPlayScore == right.InPlayScore {
				return left.Volume24hUsd > right.Volume24hUsd
			}
			return left.InPlayScore > right.InPlayScore
		})
	}
	if len(longs) == 0 {
		longs = softTopScannerRows(rows, 6, func(row internal.MarketScannerRow) bool {
			return row.LongScore > 0
		}, func(left, right internal.MarketScannerRow) bool {
			if left.LongScore == right.LongScore {
				return left.InPlayScore > right.InPlayScore
			}
			return left.LongScore > right.LongScore
		})
	}
	if len(shorts) == 0 {
		shorts = softTopScannerRows(rows, 6, func(row internal.MarketScannerRow) bool {
			return row.ShortScore > 0
		}, func(left, right internal.MarketScannerRow) bool {
			if left.ShortScore == right.ShortScore {
				return left.InPlayScore > right.InPlayScore
			}
			return left.ShortScore > right.ShortScore
		})
	}

	generatedAt := now.Unix()
	if !snapshot.GeneratedAt.IsZero() {
		generatedAt = snapshot.GeneratedAt.Unix()
	}
	return internal.MarketScannerResponse{
		GeneratedAt: generatedAt,
		Markets:     rows,
		Qualified:   qualified,
		InPlay:      inPlay,
		Longs:       longs,
		Shorts:      shorts,
	}
}

func mapCandidatesToScannerRows(candidates []livelite.Candidate, bySymbol map[string]internal.MarketScannerRow, side string) []internal.MarketScannerRow {
	filtered := make([]livelite.Candidate, 0, len(candidates))
	for _, candidate := range candidates {
		if side != "" && !strings.EqualFold(candidate.Side, side) {
			continue
		}
		filtered = append(filtered, candidate)
	}
	sort.Slice(filtered, func(i, j int) bool {
		if filtered[i].Priority == filtered[j].Priority {
			return filtered[i].Score > filtered[j].Score
		}
		return filtered[i].Priority > filtered[j].Priority
	})

	out := make([]internal.MarketScannerRow, 0, 6)
	seen := make(map[string]struct{}, 6)
	for _, candidate := range filtered {
		symbol := strings.ToUpper(candidate.Symbol)
		if _, ok := seen[symbol]; ok {
			continue
		}
		row, ok := bySymbol[symbol]
		if !ok {
			continue
		}
		out = append(out, row)
		seen[symbol] = struct{}{}
		if len(out) == 6 {
			break
		}
	}
	return out
}

func topScannerRows(rows []market.Scored, limit int) []internal.MarketScannerRow {
	out := make([]internal.MarketScannerRow, 0, limit)
	for _, row := range rows {
		out = append(out, toScannerRow(row, liveliteEntryView{}, liveliteEntryView{}))
		if len(out) == limit {
			break
		}
	}
	return out
}

func scannerBias(row market.Scored) string {
	if row.LongScore-row.ShortScore >= 8 && row.LongScore >= 60 {
		return "long"
	}
	if row.ShortScore-row.LongScore >= 8 && row.ShortScore >= 60 {
		return "short"
	}
	return "neutral"
}

func scannerReason(row market.Scored, bias string) string {
	reasons := make([]string, 0, 5)
	switch {
	case row.VolumeRank >= 70 || row.OIRank >= 70 || row.VolumeRatio >= 2:
		reasons = append(reasons, "high activity")
	case row.VolumeRatio >= 1:
		reasons = append(reasons, "steady flow")
	}

	switch row.Regime {
	case "continuation_long":
		reasons = append(reasons, "trend up")
	case "continuation_short":
		reasons = append(reasons, "trend down")
	case "countertrend_long":
		reasons = append(reasons, "countertrend long")
	case "countertrend_short":
		reasons = append(reasons, "countertrend short")
	case "exhaustion_risk":
		reasons = append(reasons, "exhaustion risk")
	default:
		if row.Change24h >= 1 {
			reasons = append(reasons, "trend up")
		} else if row.Change24h <= -1 {
			reasons = append(reasons, "trend down")
		}
	}

	if row.BasisPct >= 0.02 {
		reasons = append(reasons, "mark above index")
	} else if row.BasisPct <= -0.02 {
		reasons = append(reasons, "mark below index")
	}

	switch {
	case hasAnyFlag(row.DataFlags, "missing_funding", "stale_funding"):
		reasons = append(reasons, "funding stale")
	case math.Abs(row.FundingRate) >= 0.001:
		reasons = append(reasons, "crowded funding")
	default:
		reasons = append(reasons, "funding calm")
	}

	switch {
	case hasAnyFlag(row.DataFlags, "stale_book", "missing_topbook", "spread_hard", "slippage_high"):
		reasons = append(reasons, "execution watch")
	case bias != "neutral" && row.Confidence >= 0.75 && row.Completeness >= 0.75:
		reasons = append(reasons, "high confidence")
	}

	if len(reasons) == 0 {
		reasons = append(reasons, "waiting for expansion")
	}
	if len(reasons) > 4 {
		reasons = reasons[:4]
	}
	return strings.Join(reasons, ", ")
}

func hasAnyFlag(flags []string, names ...string) bool {
	if len(flags) == 0 {
		return false
	}
	lookup := make(map[string]struct{}, len(names))
	for _, name := range names {
		lookup[strings.ToLower(strings.TrimSpace(name))] = struct{}{}
	}
	for _, flag := range flags {
		if _, ok := lookup[strings.ToLower(strings.TrimSpace(flag))]; ok {
			return true
		}
	}
	return false
}

func roundedInt(value float64) int {
	return int(math.Round(value))
}

type liveliteEntryView struct {
	inplay.Entry
}

func toScannerRow(row market.Scored, longEntry, shortEntry liveliteEntryView) internal.MarketScannerRow {
	bias := scannerBias(row)
	last := row.LastPrice
	if last <= 0 {
		last = row.MarkPrice
	}
	if last <= 0 {
		last = row.IndexPrice
	}
	open24h := impliedOpen24h(last, row.Change24h)

	return internal.MarketScannerRow{
		Symbol:          row.Symbol,
		MarketID:        row.MarketID,
		Status:          row.Status,
		IndexPrice:      row.IndexPrice,
		MarkPrice:       row.MarkPrice,
		LastPrice:       last,
		Open24hPrice:    open24h,
		Change24hPct:    row.Change24h,
		OpenInterestUsd: row.OIUSD,
		Volume24hUsd:    row.VolumeUSD,
		FundingRate8h:   row.FundingRate,
		BasisPct:        row.BasisPct,
		InPlayScore:     roundedInt(row.InPlayScore),
		LongScore:       roundedInt(row.LongScore),
		ShortScore:      roundedInt(row.ShortScore),
		Score:           row.Score,
		NormalizedScore: row.NormalizedScore,
		Grade:           scannerGrade(row, bias, longEntry, shortEntry),
		Confidence:      row.Confidence,
		Completeness:    row.Completeness,
		Regime:          row.Regime,
		Qualified:       row.Eligible,
		Bias:            bias,
		Reason:          scannerReason(row, bias),
		DataFlags:       append([]string{}, row.DataFlags...),
		LongGrade:       entryGrade(longEntry, row.GradeLong),
		ShortGrade:      entryGrade(shortEntry, row.GradeShort),
		LongState:       entryState(longEntry, row, "long"),
		ShortState:      entryState(shortEntry, row, "short"),
		LongSlope:       longEntry.ScoreSlope,
		ShortSlope:      shortEntry.ScoreSlope,
		LongRank:        longEntry.Rank,
		ShortRank:       shortEntry.Rank,
		LongMomentum:    longEntry.Momentum,
		ShortMomentum:   shortEntry.Momentum,
	}
}

func entryGrade(entry liveliteEntryView, fallback string) string {
	if strings.TrimSpace(entry.CurrentGrade) != "" {
		return entry.CurrentGrade
	}
	return fallback
}

func entryState(entry liveliteEntryView, row market.Scored, side string) string {
	if strings.TrimSpace(string(entry.State)) != "" {
		return string(entry.State)
	}
	switch row.Regime {
	case "continuation_long":
		if side == "long" {
			return "heating"
		}
		return "cooling"
	case "continuation_short":
		if side == "short" {
			return "heating"
		}
		return "cooling"
	case "countertrend_long", "countertrend_short":
		return "balanced"
	case "exhaustion_risk":
		return "cooling"
	default:
		return "balanced"
	}
}

func scannerGrade(row market.Scored, bias string, longEntry, shortEntry liveliteEntryView) string {
	switch strings.ToLower(bias) {
	case "long":
		return entryGrade(longEntry, row.GradeLong)
	case "short":
		return entryGrade(shortEntry, row.GradeShort)
	default:
		if row.Grade != "" {
			return row.Grade
		}
		if row.LongScore >= row.ShortScore {
			return entryGrade(longEntry, row.GradeLong)
		}
		return entryGrade(shortEntry, row.GradeShort)
	}
}

func impliedOpen24h(last, change24h float64) float64 {
	if last <= 0 {
		return 0
	}
	denom := 1 + (change24h / 100)
	if denom == 0 {
		return 0
	}
	return last / denom
}

func scannerSoftQualified(row internal.MarketScannerRow) bool {
	if !strings.EqualFold(row.Status, "active") {
		return false
	}
	if row.MarkPrice <= 0 || row.IndexPrice <= 0 {
		return false
	}
	if row.Volume24hUsd <= 0 || row.OpenInterestUsd <= 0 {
		return false
	}
	bestConfluence := maxInt(row.LongScore, row.ShortScore)
	if bestConfluence >= 60 {
		return true
	}
	return row.InPlayScore >= 45 && bestConfluence >= 50
}

func softTopScannerRows(
	rows []internal.MarketScannerRow,
	limit int,
	keep func(internal.MarketScannerRow) bool,
	less func(left, right internal.MarketScannerRow) bool,
) []internal.MarketScannerRow {
	candidates := make([]internal.MarketScannerRow, 0, len(rows))
	for _, row := range rows {
		if !keep(row) {
			continue
		}
		candidates = append(candidates, row)
	}
	sort.Slice(candidates, func(i, j int) bool {
		return less(candidates[i], candidates[j])
	})
	if limit > 0 && len(candidates) > limit {
		return candidates[:limit]
	}
	return candidates
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func protectionFromRequest(req OrderRequest) *internal.ProtectionOrders {
	if req.StopLoss == nil && req.TakeProfit == nil && req.TakeProfit2 == nil {
		return nil
	}
	protection := &internal.ProtectionOrders{}
	if req.StopLoss != nil {
		protection.StopLossPrice = *req.StopLoss
	}
	if req.TakeProfit != nil {
		protection.TakeProfit1 = *req.TakeProfit
	}
	if req.TakeProfit2 != nil {
		protection.TakeProfit2 = *req.TakeProfit2
	}
	return protection
}

// ----- /api/trade/order handler -----

func handleTradeOrder(lc *internal.LighterClient, liveTrader *internal.LighterLiveTrader, executionMode string, requireProtection bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
			return
		}

		var req OrderRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			log.Printf("order decode error: %v", err)
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
			return
		}

		if req.Symbol == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "symbol is required"})
			return
		}
		if req.Side != "buy" && req.Side != "sell" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "side must be 'buy' or 'sell'"})
			return
		}
		if req.Type != "market" && req.Type != "limit" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "type must be 'market' or 'limit'"})
			return
		}
		if req.Type == "limit" {
			if req.Price == nil || *req.Price <= 0 {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "limit orders require positive price"})
				return
			}
		}
		if (req.SizeUSD == nil || *req.SizeUSD <= 0) &&
			(req.SizeContracts == nil || *req.SizeContracts <= 0) {
			writeJSON(w, http.StatusBadRequest, map[string]string{
				"error": "size_usd or size_contracts must be > 0",
			})
			return
		}
		now := time.Now().Unix()

		priceValue := 0.0
		if req.Price != nil {
			priceValue = *req.Price
		}
		sizeUSD := 0.0
		if req.SizeUSD != nil {
			sizeUSD = *req.SizeUSD
		}
		sizeContracts := 0.0
		if req.SizeContracts != nil {
			sizeContracts = *req.SizeContracts
		}

		if executionMode == "live" {
			if liveTrader == nil {
				writeJSON(w, http.StatusServiceUnavailable, map[string]string{
					"error": "live execution is enabled but the Lighter live trader is not configured correctly",
				})
				return
			}
			if requireProtection && (req.StopLoss == nil || req.TakeProfit == nil) {
				writeJSON(w, http.StatusBadRequest, map[string]string{
					"error": "live execution requires stop_loss and take_profit protection",
				})
				return
			}
			if req.ReduceOnly && (req.StopLoss != nil || req.TakeProfit != nil || req.TakeProfit2 != nil) {
				writeJSON(w, http.StatusBadRequest, map[string]string{
					"error": "reduce_only orders cannot attach new protection brackets",
				})
				return
			}

			receipt, err := liveTrader.PlaceOrder(r.Context(), internal.LiveOrderRequest{
				Symbol:           req.Symbol,
				Side:             req.Side,
				Type:             req.Type,
				Price:            priceValue,
				HasPrice:         req.Price != nil,
				SizeUSD:          sizeUSD,
				HasSizeUSD:       req.SizeUSD != nil,
				SizeContracts:    sizeContracts,
				HasSizeContracts: req.SizeContracts != nil,
				Leverage:         req.Leverage,
				ReduceOnly:       req.ReduceOnly,
				ClientID:         req.ClientID,
				Protection:       protectionFromRequest(req),
			})
			if err != nil {
				log.Printf("live order error: %v", err)
				writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
				return
			}

			resp := OrderResponse{
				OrderID: receipt.TxHash,
				Status:  "submitted_live",
				Message: receipt.Message,
				Request: req,
			}

			orderLogMu.Lock()
			orderLog = append(orderLog, OrderRow{
				OrderID:        receipt.TxHash,
				Symbol:         receipt.Symbol,
				Side:           req.Side,
				Type:           req.Type,
				Status:         "submitted_live",
				Price:          receipt.SubmittedPrice,
				SizeUsd:        receipt.SizeUSD,
				SizeContracts:  receipt.BaseAmount,
				Leverage:       receipt.Leverage,
				ReduceOnly:     req.ReduceOnly,
				ClientID:       req.ClientID,
				CreatedAtEpoch: now,
			})
			orderLogMu.Unlock()

			writeJSON(w, http.StatusOK, resp)
			return
		}

		log.Printf("NEW ORDER (paper stub): %+v", req)

		devOrderID := fmt.Sprintf("dev-%d", time.Now().UnixNano())
		resp := OrderResponse{
			OrderID: devOrderID,
			Status:  "accepted",
			Message: "paper execution mode: order stored locally only",
			Request: req,
		}

		orderLogMu.Lock()
		orderLog = append(orderLog, OrderRow{
			OrderID:        devOrderID,
			Symbol:         req.Symbol,
			Side:           req.Side,
			Type:           req.Type,
			Status:         "open",
			Price:          priceValue,
			SizeUsd:        sizeUSD,
			SizeContracts:  sizeContracts,
			Leverage:       req.Leverage,
			ReduceOnly:     req.ReduceOnly,
			ClientID:       req.ClientID,
			CreatedAtEpoch: now,
		})
		orderLogMu.Unlock()

		writeJSON(w, http.StatusOK, resp)
	}
}

// ---------- main / handlers ----------

func main() {
	loadEnv()

	lc := internal.NewLighterClientFromEnv()
	lighterAdapter := adapterlighter.NewFromCore(lc, nil)
	executionMode := strings.ToLower(strings.TrimSpace(os.Getenv("LIGHTER_EXECUTION_MODE")))
	if executionMode == "" {
		executionMode = "paper"
	}
	requireProtection := true
	if raw := strings.TrimSpace(os.Getenv("REQUIRE_PROTECTION")); raw != "" {
		requireProtection = strings.EqualFold(raw, "true")
	}
	liveTrader, err := internal.NewLighterLiveTraderFromEnv(lc)
	if err != nil {
		log.Printf("live trader init error: %v", err)
	} else if liveTrader != nil {
		lighterAdapter = adapterlighter.NewFromCore(lc, liveTrader)
	}
	scannerRuntimeCfg := livelite.LoadConfigFromEnv()
	scannerRuntimeCfg.EnableExecution = false
	scannerRuntimeCfg.DryRun = true
	scannerRuntimeCfg.EventStdout = false
	scannerRuntime := livelite.NewRuntime(lighterAdapter, scannerRuntimeCfg)
	botCfg := internal.LoadBotConfigFromEnv()
	bot := internal.NewBotEngine(lc, botCfg)
	if botCfg.Enabled {
		if err := bot.Start(); err != nil {
			log.Printf("bot start error: %v", err)
		} else {
			log.Printf("bot engine started in %s mode", botCfg.Mode)
		}
	}
	mux := http.NewServeMux()

	// health
	mux.HandleFunc("/api/healthz", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("backend-ok"))
	})

	// simple status
	mux.HandleFunc("/api/status", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"network_id": 1,
			"status":     200,
			"timestamp":  time.Now().Unix(),
		})
	})

	// ----- markets -----
	mux.HandleFunc("/api/markets", func(w http.ResponseWriter, r *http.Request) {
		rows, err := loadMarketsMerged(r.Context(), lighterAdapter)
		if err != nil {
			log.Printf("/api/markets error: %v", err)
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, rows)
	})

	mux.HandleFunc("/api/markets/live", func(w http.ResponseWriter, r *http.Request) {
		rows, err := loadMarketsMerged(r.Context(), lighterAdapter)
		if err != nil {
			log.Printf("/api/markets/live error: %v", err)
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, rows)
	})

	mux.HandleFunc("/api/markets/scanner", func(w http.ResponseWriter, r *http.Request) {
		snapshot, err := scannerRuntime.Scan(r.Context())
		if err != nil {
			log.Printf("/api/markets/scanner error: %v", err)
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, buildLiveLiteScanner(snapshot, time.Now()))
	})

	// ----- ws markets -----
	mux.HandleFunc("/ws/markets", func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			log.Printf("ws upgrade error: %v", err)
			return
		}
		defer conn.Close()

		ctx := r.Context()
		ticker := time.NewTicker(2 * time.Second) // slightly slower to avoid 429s
		defer ticker.Stop()

		type WSMessage struct {
			Markets []MarketRow `json:"markets"`
		}

		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				rows, err := loadMarketsMerged(ctx, lighterAdapter)
				if err != nil {
					log.Printf("ws loadMarketsMerged error: %v", err)
					return
				}
				if err := conn.WriteJSON(WSMessage{Markets: rows}); err != nil {
					log.Printf("ws write error: %v", err)
					return
				}
			}
		}
	})

	// ----- REAL /api/account/summary from /account -----
	mux.HandleFunc("/api/account/summary", func(w http.ResponseWriter, r *http.Request) {
		addr := os.Getenv("LIGHTER_L1_ADDRESS")
		if addr == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{
				"error": "LIGHTER_L1_ADDRESS not set in env",
			})
			return
		}

		resp, err := lc.AccountByL1(r.Context(), addr)
		if err != nil {
			log.Printf("AccountByL1 error: %v", err)
			writeJSON(w, http.StatusBadGateway, map[string]string{
				"error": "failed to fetch accounts",
			})
			return
		}

		var (
			totalCollateral float64
			totalMarginUsed float64
		)

		for _, acct := range resp.Accounts {
			if acct.Collateral != "" {
				if f, err := strconv.ParseFloat(acct.Collateral, 64); err == nil {
					totalCollateral += f
				}
			}
			for _, p := range acct.Positions {
				if p.AllocatedMargin != "" {
					if f, err := strconv.ParseFloat(p.AllocatedMargin, 64); err == nil {
						totalMarginUsed += f
					}
				}
			}
		}

		balance := totalCollateral
		equity := totalCollateral // until we add unrealized PnL on top
		marginUsed := totalMarginUsed
		marginAvail := equity - marginUsed
		var effLev float64
		if marginUsed > 0 {
			effLev = equity / marginUsed
		} else {
			effLev = 0
		}

		summary := AccountSummary{
			AccountID:          addr,
			BalanceUsd:         balance,
			EquityUsd:          equity,
			UnrealizedPnlUsd:   0,
			RealizedPnlUsd:     0,
			MarginUsedUsd:      marginUsed,
			MarginAvailableUsd: marginAvail,
			EffectiveLeverage:  effLev,
			Sharpe30d:          0,
		}

		writeJSON(w, http.StatusOK, summary)
	})

	// ----- /api/account/positions : flatten positions over all subaccts -----
	mux.HandleFunc("/api/account/positions", func(w http.ResponseWriter, r *http.Request) {
		addr := os.Getenv("LIGHTER_L1_ADDRESS")
		if addr == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{
				"error": "LIGHTER_L1_ADDRESS not set in env",
			})
			return
		}

		accountResp, err := lc.AccountByL1(r.Context(), addr)
		if err != nil {
			log.Printf("AccountByL1 error: %v", err)
			writeJSON(w, http.StatusBadGateway, map[string]string{
				"error": "failed to fetch account positions",
			})
			return
		}

		// Map symbol -> mark price from merged markets
		markets, err := loadMarketsMerged(r.Context(), lighterAdapter)
		if err != nil {
			log.Printf("loadMarketsMerged error in positions: %v", err)
		}
		priceMap := make(map[string]float64)
		for _, m := range markets {
			px := m.MarkPrice
			if px == 0 {
				px = m.IndexPrice
			}
			if px != 0 {
				priceMap[m.Symbol] = px
			}
		}

		var out []PositionRow

		for _, acct := range accountResp.Accounts {
			for _, p := range acct.Positions {
				qty, _ := strconv.ParseFloat(p.Position, 64)
				if qty == 0 {
					continue
				}

				posVal, _ := strconv.ParseFloat(p.PositionValue, 64)
				entry, _ := strconv.ParseFloat(p.AvgEntryPrice, 64)
				upnl, _ := strconv.ParseFloat(p.UnrealizedPnl, 64)
				rpnl, _ := strconv.ParseFloat(p.RealizedPnl, 64)
				allocMargin, _ := strconv.ParseFloat(p.AllocatedMargin, 64)
				imf, _ := strconv.ParseFloat(p.InitialMarginFraction, 64)

				lev := 0.0
				if imf > 0 {
					lev = 100.0 / imf
				}

				px := priceMap[p.Symbol]
				if px == 0 && qty != 0 {
					if posVal != 0 {
						px = posVal / qty
					}
				}

				side := "long"
				if p.Sign < 0 {
					side = "short"
				}

				sizeUsd := posVal
				if sizeUsd < 0 {
					sizeUsd = -sizeUsd
				}

				out = append(out, PositionRow{
					Symbol:           p.Symbol,
					Side:             side,
					SizeUsd:          sizeUsd,
					SizeContracts:    qty,
					EntryPrice:       entry,
					MarkPrice:        px,
					Leverage:         lev,
					UnrealizedPnlUsd: upnl,
					RealizedPnlUsd:   rpnl,
					MarginUsedUsd:    allocMargin,
				})
			}
		}

		writeJSON(w, http.StatusOK, map[string]any{
			"positions": out,
		})
	})

	// ----- /api/account/orders : returns local log for now -----
	mux.HandleFunc("/api/account/orders", func(w http.ResponseWriter, r *http.Request) {
		orderLogMu.Lock()
		defer orderLogMu.Unlock()

		// copy to avoid race if UI mutates accidentally
		out := make([]OrderRow, len(orderLog))
		copy(out, orderLog)

		writeJSON(w, http.StatusOK, map[string]any{
			"orders": out,
		})
	})

	// ----- trade order -----
	mux.HandleFunc("/api/trade/order", handleTradeOrder(lc, liveTrader, executionMode, requireProtection))
	mux.HandleFunc("/api/bot/status", bot.HandleStatus)
	mux.HandleFunc("/api/bot/control", bot.HandleControl)

	handler := withCORS(mux)

	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	addr := ":" + port
	log.Printf("Starting backend on %s\n", addr)
	log.Fatal(http.ListenAndServe(addr, handler))
}
