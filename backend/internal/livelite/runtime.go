package livelite

import (
	"context"
	"fmt"
	"log"
	"math"
	"sort"
	"strings"
	"sync"
	"time"

	adapterlighter "github.com/SpaceCadetOG/lighter-cloud-bot/backend/adapters/lighter"
	"github.com/SpaceCadetOG/lighter-cloud-bot/backend/internal/appenv"
	"github.com/SpaceCadetOG/lighter-cloud-bot/backend/internal/discovery"
	"github.com/SpaceCadetOG/lighter-cloud-bot/backend/internal/gate"
	"github.com/SpaceCadetOG/lighter-cloud-bot/backend/internal/inplay"
	"github.com/SpaceCadetOG/lighter-cloud-bot/backend/internal/market"
	"github.com/SpaceCadetOG/lighter-cloud-bot/backend/internal/reliability"
	"github.com/SpaceCadetOG/lighter-cloud-bot/backend/internal/risk"
	"github.com/SpaceCadetOG/lighter-cloud-bot/backend/internal/stats"
	"github.com/SpaceCadetOG/lighter-cloud-bot/backend/internal/throttle"
)

type Config struct {
	Interval            time.Duration
	WSURL               string
	Discovery           discovery.Config
	LongTracker         inplay.Config
	ShortTracker        inplay.Config
	Gate                gate.Config
	Risk                risk.Config
	EventLogPath        string
	EventStdout         bool
	DryRun              bool
	EnableExecution     bool
	MaxCandidates       int
	MaxOrdersPerCycle   int
	OrderSizeUSD        float64
	Leverage            float64
	HoldHours           float64
	CooldownWindow      time.Duration
	DedupeWindow        time.Duration
	SideFilter          string
	ATRMultiplier       float64
	SpreadBufferBps     float64
	BookDepthLevels     int
	BookWatchTopN       int
	UseConfidenceSort   bool
	ConfidenceWeight    float64
	UseCompletenessSort bool
	CompletenessWeight  float64
	UseReliabilitySort  bool
	ReliabilityWeight   float64
	ReserveMode         string
	ReservePct          float64
	ReserveFixed        float64
	MarginMode          string
	MarginPct           float64
	MarginFixed         float64
	MarginMin           float64
	MarginMax           float64
	Slots               int
}

type Candidate struct {
	Symbol         string        `json:"symbol"`
	MarketID       int           `json:"market_id"`
	Side           string        `json:"side"`
	Score          float64       `json:"score"`
	Grade          string        `json:"grade"`
	Rank           float64       `json:"rank"`
	State          inplay.State  `json:"state"`
	EntryPrice     float64       `json:"entry_price"`
	StopPrice      float64       `json:"stop_price"`
	TakeProfit1    float64       `json:"take_profit_1"`
	TakeProfit2    float64       `json:"take_profit_2"`
	NotionalUSD    float64       `json:"notional_usd"`
	VolumeRatio    float64       `json:"volume_ratio"`
	InPlayScore    float64       `json:"in_play_score"`
	SpreadBps      float64       `json:"spread_bps"`
	BookImbalance  float64       `json:"book_imbalance"`
	TopBidDepth    float64       `json:"top_bid_depth"`
	TopAskDepth    float64       `json:"top_ask_depth"`
	Confidence     float64       `json:"confidence"`
	Completeness   float64       `json:"completeness"`
	Priority       float64       `json:"priority"`
	ReliabilityAdj float64       `json:"reliability_adj"`
	Approved       bool          `json:"approved"`
	RejectReason   string        `json:"reject_reason,omitempty"`
	Gate           gate.Decision `json:"gate"`
	Risk           risk.Decision `json:"risk"`
	Market         market.Scored `json:"market"`
}

type pricePoint struct {
	At    time.Time
	Price float64
}

type accountState struct {
	adapterlighter.AccountSnapshot
	LastUpdated time.Time `json:"last_updated"`
	Source      string    `json:"source"`
}

type Execution struct {
	Candidate Candidate `json:"candidate"`
	Simulated bool      `json:"simulated"`
	Submitted bool      `json:"submitted"`
	OrderID   string    `json:"order_id,omitempty"`
	Message   string    `json:"message,omitempty"`
	Error     string    `json:"error,omitempty"`
	At        time.Time `json:"at"`
}

type Snapshot struct {
	GeneratedAt  time.Time       `json:"generated_at"`
	Markets      []market.Scored `json:"markets"`
	InPlay       []market.Scored `json:"in_play"`
	Longs        []market.Scored `json:"longs"`
	Shorts       []market.Scored `json:"shorts"`
	LongEntries  []inplay.Entry  `json:"long_entries"`
	ShortEntries []inplay.Entry  `json:"short_entries"`
	Candidates   []Candidate     `json:"candidates"`
	Executions   []Execution     `json:"executions,omitempty"`
}

type Runtime struct {
	client          *adapterlighter.Client
	cfg             Config
	longTracker     *inplay.Tracker
	shortTracker    *inplay.Tracker
	cooldown        *throttle.Cooldown
	dedupe          *throttle.Dedupe
	logger          *stats.EventLogger
	books           map[int]bookSnapshot
	bookFeedOn      bool
	bookConnected   bool
	bookConnectedAt time.Time
	bookWarnings    map[int]time.Time
	priceHistory    map[string][]pricePoint
	reliability     *reliability.InMemoryStore
	account         accountState

	mu   sync.RWMutex
	last Snapshot
}

