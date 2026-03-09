package internal

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"math"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type marketMeta struct {
	ID     int
	Symbol string
	Status string
}

type marketRuntime struct {
	meta               marketMeta
	trades             []TradeTick
	bars               []Bar
	book               BookSnapshot
	stats              MarketStatsSnapshot
	features           BotFeatures
	lastSignal         *BotSignal
	signals            []BotSignal
	sessionAnchor      time.Time
	shockAnchor        time.Time
	lastTradeAt        time.Time
	spreadHistory      []float64
	volHistory         []float64
	sigmaHistory       []float64
	absorbLongHistory  []float64
	absorbShortHistory []float64
}

type BotMarketSnapshot struct {
	Symbol       string         `json:"symbol"`
	MarketID     int            `json:"market_id"`
	Status       string         `json:"status"`
	LastTradeAt  int64          `json:"last_trade_at"`
	Regime       BotRegime      `json:"regime"`
	Features     BotFeatures    `json:"features"`
	LastSignal   *BotSignal     `json:"last_signal,omitempty"`
	OpenPosition *PaperPosition `json:"open_position,omitempty"`
}

type BotStatus struct {
	Running         bool                `json:"running"`
	Connected       bool                `json:"connected"`
	Mode            BotMode             `json:"mode"`
	Executor        string              `json:"executor"`
	EquityUSD       float64             `json:"equity_usd"`
	LastError       string              `json:"last_error,omitempty"`
	LastUpdateAt    int64               `json:"last_update_at"`
	Markets         []BotMarketSnapshot `json:"markets"`
	OpenPositions   []PaperPosition     `json:"open_positions"`
	ClosedPositions []PaperPosition     `json:"closed_positions"`
}

type BotEngine struct {
	client *LighterClient
	cfg    BotConfig

	mu         sync.RWMutex
	running    bool
	connected  bool
	lastError  string
	lastUpdate time.Time
	equityUSD  float64

	executor ExecutionAdapter
	cancel   context.CancelFunc

	marketsByID     map[int]*marketRuntime
	marketsBySymbol map[string]*marketRuntime
	openPositions   map[string]PaperPosition
	closedPositions []PaperPosition
}

func LoadBotConfigFromEnv() BotConfig {
	cfg := BotConfig{
		Enabled:             envBool("BOT_ENABLED", false),
		Mode:                BotMode(strings.ToLower(envString("BOT_MODE", string(BotModePaper)))),
		WSURL:               envString("LIGHTER_WS_URL", "wss://mainnet.zklighter.elliot.ai/stream?readonly=true"),
		Markets:             envCSV("BOT_MARKETS", "ETH"),
		ProfileWindow:       envDuration("BOT_PROFILE_WINDOW", 4*time.Hour),
		AbsorptionWindow:    envDuration("BOT_ABSORPTION_WINDOW", 5*time.Second),
		BarInterval:         envDuration("BOT_BAR_INTERVAL", time.Minute),
		SignalMinScore:      envInt("BOT_SIGNAL_MIN_SCORE", 75),
		SpreadLimitPct:      envFloat("BOT_SPREAD_LIMIT_PCT", 0.0015),
		RiskPerTradePct:     envFloat("BOT_RISK_PCT", 0.036),
		MaxLeverage:         envFloat("BOT_MAX_LEVERAGE", 10),
		StartingEquityUSD:   envFloat("BOT_STARTING_EQUITY_USD", 100),
		MaxOpenPositions:    envInt("BOT_MAX_OPEN_POSITIONS", 1),
		StabilizationPeriod: envDuration("BOT_STABILIZATION_PERIOD", 10*time.Minute),
		TP1SizePct:          envFloat("TP1_SIZE_PCT", 0.5),
	}

	if cfg.Mode != BotModeLive {
		cfg.Mode = BotModePaper
	}
	if cfg.SignalMinScore < 60 {
		cfg.SignalMinScore = 60
	}
	if cfg.MaxOpenPositions < 1 {
		cfg.MaxOpenPositions = 1
	}
	if cfg.StartingEquityUSD <= 0 {
		cfg.StartingEquityUSD = 100
	}
	if cfg.TP1SizePct <= 0 || cfg.TP1SizePct > 1 {
		cfg.TP1SizePct = 0.5
	}
	return cfg
}

func NewBotEngine(client *LighterClient, cfg BotConfig) *BotEngine {
	executor := ExecutionAdapter(&PaperExecutor{})
	if cfg.Mode == BotModeLive {
		cfg.Mode = BotModePaper
	}

	return &BotEngine{
		client:          client,
		cfg:             cfg,
		executor:        executor,
		equityUSD:       cfg.StartingEquityUSD,
		marketsByID:     map[int]*marketRuntime{},
		marketsBySymbol: map[string]*marketRuntime{},
		openPositions:   map[string]PaperPosition{},
	}
}

