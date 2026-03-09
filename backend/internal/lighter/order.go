package internal

import "time"

type BotMode string

const (
	BotModePaper BotMode = "paper"
	BotModeLive  BotMode = "live"
)

type BotDirection string

const (
	DirectionLong  BotDirection = "long"
	DirectionShort BotDirection = "short"
)

type BotRegime string

const (
	RegimeRotation BotRegime = "rotation"
	RegimeTrend    BotRegime = "trend"
	RegimeChaos    BotRegime = "chaos"
	RegimeWarmup   BotRegime = "warmup"
)

type BotConfig struct {
	Enabled             bool
	Mode                BotMode
	WSURL               string
	Markets             []string
	ProfileWindow       time.Duration
	AbsorptionWindow    time.Duration
	BarInterval         time.Duration
	SignalMinScore      int
	SpreadLimitPct      float64
	RiskPerTradePct     float64
	MaxLeverage         float64
	StartingEquityUSD   float64
	MaxOpenPositions    int
	StabilizationPeriod time.Duration
	TP1SizePct          float64
}

type BookLevel struct {
	Price float64 `json:"price"`
	Size  float64 `json:"size"`
}

type BookSnapshot struct {
	Bids       []BookLevel `json:"bids"`
	Asks       []BookLevel `json:"asks"`
	Nonce      int64       `json:"nonce"`
	BeginNonce int64       `json:"begin_nonce"`
	Timestamp  time.Time   `json:"timestamp"`
}

type TradeTick struct {
	ID             int64     `json:"id"`
	Price          float64   `json:"price"`
	Size           float64   `json:"size"`
	USDNotional    float64   `json:"usd_notional"`
	AggressiveBuy  bool      `json:"aggressive_buy"`
	Timestamp      time.Time `json:"timestamp"`
	BlockTimestamp int64     `json:"block_timestamp"`
}

type MarketStatsSnapshot struct {
	MarketID           int       `json:"market_id"`
	Symbol             string    `json:"symbol"`
	IndexPrice         float64   `json:"index_price"`
	MarkPrice          float64   `json:"mark_price"`
	LastTradePrice     float64   `json:"last_trade_price"`
	OpenInterest       float64   `json:"open_interest"`
	CurrentFundingRate float64   `json:"current_funding_rate"`
	FundingRate        float64   `json:"funding_rate"`
	DailyBaseVolume    float64   `json:"daily_base_volume"`
	DailyQuoteVolume   float64   `json:"daily_quote_volume"`
	DailyPriceLow      float64   `json:"daily_price_low"`
	DailyPriceHigh     float64   `json:"daily_price_high"`
	DailyPriceChange   float64   `json:"daily_price_change"`
	Timestamp          time.Time `json:"timestamp"`
}

type Bar struct {
	Start    time.Time `json:"start"`
	Open     float64   `json:"open"`
	High     float64   `json:"high"`
	Low      float64   `json:"low"`
	Close    float64   `json:"close"`
	Volume   float64   `json:"volume"`
	Notional float64   `json:"notional"`
	Delta    float64   `json:"delta"`
}

type BotFeatures struct {
	TickSize        float64 `json:"tick_size"`
	POC             float64 `json:"poc"`
	VAL             float64 `json:"val"`
	VAH             float64 `json:"vah"`
	AVWAP           float64 `json:"avwap"`
	Sigma           float64 `json:"sigma"`
	Upper1          float64 `json:"upper_1"`
	Lower1          float64 `json:"lower_1"`
	Upper2          float64 `json:"upper_2"`
	Lower2          float64 `json:"lower_2"`
	ATR10m          float64 `json:"atr_10m"`
	SpreadPct       float64 `json:"spread_pct"`
	BookImbalance10 float64 `json:"book_imbalance_10"`
	Delta1m         float64 `json:"delta_1m"`
	CumulativeDelta float64 `json:"cumulative_delta"`
	AbsorbLong      float64 `json:"absorb_long"`
	AbsorbShort     float64 `json:"absorb_short"`
	TrendBias       float64 `json:"trend_bias"`
	CrossingRate    float64 `json:"crossing_rate"`
	Price           float64 `json:"price"`
	MarkPrice       float64 `json:"mark_price"`
	SessionAnchorAt int64   `json:"session_anchor_at"`
	ShockAnchorAt   int64   `json:"shock_anchor_at"`
	WarmupRemaining int     `json:"warmup_remaining"`
}