func DefaultConfig() Config {
	discoveryCfg := discovery.DefaultConfig()
	return Config{
		Interval:            15 * time.Second,
		WSURL:               "wss://mainnet.zklighter.elliot.ai/stream?readonly=true",
		Discovery:           discoveryCfg,
		LongTracker:         inplay.Config{MinGrade: "B", MinVolumeUSD: discoveryCfg.MinVolumeUSD, HistoryN: 5, RiseN: 3, DropGradeScans: 2, FallScans: 2, TTL: 30 * time.Minute},
		ShortTracker:        inplay.Config{MinGrade: "B", MinVolumeUSD: discoveryCfg.MinVolumeUSD, HistoryN: 5, RiseN: 3, DropGradeScans: 2, FallScans: 2, TTL: 30 * time.Minute},
		Gate:                gate.DefaultConfig(),
		Risk:                risk.DefaultConfig(),
		EventLogPath:        "logs/live-lite.jsonl",
		DryRun:              true,
		EnableExecution:     false,
		MaxCandidates:       6,
		MaxOrdersPerCycle:   1,
		OrderSizeUSD:        25,
		Leverage:            5,
		HoldHours:           8,
		CooldownWindow:      30 * time.Minute,
		DedupeWindow:        10 * time.Minute,
		SideFilter:          "both",
		ATRMultiplier:       1.5,
		SpreadBufferBps:     5,
		BookDepthLevels:     5,
		BookWatchTopN:       24,
		UseConfidenceSort:   true,
		ConfidenceWeight:    1.0,
		UseCompletenessSort: true,
		CompletenessWeight:  1.0,
		UseReliabilitySort:  false,
		ReliabilityWeight:   1.0,
		ReserveMode:         "dynamic",
		ReservePct:          0.20,
		ReserveFixed:        25,
		MarginMode:          "dynamic",
		MarginPct:           0.10,
		MarginFixed:         10,
		MarginMin:           5,
		MarginMax:           100,
		Slots:               4,
	}
}