func (e *BotEngine) Start() error {
	e.mu.Lock()
	if e.running {
		e.mu.Unlock()
		return nil
	}
	e.mu.Unlock()

	ctx, cancel := context.WithCancel(context.Background())
	if err := e.loadMarketCatalog(ctx); err != nil {
		cancel()
		return err
	}

	hub := &publicWSHub{
		url:       e.cfg.WSURL,
		marketIDs: e.marketIDs(),
		onTrade: func(marketID int, trades []TradeTick) {
			e.handleTrades(marketID, trades)
		},
		onOrderBook: func(marketID int, book BookSnapshot) {
			e.handleOrderBook(marketID, book)
		},
		onMarketStats: func(stats MarketStatsSnapshot) {
			e.handleMarketStats(stats)
		},
		onConnection: func(connected bool, err error) {
			e.mu.Lock()
			e.connected = connected
			if err != nil {
				e.lastError = err.Error()
			}
			e.mu.Unlock()
		},
	}

	e.mu.Lock()
	e.cancel = cancel
	e.running = true
	e.lastError = ""
	e.mu.Unlock()

	go func() {
		hub.Run(ctx)
		e.mu.Lock()
		e.connected = false
		e.running = false
		e.cancel = nil
		e.mu.Unlock()
	}()

	return nil
}