type BotSignal struct {
	Symbol       string       `json:"symbol"`
	MarketID     int          `json:"market_id"`
	Direction    BotDirection `json:"direction"`
	Regime       BotRegime    `json:"regime"`
	Score        int          `json:"score"`
	Grade        string       `json:"grade"`
	EntryPrice   float64      `json:"entry_price"`
	StopPrice    float64      `json:"stop_price"`
	TakeProfit1  float64      `json:"take_profit_1"`
	TakeProfit2  float64      `json:"take_profit_2"`
	Reasons      []string     `json:"reasons"`
	Features     BotFeatures  `json:"features"`
	GeneratedAt  time.Time    `json:"generated_at"`
	ExecutionTag string       `json:"execution_tag"`
}

type PaperPosition struct {
	ID            string       `json:"id"`
	Symbol        string       `json:"symbol"`
	MarketID      int          `json:"market_id"`
	Direction     BotDirection `json:"direction"`
	Status        string       `json:"status"`
	EntryPrice    float64      `json:"entry_price"`
	StopPrice     float64      `json:"stop_price"`
	TakeProfit1   float64      `json:"take_profit_1"`
	TakeProfit2   float64      `json:"take_profit_2"`
	ExitPrice     float64      `json:"exit_price"`
	SizeUSD       float64      `json:"size_usd"`
	SizeBase      float64      `json:"size_base"`
	RemainingSize float64      `json:"remaining_size"`
	Leverage      float64      `json:"leverage"`
	OpenedAt      time.Time    `json:"opened_at"`
	ClosedAt      time.Time    `json:"closed_at"`
	ExitReason    string       `json:"exit_reason"`
	RealizedPnL   float64      `json:"realized_pnl"`
	SignalScore   int          `json:"signal_score"`
	SignalGrade   string       `json:"signal_grade"`
	TP1Hit        bool         `json:"tp1_hit"`
	TP2Hit        bool         `json:"tp2_hit"`
}

type ExecutionIntent struct {
	Symbol      string
	MarketID    int
	Direction   BotDirection
	EntryPrice  float64
	StopPrice   float64
	TakeProfit1 float64
	TakeProfit2 float64
	SizeUSD     float64
	Leverage    float64
	Signal      BotSignal
}

type ExecutionResult struct {
	Position PaperPosition
	Message  string
}

type ExecutionAdapter interface {
	Name() string
	Enter(intent ExecutionIntent, now time.Time) (ExecutionResult, error)
}

type PaperExecutor struct{}

func (p *PaperExecutor) Name() string {
	return "paper"
}

func (p *PaperExecutor) Enter(intent ExecutionIntent, now time.Time) (ExecutionResult, error) {
	sizeBase := 0.0
	if intent.EntryPrice > 0 {
		sizeBase = intent.SizeUSD / intent.EntryPrice
	}

	position := PaperPosition{
		ID:            now.Format("20060102150405.000000000"),
		Symbol:        intent.Symbol,
		MarketID:      intent.MarketID,
		Direction:     intent.Direction,
		Status:        "open",
		EntryPrice:    intent.EntryPrice,
		StopPrice:     intent.StopPrice,
		TakeProfit1:   intent.TakeProfit1,
		TakeProfit2:   intent.TakeProfit2,
		SizeUSD:       intent.SizeUSD,
		SizeBase:      sizeBase,
		RemainingSize: sizeBase,
		Leverage:      intent.Leverage,
		OpenedAt:      now,
		SignalScore:   intent.Signal.Score,
		SignalGrade:   intent.Signal.Grade,
	}

	return ExecutionResult{
		Position: position,
		Message:  "paper position opened",
	}, nil
}