func LoadConfigFromEnv() Config {
	cfg := DefaultConfig()
	cfg.Interval = appenv.Duration("LIVE_INTERVAL", cfg.Interval)
	cfg.WSURL = appenv.String("LIGHTER_WS_URL", cfg.WSURL)
	cfg.EventLogPath = appenv.String("LIVE_EVENT_LOG", cfg.EventLogPath)
	cfg.EventStdout = appenv.Bool("LIVE_EVENT_STDOUT", false)
	cfg.DryRun = appenv.Bool("LIVE_DRY_RUN", cfg.DryRun)
	cfg.EnableExecution = appenv.Bool("LIVE_ENABLE_LIVE_TRADING", cfg.EnableExecution)
	cfg.MaxCandidates = appenv.Int("LIVE_MAX_CANDIDATES", cfg.MaxCandidates)
	cfg.MaxOrdersPerCycle = appenv.Int("LIVE_MAX_ORDERS_PER_CYCLE", cfg.MaxOrdersPerCycle)
	cfg.OrderSizeUSD = appenv.Float("LIVE_ORDER_SIZE_USD", cfg.OrderSizeUSD)
	cfg.Leverage = appenv.Float("LIVE_LEVERAGE", cfg.Leverage)
	cfg.HoldHours = appenv.Float("LIVE_HOLD_HOURS", cfg.HoldHours)
	cfg.CooldownWindow = appenv.Duration("LIVE_SYMBOL_COOLDOWN", cfg.CooldownWindow)
	cfg.DedupeWindow = appenv.Duration("LIVE_INTENT_DEDUPE", cfg.DedupeWindow)
	cfg.SideFilter = strings.ToLower(appenv.String("LIVE_SIDE_FILTER", cfg.SideFilter))
	cfg.ATRMultiplier = appenv.Float("ATR_MULTIPLIER", cfg.ATRMultiplier)
	cfg.SpreadBufferBps = appenv.Float("SPREAD_BUFFER_BPS", cfg.SpreadBufferBps)
	cfg.BookDepthLevels = appenv.Int("BOOK_DEPTH_LEVELS", cfg.BookDepthLevels)
	cfg.BookWatchTopN = appenv.Int("LIVE_BOOK_WATCH_TOPN", cfg.BookWatchTopN)
	cfg.UseConfidenceSort = appenv.Bool("RANK_ENABLE_CONFIDENCE", cfg.UseConfidenceSort)
	cfg.UseCompletenessSort = appenv.Bool("RANK_ENABLE_DATA_INTEGRITY", cfg.UseCompletenessSort)
	cfg.UseReliabilitySort = appenv.Bool("RANK_ENABLE_RELIABILITY", cfg.UseReliabilitySort)
	cfg.ConfidenceWeight = appenv.Float("LIVE_SORT_CONFIDENCE_WEIGHT", cfg.ConfidenceWeight)
	cfg.CompletenessWeight = appenv.Float("LIVE_SORT_COMPLETENESS_WEIGHT", cfg.CompletenessWeight)
	cfg.ReliabilityWeight = appenv.Float("LIVE_SORT_RELIABILITY_WEIGHT", cfg.ReliabilityWeight)
	cfg.ReserveMode = strings.ToLower(appenv.String("TRADE_RESERVE_MODE", cfg.ReserveMode))
	cfg.ReservePct = appenv.Float("TRADE_RESERVE_PCT", cfg.ReservePct)
	cfg.ReserveFixed = appenv.Float("TRADE_RESERVE_FIXED", cfg.ReserveFixed)
	cfg.MarginMode = strings.ToLower(appenv.String("TRADE_MARGIN_MODE", cfg.MarginMode))
	cfg.MarginPct = appenv.Float("TRADE_MARGIN_PCT", cfg.MarginPct)
	cfg.MarginFixed = appenv.Float("TRADE_MARGIN_FIXED", cfg.MarginFixed)
	cfg.MarginMin = appenv.Float("TRADE_MARGIN_MIN", cfg.MarginMin)
	cfg.MarginMax = appenv.Float("TRADE_MARGIN_MAX", cfg.MarginMax)
	cfg.Slots = appenv.Int("TRADE_SLOTS", cfg.Slots)

	cfg.Discovery.TopN = appenv.Int("LIVE_DISCOVERY_TOPN", cfg.Discovery.TopN)
	cfg.Discovery.MinInPlay = appenv.Float("LIVE_MIN_INPLAY", cfg.Discovery.MinInPlay)
	cfg.Discovery.MinSideScore = appenv.Float("LIVE_MIN_SIDE_SCORE", cfg.Discovery.MinSideScore)
	cfg.Discovery.MinVolumeUSD = appenv.Float("LIVE_MIN_VOLUME_USD", cfg.Discovery.MinVolumeUSD)

	cfg.Gate.MinGrade = appenv.String("LIVE_GATE_MIN_GRADE", cfg.Gate.MinGrade)
	cfg.Gate.MinScore = appenv.Float("LIVE_GATE_MIN_SCORE", cfg.Gate.MinScore)
	cfg.Gate.MinSlope = appenv.Float("LIVE_GATE_MIN_SLOPE", cfg.Gate.MinSlope)
	cfg.Gate.RequireVolumeSpike = appenv.Bool("LIVE_GATE_REQUIRE_VOLUME_SPIKE", cfg.Gate.RequireVolumeSpike)
	cfg.Gate.MinVolumeRatio = appenv.Float("LIVE_GATE_MIN_VOLUME_RATIO", cfg.Gate.MinVolumeRatio)
	cfg.Gate.RequireMTF = appenv.Bool("LIVE_GATE_REQUIRE_MTF", cfg.Gate.RequireMTF)
	cfg.Gate.RequireRegime = appenv.Bool("LIVE_GATE_REQUIRE_REGIME", cfg.Gate.RequireRegime)
	cfg.LongTracker.EnableStateDecay = appenv.Bool("RANK_ENABLE_STATE_DECAY", true)
	cfg.ShortTracker.EnableStateDecay = appenv.Bool("RANK_ENABLE_STATE_DECAY", true)
	cfg.LongTracker.StateDecayMin = appenv.Float("RANK_STATE_DECAY_MIN", 25)
	cfg.ShortTracker.StateDecayMin = appenv.Float("RANK_STATE_DECAY_MIN", 25)
	cfg.LongTracker.EnableStalenessPenalty = appenv.Bool("RANK_ENABLE_STALENESS_PENALTY", true)
	cfg.ShortTracker.EnableStalenessPenalty = appenv.Bool("RANK_ENABLE_STALENESS_PENALTY", true)
	cfg.LongTracker.StaleImpulseMin = appenv.Float("RANK_STALE_IMPULSE_MIN", 20)
	cfg.ShortTracker.StaleImpulseMin = appenv.Float("RANK_STALE_IMPULSE_MIN", 20)

	cfg.Risk.Enabled = appenv.Bool("LIVE_RISK_ENABLED", cfg.Risk.Enabled)
	cfg.Risk.MinLiqBufferMult = appenv.Float("LIVE_RISK_MIN_LIQ_BUFFER", cfg.Risk.MinLiqBufferMult)
	cfg.Risk.MaxFundingCostR = appenv.Float("LIVE_RISK_MAX_FUNDING_R", cfg.Risk.MaxFundingCostR)
	cfg.Risk.MaxSpreadBps = appenv.Float("LIVE_RISK_MAX_SPREAD_BPS", cfg.Risk.MaxSpreadBps)
	cfg.Risk.MinBookImbalance = appenv.Float("LIVE_RISK_MIN_BOOK_IMBALANCE", cfg.Risk.MinBookImbalance)
	cfg.Risk.MaxRecentSlippageBps = appenv.Float("LIVE_RISK_MAX_SLIPPAGE_BPS", cfg.Risk.MaxRecentSlippageBps)
	if cfg.BookDepthLevels < 1 {
		cfg.BookDepthLevels = 5
	}
	if cfg.ATRMultiplier <= 0 {
		cfg.ATRMultiplier = 1.5
	}
	if cfg.SpreadBufferBps <= 0 {
		cfg.SpreadBufferBps = 5
	}
	if cfg.BookWatchTopN < 1 {
		cfg.BookWatchTopN = 24
	}
	if cfg.Slots < 1 {
		cfg.Slots = 1
	}
	if cfg.MarginMin <= 0 {
		cfg.MarginMin = 5
	}
	return cfg
}