func (e *BotEngine) Stop() {
	e.mu.Lock()
	cancel := e.cancel
	e.running = false
	e.connected = false
	e.cancel = nil
	e.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (e *BotEngine) Status() BotStatus {
	e.mu.RLock()
	defer e.mu.RUnlock()

	markets := make([]BotMarketSnapshot, 0, len(e.marketsByID))
	for _, rt := range e.marketsByID {
		var openPos *PaperPosition
		if pos, ok := e.openPositions[rt.meta.Symbol]; ok {
			posCopy := pos
			openPos = &posCopy
		}

		var lastSignal *BotSignal
		if rt.lastSignal != nil {
			sig := *rt.lastSignal
			lastSignal = &sig
		}

		markets = append(markets, BotMarketSnapshot{
			Symbol:       rt.meta.Symbol,
			MarketID:     rt.meta.ID,
			Status:       rt.meta.Status,
			LastTradeAt:  rt.lastTradeAt.Unix(),
			Regime:       marketRegime(rt),
			Features:     rt.features,
			LastSignal:   lastSignal,
			OpenPosition: openPos,
		})
	}
	sort.Slice(markets, func(i, j int) bool { return markets[i].Symbol < markets[j].Symbol })

	openPositions := make([]PaperPosition, 0, len(e.openPositions))
	for _, pos := range e.openPositions {
		openPositions = append(openPositions, pos)
	}
	sort.Slice(openPositions, func(i, j int) bool { return openPositions[i].OpenedAt.After(openPositions[j].OpenedAt) })

	closedPositions := make([]PaperPosition, len(e.closedPositions))
	copy(closedPositions, e.closedPositions)

	return BotStatus{
		Running:         e.running,
		Connected:       e.connected,
		Mode:            e.cfg.Mode,
		Executor:        e.executor.Name(),
		EquityUSD:       e.equityUSD,
		LastError:       e.lastError,
		LastUpdateAt:    e.lastUpdate.Unix(),
		Markets:         markets,
		OpenPositions:   openPositions,
		ClosedPositions: closedPositions,
	}
}

func (e *BotEngine) marketIDs() []int {
	e.mu.RLock()
	defer e.mu.RUnlock()
	ids := make([]int, 0, len(e.marketsByID))
	for marketID := range e.marketsByID {
		ids = append(ids, marketID)
	}
	sort.Ints(ids)
	return ids
}

func (e *BotEngine) loadMarketCatalog(ctx context.Context) error {
	raw, err := e.client.OrderBookDetails(ctx)
	if err != nil {
		return err
	}

	var resp struct {
		OrderBookDetails []struct {
			MarketID int    `json:"market_id"`
			Symbol   string `json:"symbol"`
			Status   string `json:"status"`
		} `json:"order_book_details"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return err
	}

	requested := make([]string, 0, len(e.cfg.Markets))
	for _, symbol := range e.cfg.Markets {
		symbol = strings.TrimSpace(strings.ToUpper(symbol))
		if symbol != "" {
			requested = append(requested, symbol)
		}
	}

	nextByID := map[int]*marketRuntime{}
	nextBySymbol := map[string]*marketRuntime{}
	for _, market := range resp.OrderBookDetails {
		if len(requested) > 0 && !matchRequestedSymbol(market.Symbol, requested) {
			continue
		}
		rt := &marketRuntime{
			meta: marketMeta{
				ID:     market.MarketID,
				Symbol: market.Symbol,
				Status: market.Status,
			},
			sessionAnchor: utcSessionAnchor(time.Now()),
			shockAnchor:   time.Time{},
		}
		nextByID[market.MarketID] = rt
		nextBySymbol[strings.ToUpper(market.Symbol)] = rt
	}

	if len(nextByID) == 0 && len(resp.OrderBookDetails) > 0 {
		market := resp.OrderBookDetails[0]
		rt := &marketRuntime{
			meta: marketMeta{
				ID:     market.MarketID,
				Symbol: market.Symbol,
				Status: market.Status,
			},
			sessionAnchor: utcSessionAnchor(time.Now()),
		}
		nextByID[market.MarketID] = rt
		nextBySymbol[strings.ToUpper(market.Symbol)] = rt
	}

	e.mu.Lock()
	e.marketsByID = nextByID
	e.marketsBySymbol = nextBySymbol
	e.mu.Unlock()
	return nil
}

func (e *BotEngine) handleTrades(marketID int, trades []TradeTick) {
	e.mu.Lock()
	defer e.mu.Unlock()

	rt, ok := e.marketsByID[marketID]
	if !ok {
		return
	}

	now := time.Now()
	for _, trade := range trades {
		if trade.Timestamp.IsZero() {
			trade.Timestamp = now
		}
		rt.trades = append(rt.trades, trade)
		rt.lastTradeAt = trade.Timestamp
		e.upsertBar(rt, trade)
	}

	cutoff := now.Add(-24 * time.Hour)
	rt.trades = filterTradesAfter(rt.trades, cutoff)
	rt.bars = filterBarsAfter(rt.bars, now.Add(-12*time.Hour))
	e.evaluateLocked(rt, now)
}

func (e *BotEngine) handleOrderBook(marketID int, book BookSnapshot) {
	e.mu.Lock()
	defer e.mu.Unlock()

	rt, ok := e.marketsByID[marketID]
	if !ok {
		return
	}
	if book.BeginNonce == 0 || len(rt.book.Bids) == 0 || len(rt.book.Asks) == 0 {
		rt.book = book
	} else {
		rt.book.Bids = mergeBookSide(rt.book.Bids, book.Bids, true)
		rt.book.Asks = mergeBookSide(rt.book.Asks, book.Asks, false)
		rt.book.Nonce = book.Nonce
		rt.book.BeginNonce = book.BeginNonce
		rt.book.Timestamp = book.Timestamp
	}
	e.evaluateLocked(rt, time.Now())
}

func (e *BotEngine) handleMarketStats(stats MarketStatsSnapshot) {
	e.mu.Lock()
	defer e.mu.Unlock()

	rt, ok := e.marketsByID[stats.MarketID]
	if !ok {
		return
	}
	rt.stats = stats
	if rt.meta.Symbol == "" {
		rt.meta.Symbol = stats.Symbol
	}
	e.evaluateLocked(rt, time.Now())
}

func (e *BotEngine) evaluateLocked(rt *marketRuntime, now time.Time) {
	e.lastUpdate = now
	rt.features = e.computeFeatures(rt, now)
	regime := marketRegime(rt)

	e.updatePositionLocked(rt.meta.Symbol, rt.features.MarkPrice, regime, now)

	if regime == RegimeWarmup || regime == RegimeChaos {
		rt.lastSignal = nil
		return
	}

	signal := e.buildSignal(rt, regime, now)
	rt.lastSignal = signal
	if signal != nil {
		rt.signals = append([]BotSignal{*signal}, rt.signals...)
		if len(rt.signals) > 10 {
			rt.signals = rt.signals[:10]
		}
		e.maybeOpenPositionLocked(rt, *signal, now)
	}
}

func (e *BotEngine) computeFeatures(rt *marketRuntime, now time.Time) BotFeatures {
	price := rt.stats.MarkPrice
	if price == 0 {
		price = rt.stats.LastTradePrice
	}
	if price == 0 && len(rt.trades) > 0 {
		price = rt.trades[len(rt.trades)-1].Price
	}
	markPrice := rt.stats.MarkPrice
	if markPrice == 0 {
		markPrice = price
	}

	tickSize := inferTickSize(rt.book, price)
	anchor := e.currentAnchor(rt, now)
	avwap, sigma := computeAVWAP(rt.trades, anchor)
	poc, val, vah := computeVolumeProfile(rt.trades, now.Add(-e.cfg.ProfileWindow), tickSize)
	atr := computeATR(rt.bars, 10)
	spreadPct := computeSpreadPct(rt.book, price)
	bookImbalance := computeBookImbalance(rt.book, 10)
	delta1m, cumDelta := computeDelta(rt.trades, now)
	absorbLong, absorbShort := computeAbsorption(rt, now, e.cfg.AbsorptionWindow, tickSize)
	trendBias, crossingRate, realizedVol := computeTrendMetrics(rt.bars, avwap)

	rt.spreadHistory = appendMetric(rt.spreadHistory, spreadPct, 240)
	rt.volHistory = appendMetric(rt.volHistory, realizedVol, 240)
	rt.sigmaHistory = appendMetric(rt.sigmaHistory, sigma, 240)
	rt.absorbLongHistory = appendMetric(rt.absorbLongHistory, absorbLong, 240)
	rt.absorbShortHistory = appendMetric(rt.absorbShortHistory, absorbShort, 240)

	warmupRemaining := 0
	if len(rt.trades) < 40 {
		warmupRemaining += 40 - len(rt.trades)
	}
	if len(rt.bars) < 12 {
		warmupRemaining += (12 - len(rt.bars)) * 5
	}

	return BotFeatures{
		TickSize:        tickSize,
		POC:             poc,
		VAL:             val,
		VAH:             vah,
		AVWAP:           avwap,
		Sigma:           sigma,
		Upper1:          avwap + sigma,
		Lower1:          avwap - sigma,
		Upper2:          avwap + (2 * sigma),
		Lower2:          avwap - (2 * sigma),
		ATR10m:          atr,
		SpreadPct:       spreadPct,
		BookImbalance10: bookImbalance,
		Delta1m:         delta1m,
		CumulativeDelta: cumDelta,
		AbsorbLong:      absorbLong,
		AbsorbShort:     absorbShort,
		TrendBias:       trendBias,
		CrossingRate:    crossingRate,
		Price:           price,
		MarkPrice:       markPrice,
		SessionAnchorAt: rt.sessionAnchor.Unix(),
		ShockAnchorAt:   rt.shockAnchor.Unix(),
		WarmupRemaining: warmupRemaining,
	}
}

func marketRegime(rt *marketRuntime) BotRegime {
	features := rt.features
	if features.WarmupRemaining > 0 || features.Price == 0 {
		return RegimeWarmup
	}

	vol95 := percentile(rt.volHistory, 0.95)
	spread95 := percentile(rt.spreadHistory, 0.95)
	if (vol95 > 0 && lastMetric(rt.volHistory) >= vol95*1.05) ||
		(spread95 > 0 && features.SpreadPct >= spread95*1.05) {
		return RegimeChaos
	}

	priceAbove := sideRatio(rt.bars, features.AVWAP, true)
	priceBelow := sideRatio(rt.bars, features.AVWAP, false)
	if math.Abs(features.TrendBias) >= 1 && ((features.TrendBias > 0 && priceAbove >= 0.7) || (features.TrendBias < 0 && priceBelow >= 0.7)) {
		return RegimeTrend
	}
	return RegimeRotation
}

func (e *BotEngine) buildSignal(rt *marketRuntime, regime BotRegime, now time.Time) *BotSignal {
	longSignal := e.scoreSignal(rt, regime, DirectionLong, now)
	shortSignal := e.scoreSignal(rt, regime, DirectionShort, now)

	best := longSignal
	if shortSignal != nil && (best == nil || shortSignal.Score > best.Score) {
		best = shortSignal
	}
	if best == nil || best.Score < e.cfg.SignalMinScore {
		return nil
	}
	return best
}

func (e *BotEngine) scoreSignal(rt *marketRuntime, regime BotRegime, direction BotDirection, now time.Time) *BotSignal {
	f := rt.features
	if f.Price == 0 || f.AVWAP == 0 || f.TickSize == 0 {
		return nil
	}

	price := bestEntryPrice(rt.book, f.Price, direction)
	score := 0
	reasons := make([]string, 0, 8)

	distVAL := distanceTicks(price, f.VAL, f.TickSize)
	distVAH := distanceTicks(price, f.VAH, f.TickSize)
	distAVWAP := normalizedDistance(price, f.AVWAP, f.Sigma)
	distLower1 := normalizedDistance(price, f.Lower1, f.Sigma)
	distUpper1 := normalizedDistance(price, f.Upper1, f.Sigma)
	valueConfluenceWeight := 1.0

	switch direction {
	case DirectionLong:
		if regime == RegimeRotation && (distVAL <= 2 || distLower1 <= 0.35) {
			score += 20
			reasons = append(reasons, "structure support zone")
			valueConfluenceWeight = 0.5
		}
		if regime == RegimeTrend && f.TrendBias > 0 && (distAVWAP <= 0.35 || distUpper1 <= 0.35 || price <= f.AVWAP) {
			score += 20
			reasons = append(reasons, "trend pullback to value")
		}
		if price >= f.Lower2 && price <= f.Lower1 {
			score += 10
			reasons = append(reasons, "stretched below value")
		}
		if f.BookImbalance10 >= 0.1 && f.Delta1m >= 0 {
			score += 15
			reasons = append(reasons, "buy-side flow supportive")
		}
		if isExtreme(rt.absorbLongHistory, f.AbsorbLong) {
			score += 20
			reasons = append(reasons, "sell absorption at zone")
		}
	case DirectionShort:
		if regime == RegimeRotation && (distVAH <= 2 || distUpper1 <= 0.35) {
			score += 20
			reasons = append(reasons, "structure resistance zone")
			valueConfluenceWeight = 0.5
		}
		if regime == RegimeTrend && f.TrendBias < 0 && (distAVWAP <= 0.35 || distLower1 <= 0.35 || price >= f.AVWAP) {
			score += 20
			reasons = append(reasons, "trend pullback to value")
		}
		if price <= f.Upper2 && price >= f.Upper1 {
			score += 10
			reasons = append(reasons, "stretched above value")
		}
		if f.BookImbalance10 <= -0.1 && f.Delta1m <= 0 {
			score += 15
			reasons = append(reasons, "sell-side flow supportive")
		}
		if isExtreme(rt.absorbShortHistory, f.AbsorbShort) {
			score += 20
			reasons = append(reasons, "buy absorption at zone")
		}
	}

	if distAVWAP <= 0.25 || (direction == DirectionLong && distLower1 <= 0.25) || (direction == DirectionShort && distUpper1 <= 0.25) {
		score += int(math.Round(15 * valueConfluenceWeight))
		reasons = append(reasons, "value confluence")
	}

	if f.SpreadPct > 0 && f.SpreadPct <= e.cfg.SpreadLimitPct {
		score += 10
		reasons = append(reasons, "spread within quality band")
	}

	if math.Abs(rt.stats.CurrentFundingRate) <= 0.01 && math.Abs(rt.stats.FundingRate) <= 0.01 {
		score += 10
		reasons = append(reasons, "funding not extreme")
	}

	if score < 65 {
		return nil
	}

	stop, tp1, tp2 := buildTradeLevels(direction, price, f)
	if stop <= 0 || tp1 <= 0 || tp2 <= 0 {
		return nil
	}

	grade := signalGrade(score)
	return &BotSignal{
		Symbol:      rt.meta.Symbol,
		MarketID:    rt.meta.ID,
		Direction:   direction,
		Regime:      regime,
		Score:       score,
		Grade:       grade,
		EntryPrice:  price,
		StopPrice:   stop,
		TakeProfit1: tp1,
		TakeProfit2: tp2,
		Reasons:     reasons,
		Features:    f,
		GeneratedAt: now,
	}
}

func (e *BotEngine) maybeOpenPositionLocked(rt *marketRuntime, signal BotSignal, now time.Time) {
	if !e.running || len(e.openPositions) >= e.cfg.MaxOpenPositions {
		return
	}
	if _, exists := e.openPositions[signal.Symbol]; exists {
		return
	}

	stopPct := math.Abs(signal.EntryPrice-signal.StopPrice) / signal.EntryPrice
	if stopPct <= 0 {
		return
	}
	riskUSD := e.equityUSD * e.cfg.RiskPerTradePct
	sizeUSD := riskUSD / stopPct
	maxNotional := e.equityUSD * e.cfg.MaxLeverage
	if sizeUSD > maxNotional {
		sizeUSD = maxNotional
	}
	if sizeUSD <= 0 {
		return
	}
	leverage := math.Min(e.cfg.MaxLeverage, math.Max(1, sizeUSD/math.Max(e.equityUSD, 1)))

	intent := ExecutionIntent{
		Symbol:      signal.Symbol,
		MarketID:    signal.MarketID,
		Direction:   signal.Direction,
		EntryPrice:  signal.EntryPrice,
		StopPrice:   signal.StopPrice,
		TakeProfit1: signal.TakeProfit1,
		TakeProfit2: signal.TakeProfit2,
		SizeUSD:     sizeUSD,
		Leverage:    leverage,
		Signal:      signal,
	}
	result, err := e.executor.Enter(intent, now)
	if err != nil {
		e.lastError = err.Error()
		return
	}

	e.openPositions[signal.Symbol] = result.Position
}

func (e *BotEngine) updatePositionLocked(symbol string, markPrice float64, regime BotRegime, now time.Time) {
	position, ok := e.openPositions[symbol]
	if !ok || markPrice <= 0 {
		return
	}

	exitReason := ""
	tp1Pct := e.cfg.TP1SizePct
	if tp1Pct <= 0 || tp1Pct > 1 {
		tp1Pct = 0.5
	}
	legacyFullTakeProfit := tp1Pct >= 1 || position.TakeProfit2 <= 0
	switch position.Direction {
	case DirectionLong:
		if markPrice <= position.StopPrice {
			exitReason = "stop_loss"
		} else if !position.TP1Hit && markPrice >= position.TakeProfit1 {
			if legacyFullTakeProfit {
				exitReason = "take_profit"
			} else {
				realized := e.takePartialProfitLocked(&position, markPrice, tp1Pct)
				e.equityUSD += realized
				if position.RemainingSize <= 0 {
					exitReason = "take_profit_1"
					break
				}
				e.openPositions[symbol] = position
				return
			}
		} else if position.TP1Hit && markPrice >= position.TakeProfit2 {
			exitReason = "take_profit_2"
		}
	case DirectionShort:
		if markPrice >= position.StopPrice {
			exitReason = "stop_loss"
		} else if !position.TP1Hit && markPrice <= position.TakeProfit1 {
			if legacyFullTakeProfit {
				exitReason = "take_profit"
			} else {
				realized := e.takePartialProfitLocked(&position, markPrice, tp1Pct)
				e.equityUSD += realized
				if position.RemainingSize <= 0 {
					exitReason = "take_profit_1"
					break
				}
				e.openPositions[symbol] = position
				return
			}
		} else if position.TP1Hit && markPrice <= position.TakeProfit2 {
			exitReason = "take_profit_2"
		}
	}
	if regime == RegimeChaos && exitReason == "" {
		exitReason = "chaos_lock"
	}
	if exitReason == "" {
		return
	}

	position.Status = "closed"
	position.ExitPrice = markPrice
	position.ClosedAt = now
	position.ExitReason = exitReason
	position.TP2Hit = exitReason == "take_profit_2"
	finalRealized := realizedPnLForSize(position, markPrice, position.RemainingSize)
	position.RealizedPnL += finalRealized
	position.RemainingSize = 0

	delete(e.openPositions, symbol)
	e.equityUSD += finalRealized
	e.closedPositions = append([]PaperPosition{position}, e.closedPositions...)
	if len(e.closedPositions) > 20 {
		e.closedPositions = e.closedPositions[:20]
	}
}

func (e *BotEngine) takePartialProfitLocked(position *PaperPosition, markPrice float64, tp1SizePct float64) float64 {
	if position == nil || position.RemainingSize <= 0 || position.TP1Hit {
		return 0
	}
	closeSize := position.SizeBase * tp1SizePct
	if closeSize <= 0 || closeSize >= position.RemainingSize {
		closeSize = position.RemainingSize
	}
	realized := realizedPnLForSize(*position, markPrice, closeSize)
	position.RealizedPnL += realized
	position.RemainingSize -= closeSize
	if position.RemainingSize < 0 {
		position.RemainingSize = 0
	}
	position.TP1Hit = true
	position.StopPrice = position.EntryPrice
	position.ExitPrice = markPrice
	position.ExitReason = "take_profit_1_partial"
	if position.RemainingSize == 0 {
		position.Status = "closed"
		position.TP2Hit = true
	}
	return realized
}

func (e *BotEngine) upsertBar(rt *marketRuntime, trade TradeTick) {
	start := trade.Timestamp.UTC().Truncate(e.cfg.BarInterval)
	if len(rt.bars) == 0 || !rt.bars[len(rt.bars)-1].Start.Equal(start) {
		bar := Bar{
			Start:    start,
			Open:     trade.Price,
			High:     trade.Price,
			Low:      trade.Price,
			Close:    trade.Price,
			Volume:   trade.Size,
			Notional: trade.USDNotional,
			Delta:    signedNotional(trade),
		}
		rt.bars = append(rt.bars, bar)
		return
	}

	bar := &rt.bars[len(rt.bars)-1]
	if trade.Price > bar.High {
		bar.High = trade.Price
	}
	if trade.Price < bar.Low {
		bar.Low = trade.Price
	}
	bar.Close = trade.Price
	bar.Volume += trade.Size
	bar.Notional += trade.USDNotional
	bar.Delta += signedNotional(trade)
}

func (e *BotEngine) currentAnchor(rt *marketRuntime, now time.Time) time.Time {
	sessionStart := utcSessionAnchor(now)
	if rt.sessionAnchor.IsZero() || !rt.sessionAnchor.Equal(sessionStart) {
		rt.sessionAnchor = sessionStart
	}
	if rt.shockAnchor.After(rt.sessionAnchor) {
		return rt.shockAnchor
	}
	return rt.sessionAnchor
}

func buildTradeLevels(direction BotDirection, entry float64, f BotFeatures) (float64, float64, float64) {
	stopDistance := math.Max(2*f.TickSize, math.Max(0.5*f.Sigma, 0.25*f.ATR10m))
	if stopDistance <= 0 {
		stopDistance = math.Max(f.TickSize*2, entry*0.002)
	}

	switch direction {
	case DirectionLong:
		stop := entry - stopDistance
		if f.Lower2 > 0 && f.Lower2 < stop {
			stop = f.Lower2 - f.TickSize
		}
		tp1 := f.AVWAP
		if tp1 <= entry {
			tp1 = entry + stopDistance*1.5
		}
		tp2 := f.Upper1
		if tp2 <= tp1 {
			tp2 = entry + stopDistance*2.5
		}
		return stop, tp1, tp2
	default:
		stop := entry + stopDistance
		if f.Upper2 > stop {
			stop = f.Upper2 + f.TickSize
		}
		tp1 := f.AVWAP
		if tp1 >= entry {
			tp1 = entry - stopDistance*1.5
		}
		tp2 := f.Lower1
		if tp2 >= tp1 || tp2 == 0 {
			tp2 = entry - stopDistance*2.5
		}
		return stop, tp1, tp2
	}
}

func computeAVWAP(trades []TradeTick, anchor time.Time) (float64, float64) {
	var sumVolume, sumPV float64
	filtered := make([]TradeTick, 0, len(trades))
	for _, trade := range trades {
		if trade.Timestamp.Before(anchor) {
			continue
		}
		filtered = append(filtered, trade)
		sumVolume += trade.Size
		sumPV += trade.Price * trade.Size
	}
	if sumVolume == 0 {
		return 0, 0
	}
	avwap := sumPV / sumVolume
	var weightedVar float64
	for _, trade := range filtered {
		diff := trade.Price - avwap
		weightedVar += trade.Size * diff * diff
	}
	return avwap, math.Sqrt(weightedVar / sumVolume)
}

func computeVolumeProfile(trades []TradeTick, from time.Time, tickSize float64) (float64, float64, float64) {
	if tickSize <= 0 {
		return 0, 0, 0
	}

	bins := map[int]float64{}
	var total float64
	for _, trade := range trades {
		if trade.Timestamp.Before(from) {
			continue
		}
		bin := int(math.Round(trade.Price / tickSize))
		weight := trade.USDNotional
		if weight == 0 {
			weight = trade.Price * trade.Size
		}
		bins[bin] += weight
		total += weight
	}
	if len(bins) == 0 || total == 0 {
		return 0, 0, 0
	}

	keys := make([]int, 0, len(bins))
	for key := range bins {
		keys = append(keys, key)
	}
	sort.Ints(keys)

	pocBin := keys[0]
	for _, key := range keys[1:] {
		if bins[key] > bins[pocBin] {
			pocBin = key
		}
	}

	valueArea := map[int]struct{}{pocBin: {}}
	low := pocBin
	high := pocBin
	accum := bins[pocBin]
	target := total * 0.70
	for accum < target {
		leftVol := bins[low-1]
		rightVol := bins[high+1]
		if leftVol == 0 && rightVol == 0 {
			break
		}
		if rightVol > leftVol {
			high++
			valueArea[high] = struct{}{}
			accum += rightVol
		} else {
			low--
			valueArea[low] = struct{}{}
			accum += leftVol
		}
	}

	return float64(pocBin) * tickSize, float64(low) * tickSize, float64(high) * tickSize
}

func computeATR(bars []Bar, periods int) float64 {
	if len(bars) < 2 {
		return 0
	}
	start := len(bars) - periods
	if start < 1 {
		start = 1
	}
	var total float64
	count := 0
	for i := start; i < len(bars); i++ {
		prevClose := bars[i-1].Close
		tr := math.Max(bars[i].High-bars[i].Low, math.Max(math.Abs(bars[i].High-prevClose), math.Abs(bars[i].Low-prevClose)))
		total += tr
		count++
	}
	if count == 0 {
		return 0
	}
	return total / float64(count)
}

func computeDelta(trades []TradeTick, now time.Time) (float64, float64) {
	cutoff := now.Add(-time.Minute)
	sessionStart := utcSessionAnchor(now)
	var delta1m, cumDelta float64
	for _, trade := range trades {
		signed := signedNotional(trade)
		if !trade.Timestamp.Before(cutoff) {
			delta1m += signed
		}
		if !trade.Timestamp.Before(sessionStart) {
			cumDelta += signed
		}
	}
	return delta1m, cumDelta
}

func computeBookImbalance(book BookSnapshot, depth int) float64 {
	var bids, asks float64
	for i := 0; i < len(book.Bids) && i < depth; i++ {
		bids += book.Bids[i].Size
	}
	for i := 0; i < len(book.Asks) && i < depth; i++ {
		asks += book.Asks[i].Size
	}
	denom := bids + asks
	if denom == 0 {
		return 0
	}
	return (bids - asks) / denom
}

func computeSpreadPct(book BookSnapshot, price float64) float64 {
	if len(book.Bids) == 0 || len(book.Asks) == 0 || price == 0 {
		return 0
	}
	spread := book.Asks[0].Price - book.Bids[0].Price
	if spread <= 0 {
		return 0
	}
	return spread / price
}

func computeAbsorption(rt *marketRuntime, now time.Time, window time.Duration, tickSize float64) (float64, float64) {
	cutoff := now.Add(-window)
	var buyNotional, sellNotional float64
	startPrice := rt.features.Price
	if startPrice == 0 && len(rt.trades) > 0 {
		startPrice = rt.trades[len(rt.trades)-1].Price
	}
	minPrice := startPrice
	maxPrice := startPrice

	for _, trade := range rt.trades {
		if trade.Timestamp.Before(cutoff) {
			continue
		}
		if trade.AggressiveBuy {
			buyNotional += trade.USDNotional
		} else {
			sellNotional += trade.USDNotional
		}
		if minPrice == 0 || trade.Price < minPrice {
			minPrice = trade.Price
		}
		if trade.Price > maxPrice {
			maxPrice = trade.Price
		}
	}

	if tickSize <= 0 {
		tickSize = 0.0001
	}
	downsideProgress := math.Max(0, startPrice-minPrice)
	upsideProgress := math.Max(0, maxPrice-startPrice)
	longScore := sellNotional / math.Max(downsideProgress, tickSize)
	shortScore := buyNotional / math.Max(upsideProgress, tickSize)
	return longScore, shortScore
}

func computeTrendMetrics(bars []Bar, avwap float64) (float64, float64, float64) {
	if len(bars) < 3 || avwap == 0 {
		return 0, 0, 0
	}
	lookback := 20
	if len(bars) < lookback {
		lookback = len(bars)
	}
	subset := bars[len(bars)-lookback:]
	var returns []float64
	for i := 1; i < len(subset); i++ {
		if subset[i-1].Close == 0 {
			continue
		}
		returns = append(returns, (subset[i].Close-subset[i-1].Close)/subset[i-1].Close)
	}
	vol := standardDeviation(returns)
	if vol == 0 {
		vol = 1e-9
	}
	trendBias := (subset[len(subset)-1].Close - subset[0].Close) / (subset[0].Close * vol)
	crossings := 0
	prevAbove := subset[0].Close >= avwap
	for _, bar := range subset[1:] {
		above := bar.Close >= avwap
		if above != prevAbove {
			crossings++
		}
		prevAbove = above
	}
	crossingRate := float64(crossings) / math.Max(float64(len(subset)-1), 1)
	return trendBias, crossingRate, vol
}

func inferTickSize(book BookSnapshot, price float64) float64 {
	var diffs []float64
	for i := 1; i < len(book.Bids); i++ {
		diff := math.Abs(book.Bids[i-1].Price - book.Bids[i].Price)
		if diff > 0 {
			diffs = append(diffs, diff)
		}
	}
	for i := 1; i < len(book.Asks); i++ {
		diff := math.Abs(book.Asks[i-1].Price - book.Asks[i].Price)
		if diff > 0 {
			diffs = append(diffs, diff)
		}
	}
	if len(diffs) > 0 {
		sort.Float64s(diffs)
		return diffs[0]
	}
	switch {
	case price >= 1000:
		return 0.01
	case price >= 100:
		return 0.001
	case price >= 10:
		return 0.0001
	case price >= 1:
		return 0.00001
	default:
		return 0.000001
	}
}

func mergeBookSide(existing []BookLevel, updates []BookLevel, desc bool) []BookLevel {
	if len(updates) == 0 {
		return existing
	}

	index := make(map[float64]float64, len(existing))
	for _, level := range existing {
		if level.Size > 0 {
			index[level.Price] = level.Size
		}
	}
	for _, level := range updates {
		if level.Size <= 0 {
			delete(index, level.Price)
			continue
		}
		index[level.Price] = level.Size
	}

	out := make([]BookLevel, 0, len(index))
	for price, size := range index {
		out = append(out, BookLevel{Price: price, Size: size})
	}
	sort.Slice(out, func(i, j int) bool {
		if desc {
			return out[i].Price > out[j].Price
		}
		return out[i].Price < out[j].Price
	})
	return out
}

func bestEntryPrice(book BookSnapshot, fallback float64, direction BotDirection) float64 {
	switch direction {
	case DirectionLong:
		if len(book.Asks) > 0 && book.Asks[0].Price > 0 {
			return book.Asks[0].Price
		}
	default:
		if len(book.Bids) > 0 && book.Bids[0].Price > 0 {
			return book.Bids[0].Price
		}
	}
	return fallback
}

func realizedPnL(pos PaperPosition, exitPrice float64) float64 {
	return realizedPnLForSize(pos, exitPrice, pos.SizeBase)
}

func realizedPnLForSize(pos PaperPosition, exitPrice float64, sizeBase float64) float64 {
	if sizeBase == 0 {
		return 0
	}
	switch pos.Direction {
	case DirectionLong:
		return (exitPrice - pos.EntryPrice) * sizeBase
	default:
		return (pos.EntryPrice - exitPrice) * sizeBase
	}
}

func appendMetric(values []float64, v float64, max int) []float64 {
	if v <= 0 {
		return values
	}
	values = append(values, v)
	if len(values) > max {
		values = values[len(values)-max:]
	}
	return values
}

func percentile(values []float64, p float64) float64 {
	if len(values) == 0 {
		return 0
	}
	cp := make([]float64, len(values))
	copy(cp, values)
	sort.Float64s(cp)
	idx := int(math.Round(float64(len(cp)-1) * p))
	if idx < 0 {
		idx = 0
	}
	if idx >= len(cp) {
		idx = len(cp) - 1
	}
	return cp[idx]
}

func isExtreme(history []float64, value float64) bool {
	if len(history) < 20 {
		return value > 0
	}
	return value >= percentile(history, 0.85)
}

func lastMetric(values []float64) float64 {
	if len(values) == 0 {
		return 0
	}
	return values[len(values)-1]
}

func sideRatio(bars []Bar, avwap float64, above bool) float64 {
	if len(bars) == 0 || avwap == 0 {
		return 0
	}
	lookback := 20
	if len(bars) < lookback {
		lookback = len(bars)
	}
	subset := bars[len(bars)-lookback:]
	count := 0
	for _, bar := range subset {
		if above && bar.Close >= avwap {
			count++
		}
		if !above && bar.Close <= avwap {
			count++
		}
	}
	return float64(count) / float64(len(subset))
}

func signalGrade(score int) string {
	switch {
	case score >= 85:
		return "A+"
	case score >= 75:
		return "A"
	case score >= 65:
		return "B"
	default:
		return "C"
	}
}

func distanceTicks(a, b, tick float64) float64 {
	if tick == 0 {
		return 999
	}
	return math.Abs(a-b) / tick
}

func normalizedDistance(a, b, sigma float64) float64 {
	if sigma == 0 {
		return math.Abs(a - b)
	}
	return math.Abs(a-b) / sigma
}

func standardDeviation(values []float64) float64 {
	if len(values) == 0 {
		return 0
	}
	var sum float64
	for _, value := range values {
		sum += value
	}
	mean := sum / float64(len(values))
	var variance float64
	for _, value := range values {
		diff := value - mean
		variance += diff * diff
	}
	return math.Sqrt(variance / float64(len(values)))
}

func signedNotional(trade TradeTick) float64 {
	if trade.AggressiveBuy {
		return trade.USDNotional
	}
	return -trade.USDNotional
}

func filterTradesAfter(trades []TradeTick, cutoff time.Time) []TradeTick {
	idx := 0
	for idx < len(trades) && trades[idx].Timestamp.Before(cutoff) {
		idx++
	}
	if idx == 0 {
		return trades
	}
	out := make([]TradeTick, len(trades)-idx)
	copy(out, trades[idx:])
	return out
}

func filterBarsAfter(bars []Bar, cutoff time.Time) []Bar {
	idx := 0
	for idx < len(bars) && bars[idx].Start.Before(cutoff) {
		idx++
	}
	if idx == 0 {
		return bars
	}
	out := make([]Bar, len(bars)-idx)
	copy(out, bars[idx:])
	return out
}

func utcSessionAnchor(now time.Time) time.Time {
	utc := now.UTC()
	return time.Date(utc.Year(), utc.Month(), utc.Day(), 0, 0, 0, 0, time.UTC)
}

func matchRequestedSymbol(symbol string, requested []string) bool {
	symbol = strings.ToUpper(symbol)
	for _, req := range requested {
		if symbol == req {
			return true
		}
	}
	return false
}

func envString(key, fallback string) string {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback
	}
	return value
}

func envCSV(key, fallback string) []string {
	raw := envString(key, fallback)
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part != "" {
			out = append(out, part)
		}
	}
	return out
}

func envBool(key string, fallback bool) bool {
	raw := strings.TrimSpace(strings.ToLower(os.Getenv(key)))
	if raw == "" {
		return fallback
	}
	return raw == "1" || raw == "true" || raw == "yes" || raw == "on"
}

func envInt(key string, fallback int) int {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback
	}
	value, err := strconv.Atoi(raw)
	if err != nil {
		return fallback
	}
	return value
}

func envFloat(key string, fallback float64) float64 {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback
	}
	value, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return fallback
	}
	return value
}

func envDuration(key string, fallback time.Duration) time.Duration {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback
	}
	if value, err := time.ParseDuration(raw); err == nil {
		return value
	}
	if seconds, err := strconv.Atoi(raw); err == nil {
		return time.Duration(seconds) * time.Second
	}
	return fallback
}

func (e *BotEngine) DebugLog(format string, args ...any) {
	log.Printf("[bot] "+format, args...)
}

func (e *BotEngine) String() string {
	return fmt.Sprintf("BotEngine{running:%v mode:%s markets:%d}", e.running, e.cfg.Mode, len(e.marketsByID))
}
