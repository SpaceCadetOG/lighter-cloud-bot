package market

type Market struct {
	Symbol      string
	MarketID    int
	Status      string
	LastPrice   float64
	MarkPrice   float64
	IndexPrice  float64
	Change24h   float64
	Change4h    *float64
	Change30m   *float64
	Change5m    *float64
	VolumeUSD   float64
	OIUSD       float64
	FundingRate float64
	BasisPct    float64

	SpreadBps      *float64
	TopBookUSD     *float64
	EstSlippageBps *float64
	LastTickerTs   *int64
	LastBookTs     *int64
	LastOITs       *int64
	LastFundingTs  *int64
}

type Scored struct {
	Market
	Eligible     bool
	Reason       string
	Score        float64
	LongScore    float64
	ShortScore   float64
	InPlayScore  float64
	VolumeRank   float64
	OIRank       float64
	VolumeRatio  float64
	GradeLong    string
	GradeShort   string
	DominantSide string

	RawScore          float64
	NormalizedScore   float64
	Grade             string
	Completeness      float64
	IntegrityPenalty  float64
	ExecutionPenalty  float64
	SpreadBpsVal      float64
	EstSlippageBpsVal float64
	TopBookUSDVal     float64
	Momentum5m        float64
	Momentum30m       float64
	Momentum4h        float64
	Momentum24h       float64
	MomentumAgreement float64
	Regime            string
	Confidence        float64
	Uncertainty       float64
	StalenessPenalty  float64
	StateBoostRaw     float64
	StateBoostDecayed float64
	ReliabilityAdj    float64
	DataFlags         []string
	ReversalSignal    ReversalSignal
}

type ReversalSignal struct {
	Ready     bool
	Direction string
	Score     float64
	Reasons   []string
}

func SideScore(row Scored, side string) float64 {
	if normalizeSide(side) == "short" {
		return row.ShortScore
	}
	return row.LongScore
}

func GradeForSide(row Scored, side string) string {
	if normalizeSide(side) == "short" {
		return row.GradeShort
	}
	return row.GradeLong
}

func normalizeSide(side string) string {
	switch side {
	case "SELL", "sell", "short", "SHORT":
		return "short"
	default:
		return "long"
	}
}