func NewRuntime(client *adapterlighter.Client, cfg Config) *Runtime {
	return &Runtime{
		client:       client,
		cfg:          cfg,
		longTracker:  inplay.NewTracker("long", cfg.LongTracker),
		shortTracker: inplay.NewTracker("short", cfg.ShortTracker),
		cooldown:     throttle.NewCooldown(cfg.CooldownWindow),
		dedupe:       throttle.NewDedupe(cfg.DedupeWindow),
		logger:       stats.NewEventLogger(cfg.EventLogPath, cfg.EventLogPath != "" || cfg.EventStdout, cfg.EventStdout, cfg.DryRun || !cfg.EnableExecution),
		books:        map[int]bookSnapshot{},
		bookWarnings: map[int]time.Time{},
		priceHistory: map[string][]pricePoint{},
		reliability: reliability.NewInMemoryStore(reliability.Config{
			Enabled:    appenv.Bool("RANK_ENABLE_RELIABILITY", false),
			MaxPenalty: appenv.Float("RANK_RELIABILITY_MAX_PENALTY", 8),
			MaxBonus:   appenv.Float("RANK_RELIABILITY_MAX_BONUS", 4),
		}),
	}
}

func (r *Runtime) Scan(ctx context.Context) (Snapshot, error) {
	now := time.Now().UTC()
	rows, err := r.client.Markets(ctx)
	if err != nil {
		return Snapshot{}, err
	}
	r.refreshAccountState(ctx, now)
	r.recordPriceHistory(now, rows)
	rows = r.enrichMarkets(now, rows)

	scored := market.ScoreAndFilter(rows)
	inPlayRows := discovery.Select(scored, r.cfg.Discovery)
	longRows := discovery.SelectDirectional(scored, "long", r.cfg.Discovery)
	shortRows := discovery.SelectDirectional(scored, "short", r.cfg.Discovery)
	r.ensureOrderBookFeed(ctx, scored, inPlayRows, longRows, shortRows)

	r.longTracker.Update(now, longRows)
	r.shortTracker.Update(now, shortRows)

	longEntries := r.longTracker.Entries()
	shortEntries := r.shortTracker.Entries()
	candidates := r.buildCandidates(longEntries, shortEntries, scored)

	snapshot := Snapshot{
		GeneratedAt:  now,
		Markets:      scored,
		InPlay:       inPlayRows,
		Longs:        longRows,
		Shorts:       shortRows,
		LongEntries:  longEntries,
		ShortEntries: shortEntries,
		Candidates:   candidates,
	}

	r.mu.Lock()
	r.last = snapshot
	r.mu.Unlock()

	return snapshot, nil
}

func (r *Runtime) RunCycle(ctx context.Context) (Snapshot, error) {
	snapshot, err := r.Scan(ctx)
	if err != nil {
		return Snapshot{}, err
	}
	r.logCandidates(snapshot.Candidates)
	snapshot.Executions = r.execute(ctx, snapshot.Candidates)

	r.mu.Lock()
	r.last = snapshot
	r.mu.Unlock()

	return snapshot, nil
}

func (r *Runtime) Run(ctx context.Context) error {
	if _, err := r.RunCycle(ctx); err != nil {
		return err
	}

	ticker := time.NewTicker(r.cfg.Interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			if _, err := r.RunCycle(ctx); err != nil {
				log.Printf("live-lite cycle error: %v", err)
			}
		}
	}
}

func (r *Runtime) Snapshot() Snapshot {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.last
}

func (r *Runtime) buildCandidates(longEntries, shortEntries []inplay.Entry, scored []market.Scored) []Candidate {
	bySymbol := make(map[string]market.Scored, len(scored))
	for _, row := range scored {
		bySymbol[strings.ToUpper(row.Symbol)] = row
	}

	out := make([]Candidate, 0, len(longEntries)+len(shortEntries))
	if r.cfg.SideFilter != "short" {
		out = append(out, r.candidatesForSide("long", longEntries, bySymbol)...)
	}
	if r.cfg.SideFilter != "long" {
		out = append(out, r.candidatesForSide("short", shortEntries, bySymbol)...)
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].Approved != out[j].Approved {
			return out[i].Approved
		}
		if out[i].Priority == out[j].Priority {
			return out[i].Score > out[j].Score
		}
		return out[i].Priority > out[j].Priority
	})
	if r.cfg.MaxCandidates > 0 && len(out) > r.cfg.MaxCandidates {
		return out[:r.cfg.MaxCandidates]
	}
	return out
}

func (r *Runtime) candidatesForSide(side string, entries []inplay.Entry, bySymbol map[string]market.Scored) []Candidate {
	out := make([]Candidate, 0, len(entries))
	for _, entry := range entries {
		row, ok := bySymbol[strings.ToUpper(entry.Symbol)]
		if !ok {
			continue
		}
		entryPrice := plannedEntryPrice(row)
		if entryPrice <= 0 {
			continue
		}
		spreadBps, imbalance, topBidDepth, topAskDepth := r.bookRiskInputs(row)
		notionalUSD := r.positionNotionalUSD()
		stopPrice := plannedStopPrice(entryPrice, side, row, spreadBps, r.cfg)
		takeProfit1, takeProfit2 := plannedTakeProfits(entryPrice, stopPrice, side)
		orderSide := orderSide(side)
		gateDecision := gate.Evaluate(gate.Input{
			Symbol:      row.Symbol,
			Side:        orderSide,
			Grade:       entry.CurrentGrade,
			Score:       market.SideScore(row, side),
			Slope:       entry.ScoreSlope,
			VolumeRatio: row.VolumeRatio,
			RegimeATR:   math.Abs(row.Change24h),
		}, r.cfg.Gate)
		riskDecision := risk.Approve(r.cfg.Risk, risk.Input{
			Side:          orderSide,
			Entry:         entryPrice,
			Stop:          stopPrice,
			Leverage:      r.cfg.Leverage,
			NotionalUSD:   notionalUSD,
			FundingRate:   row.FundingRate,
			HoldHours:     r.cfg.HoldHours,
			SpreadBps:     spreadBps,
			BookImbalance: imbalance,
			TopBidDepth:   topBidDepth,
			TopAskDepth:   topAskDepth,
			VenueHealthy:  strings.EqualFold(row.Status, "active"),
		})

		approved := gateDecision.Allow && riskDecision.Approved
		rejectReason := ""
		if !gateDecision.Allow {
			rejectReason = strings.Join(gateDecision.Reasons, ",")
		} else if !riskDecision.Approved {
			rejectReason = riskDecision.RejectReason
		}
		reliabilityAdj := 0.0
		if r.reliability != nil {
			reliabilityAdj = r.reliability.Adjustment(row.Symbol)
		}
		priority := r.finalSortRank(entry, row, reliabilityAdj)

		out = append(out, Candidate{
			Symbol:         row.Symbol,
			MarketID:       row.MarketID,
			Side:           strings.ToUpper(side),
			Score:          market.SideScore(row, side),
			Grade:          entry.CurrentGrade,
			Rank:           entry.Rank,
			State:          entry.State,
			EntryPrice:     entryPrice,
			StopPrice:      stopPrice,
			TakeProfit1:    takeProfit1,
			TakeProfit2:    takeProfit2,
			NotionalUSD:    notionalUSD,
			VolumeRatio:    row.VolumeRatio,
			InPlayScore:    row.InPlayScore,
			SpreadBps:      spreadBps,
			BookImbalance:  imbalance,
			TopBidDepth:    topBidDepth,
			TopAskDepth:    topAskDepth,
			Confidence:     row.Confidence,
			Completeness:   row.Completeness,
			Priority:       priority,
			ReliabilityAdj: reliabilityAdj,
			Approved:       approved,
			RejectReason:   rejectReason,
			Gate:           gateDecision,
			Risk:           riskDecision,
			Market:         row,
		})
	}
	return out
}

func (r *Runtime) logCandidates(candidates []Candidate) {
	for _, candidate := range candidates {
		allow := candidate.Approved
		eventType := "INTENT_ACCEPT"
		reason := candidate.RejectReason
		if !candidate.Approved {
			eventType = "INTENT_REJECT"
		}
		r.logger.Emit(stats.Event{
			Type:          eventType,
			Symbol:        candidate.Symbol,
			Side:          candidate.Side,
			Strategy:      "scanner_confluence",
			Score:         candidate.Priority,
			Slope:         candidate.Rank,
			VolumeRatio:   candidate.VolumeRatio,
			EntryPx:       candidate.EntryPrice,
			SpreadBps:     candidate.SpreadBps,
			BookImbalance: candidate.BookImbalance,
			TopBidDepth:   candidate.TopBidDepth,
			TopAskDepth:   candidate.TopAskDepth,
			Reason:        strings.TrimSpace(strings.Join([]string{reason, strings.Join(candidate.Market.DataFlags, "|")}, " ")),
			GateAllow:     &allow,
			GateReasons:   candidate.Gate.Reasons,
		})
	}
}

func (r *Runtime) execute(ctx context.Context, candidates []Candidate) []Execution {
	results := make([]Execution, 0, r.cfg.MaxOrdersPerCycle)
	ordersPlaced := 0
	now := time.Now().UTC()

	for _, candidate := range candidates {
		if !candidate.Approved {
			continue
		}
		if r.cfg.MaxOrdersPerCycle > 0 && ordersPlaced >= r.cfg.MaxOrdersPerCycle {
			break
		}

		if !r.dedupe.Allow(candidate.Symbol, candidate.Side, now) {
			results = append(results, Execution{Candidate: candidate, Simulated: true, Error: "dedupe_blocked", At: now})
			continue
		}
		if !r.cooldown.Allow(candidate.Symbol, now) {
			results = append(results, Execution{Candidate: candidate, Simulated: true, Error: "cooldown_blocked", At: now})
			continue
		}

		if !r.cfg.EnableExecution || r.cfg.DryRun || !r.client.CanTradeLive() {
			message := "execution disabled"
			if r.cfg.DryRun {
				message = "dry-run only"
			} else if !r.client.CanTradeLive() {
				message = "live adapter not configured"
			}
			r.logger.Emit(stats.Event{
				Type:          "ORDER_SIMULATED",
				Simulated:     true,
				Symbol:        candidate.Symbol,
				Side:          candidate.Side,
				Strategy:      "scanner_confluence",
				Score:         candidate.Score,
				EntryPx:       candidate.EntryPrice,
				SpreadBps:     candidate.SpreadBps,
				BookImbalance: candidate.BookImbalance,
				TopBidDepth:   candidate.TopBidDepth,
				TopAskDepth:   candidate.TopAskDepth,
				VolumeRatio:   candidate.VolumeRatio,
				Reason:        message,
			})
			results = append(results, Execution{
				Candidate: candidate,
				Simulated: true,
				Submitted: false,
				Message:   message,
				At:        now,
			})
			ordersPlaced++
			continue
		}

		receipt, err := r.client.PlaceOrder(ctx, adapterlighter.OrderRequest{
			Symbol:        candidate.Symbol,
			Side:          strings.ToLower(orderSide(candidate.Side)),
			Type:          "market",
			SizeUSD:       candidate.NotionalUSD,
			HasSizeUSD:    true,
			Leverage:      r.cfg.Leverage,
			ClientID:      liveLiteClientID(candidate),
			StopLossPrice: candidate.StopPrice,
			TakeProfit1:   candidate.TakeProfit1,
		})
		if err != nil {
			r.logger.Emit(stats.Event{
				Type:          "ORDER_ERROR",
				Symbol:        candidate.Symbol,
				Side:          candidate.Side,
				Strategy:      "scanner_confluence",
				Score:         candidate.Score,
				EntryPx:       candidate.EntryPrice,
				SpreadBps:     candidate.SpreadBps,
				BookImbalance: candidate.BookImbalance,
				TopBidDepth:   candidate.TopBidDepth,
				TopAskDepth:   candidate.TopAskDepth,
				VolumeRatio:   candidate.VolumeRatio,
				Reason:        err.Error(),
			})
			results = append(results, Execution{
				Candidate: candidate,
				Error:     err.Error(),
				At:        now,
			})
			continue
		}

		r.logger.Emit(stats.Event{
			Type:          "ORDER_SUBMIT",
			Symbol:        candidate.Symbol,
			Side:          candidate.Side,
			Strategy:      "scanner_confluence",
			Score:         candidate.Score,
			EntryPx:       receipt.SubmittedPrice,
			SpreadBps:     candidate.SpreadBps,
			BookImbalance: candidate.BookImbalance,
			TopBidDepth:   candidate.TopBidDepth,
			TopAskDepth:   candidate.TopAskDepth,
			VolumeRatio:   candidate.VolumeRatio,
			Reason:        receipt.Message,
		})
		results = append(results, Execution{
			Candidate: candidate,
			Submitted: true,
			OrderID:   receipt.OrderID,
			Message:   receipt.Message,
			At:        now,
		})
		ordersPlaced++
	}
	return results
}

func plannedEntryPrice(row market.Scored) float64 {
	switch {
	case row.MarkPrice > 0:
		return row.MarkPrice
	case row.LastPrice > 0:
		return row.LastPrice
	default:
		return row.IndexPrice
	}
}

func plannedStopPrice(entry float64, side string, row market.Scored, spreadBps float64, cfg Config) float64 {
	if entry <= 0 {
		return 0
	}
	atrDistance := estimateATRDistance(entry, row.Change24h) * math.Max(cfg.ATRMultiplier, 1)
	structureDistance := estimateStructureDistance(entry, row)
	bufferBps := math.Max(cfg.SpreadBufferBps, spreadBps)
	spreadBuffer := entry * (bufferBps / 10000)
	dist := math.Max(atrDistance, math.Max(structureDistance, spreadBuffer))
	if strings.EqualFold(side, "short") {
		return entry + dist
	}
	return entry - dist
}

func plannedTakeProfits(entry, stop float64, side string) (float64, float64) {
	riskDistance := math.Abs(entry - stop)
	if riskDistance <= 0 {
		return 0, 0
	}
	if strings.EqualFold(side, "short") {
		return entry - (riskDistance * 1.5), entry - (riskDistance * 2.5)
	}
	return entry + (riskDistance * 1.5), entry + (riskDistance * 2.5)
}

func estimateATRDistance(entry, move24h float64) float64 {
	if entry <= 0 {
		return 0
	}
	pct := math.Abs(move24h) / 100
	pct = math.Max(0.0035, math.Min(0.02, pct*0.20))
	return entry * pct
}

func estimateStructureDistance(entry float64, row market.Scored) float64 {
	if entry <= 0 {
		return 0
	}
	basis := (math.Abs(row.BasisPct) / 100) * entry
	moveExpansion := entry * math.Min(math.Abs(row.Change24h)/100*0.10, 0.015)
	return math.Max(basis, moveExpansion)
}

func orderSide(side string) string {
	if strings.EqualFold(side, "short") || strings.EqualFold(side, "SELL") {
		return "SELL"
	}
	return "BUY"
}

func liveLiteClientID(candidate Candidate) string {
	return fmt.Sprintf("live-lite-%s-%s-%d", strings.ToLower(candidate.Side), strings.ToLower(candidate.Symbol), time.Now().Unix())
}

func (r *Runtime) ensureOrderBookFeed(ctx context.Context, scored, inPlayRows, longRows, shortRows []market.Scored) {
	r.mu.Lock()
	if r.bookFeedOn || r.cfg.WSURL == "" {
		r.mu.Unlock()
		return
	}
	marketIDs := watchedMarketIDs(scored, inPlayRows, longRows, shortRows, r.cfg.BookWatchTopN)
	if len(marketIDs) == 0 {
		r.mu.Unlock()
		return
	}
	feed := &orderBookFeed{
		url:       r.cfg.WSURL,
		marketIDs: marketIDs,
		onBook: func(marketID int, snap bookSnapshot) {
			r.mu.Lock()
			r.books[marketID] = snap
			delete(r.bookWarnings, marketID)
			r.mu.Unlock()
		},
		onConnection: func(connected bool, err error) {
			r.mu.Lock()
			r.bookConnected = connected
			if connected {
				r.bookConnectedAt = time.Now().UTC()
			} else {
				r.bookConnectedAt = time.Time{}
			}
			r.mu.Unlock()
			if err != nil {
				log.Printf("live-lite order book feed error: %v", err)
				return
			}
			if connected {
				log.Printf("live-lite order book feed connected for %d markets", len(marketIDs))
			}
		},
	}
	r.bookFeedOn = true
	r.mu.Unlock()

	go feed.Run(ctx)
}

func (r *Runtime) bookRiskInputs(row market.Scored) (float64, float64, float64, float64) {
	r.mu.RLock()
	snap, ok := r.books[row.MarketID]
	lastWarn := r.bookWarnings[row.MarketID]
	connected := r.bookConnected
	connectedAt := r.bookConnectedAt
	r.mu.RUnlock()

	if ok && len(snap.Bids) > 0 && len(snap.Asks) > 0 {
		spreadBps := risk.ComputeSpreadBps(snap.Bids[0].Price, snap.Asks[0].Price)
		imbalance := risk.ComputeBookImbalance(snap.Bids, snap.Asks, r.cfg.BookDepthLevels)
		topBidDepth, topAskDepth := risk.SumTopDepth(snap.Bids, snap.Asks, r.cfg.BookDepthLevels)
		if spreadBps > 0 && imbalance > 0 {
			return spreadBps, imbalance, topBidDepth, topAskDepth
		}
	}

	if !connected || time.Since(connectedAt) < 20*time.Second {
		return conservativeBookRisk(r.cfg)
	}
	if time.Since(lastWarn) > 10*time.Minute {
		log.Printf("live-lite: using conservative orderbook defaults for %s (market_id=%d)", row.Symbol, row.MarketID)
		r.mu.Lock()
		r.bookWarnings[row.MarketID] = time.Now()
		r.mu.Unlock()
	}

	return conservativeBookRisk(r.cfg)
}

func watchedMarketIDs(scored, inPlayRows, longRows, shortRows []market.Scored, limit int) []int {
	if limit <= 0 {
		limit = 24
	}
	seen := make(map[int]struct{}, limit)
	ids := make([]int, 0, limit)
	appendRows := func(rows []market.Scored) {
		for _, row := range rows {
			if len(ids) >= limit {
				return
			}
			if row.MarketID <= 0 {
				continue
			}
			if _, ok := seen[row.MarketID]; ok {
				continue
			}
			seen[row.MarketID] = struct{}{}
			ids = append(ids, row.MarketID)
		}
	}
	appendRows(longRows)
	appendRows(shortRows)
	appendRows(inPlayRows)
	appendRows(scored)
	return ids
}

func conservativeBookRisk(cfg Config) (float64, float64, float64, float64) {
	spreadBps := math.Max(5, cfg.SpreadBufferBps)
	return spreadBps, 0.50, 0, 0
}

func (r *Runtime) refreshAccountState(ctx context.Context, now time.Time) {
	snap, ok, err := r.client.AccountSnapshot(ctx)
	if err != nil {
		log.Printf("live-lite account snapshot error: %v", err)
		return
	}
	if !ok {
		return
	}
	r.mu.Lock()
	r.account = accountState{
		AccountSnapshot: snap,
		LastUpdated:     now,
		Source:          "lighter_account",
	}
	r.mu.Unlock()
}

func (r *Runtime) recordPriceHistory(now time.Time, rows []market.Market) {
	r.mu.Lock()
	defer r.mu.Unlock()

	cutoff := now.Add(-6 * time.Hour)
	for _, row := range rows {
		symbol := strings.ToUpper(strings.TrimSpace(row.Symbol))
		if symbol == "" {
			continue
		}
		price := row.MarkPrice
		if price <= 0 {
			price = row.LastPrice
		}
		if price <= 0 {
			price = row.IndexPrice
		}
		if price <= 0 {
			continue
		}
		history := append(r.priceHistory[symbol], pricePoint{At: now, Price: price})
		keep := history[:0]
		for _, point := range history {
			if point.At.Before(cutoff) {
				continue
			}
			keep = append(keep, point)
		}
		r.priceHistory[symbol] = keep
	}
}

func (r *Runtime) enrichMarkets(now time.Time, rows []market.Market) []market.Market {
	out := make([]market.Market, 0, len(rows))
	for _, row := range rows {
		row = r.enrichBookMetrics(now, row)
		row = r.enrichMomentum(row, now)
		out = append(out, row)
	}
	return out
}

func (r *Runtime) enrichBookMetrics(now time.Time, row market.Market) market.Market {
	r.mu.RLock()
	snap, ok := r.books[row.MarketID]
	r.mu.RUnlock()
	if !ok || len(snap.Bids) == 0 || len(snap.Asks) == 0 {
		return row
	}

	spread := risk.ComputeSpreadBps(snap.Bids[0].Price, snap.Asks[0].Price)
	topBidUSD := risk.SumTopNotional(snap.Bids, r.cfg.BookDepthLevels)
	topAskUSD := risk.SumTopNotional(snap.Asks, r.cfg.BookDepthLevels)
	topBookUSD := math.Min(topBidUSD, topAskUSD)
	clipUSD := math.Max(r.cfg.OrderSizeUSD, market.CurrentRankConfig().TargetClipUSD)
	if acctClip := r.positionNotionalUSD(); acctClip > 0 {
		clipUSD = math.Max(clipUSD, acctClip)
	}
	buySlip := risk.EstimateSlippageBps(snap.Asks, clipUSD)
	sellSlip := risk.EstimateSlippageBps(snap.Bids, clipUSD)
	estSlip := math.Max(buySlip, sellSlip)
	bookTs := snap.Timestamp.Unix()
	row.SpreadBps = floatPtr(spread)
	row.TopBookUSD = floatPtr(topBookUSD)
	row.EstSlippageBps = floatPtr(estSlip)
	row.LastBookTs = &bookTs
	return row
}

func (r *Runtime) enrichMomentum(row market.Market, now time.Time) market.Market {
	r.mu.RLock()
	history := append([]pricePoint(nil), r.priceHistory[strings.ToUpper(strings.TrimSpace(row.Symbol))]...)
	r.mu.RUnlock()
	if len(history) == 0 {
		return row
	}
	if change, ok := pctChangeAtHorizon(history, now, 5*time.Minute); ok {
		row.Change5m = floatPtr(change)
	}
	if change, ok := pctChangeAtHorizon(history, now, 30*time.Minute); ok {
		row.Change30m = floatPtr(change)
	}
	if change, ok := pctChangeAtHorizon(history, now, 4*time.Hour); ok {
		row.Change4h = floatPtr(change)
	}
	return row
}

func pctChangeAtHorizon(history []pricePoint, now time.Time, horizon time.Duration) (float64, bool) {
	if len(history) < 2 {
		return 0, false
	}
	current := history[len(history)-1].Price
	if current <= 0 {
		return 0, false
	}
	target := now.Add(-horizon)
	ref := 0.0
	for i := len(history) - 1; i >= 0; i-- {
		if history[i].At.After(target) {
			continue
		}
		ref = history[i].Price
		break
	}
	if ref <= 0 {
		ref = history[0].Price
	}
	if ref <= 0 || current <= 0 || ref == current && history[0].At.After(target) {
		return 0, false
	}
	return ((current - ref) / ref) * 100, true
}

func floatPtr(value float64) *float64 {
	v := value
	return &v
}

func (r *Runtime) finalSortRank(entry inplay.Entry, row market.Scored, reliabilityAdj float64) float64 {
	priority := entry.Rank
	if r.cfg.UseConfidenceSort {
		w := r.cfg.ConfidenceWeight
		if w <= 0 {
			w = 1
		}
		priority *= 1 + (clampf(row.Confidence, 0, 1) * w)
	}
	if r.cfg.UseCompletenessSort {
		w := r.cfg.CompletenessWeight
		if w < 0 {
			w = 0
		}
		compBoost := 0.80 + 0.20*clampf(row.Completeness, 0, 1)
		priority *= 1 + ((compBoost - 1.0) * w)
	}
	if r.cfg.UseReliabilitySort {
		w := r.cfg.ReliabilityWeight
		if w <= 0 {
			w = 1
		}
		priority += reliabilityAdj * w
	}
	return priority
}

func (r *Runtime) positionNotionalUSD() float64 {
	r.mu.RLock()
	account := r.account
	r.mu.RUnlock()

	if account.EquityUSD <= 0 {
		return r.cfg.OrderSizeUSD
	}
	balance := maxFloat(account.AvailableUSD, account.EquityUSD)
	available := balance
	if account.AvailableUSD > 0 {
		available = account.AvailableUSD
	}

	reserve := r.cfg.ReserveFixed
	switch r.cfg.ReserveMode {
	case "fixed":
		reserve = r.cfg.ReserveFixed
	case "percent":
		reserve = balance * r.cfg.ReservePct
	default:
		reserve = math.Max(r.cfg.ReserveFixed, balance*r.cfg.ReservePct)
	}
	tradable := math.Max(0, math.Min(balance-reserve, available))
	if tradable <= 0 {
		return r.cfg.OrderSizeUSD
	}

	margin := r.cfg.MarginFixed
	switch r.cfg.MarginMode {
	case "fixed":
		margin = r.cfg.MarginFixed
	case "percent":
		margin = balance * r.cfg.MarginPct
	case "slots":
		margin = tradable / float64(maxInt(r.cfg.Slots, 1))
	default:
		percentMargin := balance * r.cfg.MarginPct
		slotMargin := tradable / float64(maxInt(r.cfg.Slots, 1))
		if percentMargin <= 0 {
			percentMargin = slotMargin
		}
		if slotMargin <= 0 {
			slotMargin = percentMargin
		}
		margin = math.Min(percentMargin, slotMargin)
	}

	if r.cfg.MarginMin > 0 {
		margin = math.Max(margin, r.cfg.MarginMin)
	}
	if r.cfg.MarginMax > 0 {
		margin = math.Min(margin, r.cfg.MarginMax)
	}
	margin = math.Min(margin, tradable)
	if margin <= 0 {
		return r.cfg.OrderSizeUSD
	}

	notional := margin * math.Max(r.cfg.Leverage, 1)
	if notional <= 0 {
		return r.cfg.OrderSizeUSD
	}
	return notional
}

func clampf(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func maxFloat(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
