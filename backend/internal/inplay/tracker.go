package inplay

import (
	"math"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/SpaceCadetOG/lighter-cloud-bot/backend/internal/market"
)

type State string

const (
	StateHeating   State = "heating"
	StateInPlay    State = "in-play"
	StateBalanced  State = "balanced"
	StateCooling   State = "cooling"
	StatePumping   State = "pumping"
	StateDumping   State = "dumping"
	StateExhausted State = "exhausted"
)

type Entry struct {
	Symbol            string    `json:"symbol"`
	SideBias          string    `json:"side_bias"`
	CurrentGrade      string    `json:"current_grade"`
	CurrentScore      float64   `json:"current_score"`
	ScoreSlope        float64   `json:"score_slope"`
	FirstSeen         time.Time `json:"first_seen"`
	LastSeen          time.Time `json:"last_seen"`
	StateSince        time.Time `json:"state_since"`
	State             State     `json:"state"`
	Momentum          bool      `json:"momentum"`
	Rank              float64   `json:"rank"`
	MarketConfidence  float64   `json:"market_confidence"`
	Completeness      float64   `json:"completeness"`
	Uncertainty       float64   `json:"uncertainty"`
	TimeInStateMin    float64   `json:"time_in_state_min"`
	StateBoostRaw     float64   `json:"state_boost_raw"`
	StateBoostDecayed float64   `json:"state_boost_decayed"`
	StalenessPenalty  float64   `json:"staleness_penalty"`
}

type Config struct {
	MinGrade               string
	MinVolumeUSD           float64
	HistoryN               int
	RiseN                  int
	DropGradeScans         int
	FallScans              int
	TTL                    time.Duration
	EnableStateDecay       bool
	StateDecayMin          float64
	EnableStalenessPenalty bool
	StaleImpulseMin        float64
}

type scorePoint struct {
	ts           time.Time
	score        float64
	grade        string
	vol          float64
	price        float64
	change       float64
	completeness float64
	confidence   float64
	uncertainty  float64
}

type symbolState struct {
	firstSeen  time.Time
	lastSeen   time.Time
	history    []scorePoint
	dStreak    int
	fallStreak int
	state      State
	stateSince time.Time
}

type Tracker struct {
	mu   sync.RWMutex
	side string
	cfg  Config
	data map[string]*symbolState
}

func NewTracker(side string, cfg Config) *Tracker {
	if cfg.MinGrade == "" {
		cfg.MinGrade = "C"
	}
	if cfg.HistoryN <= 0 {
		cfg.HistoryN = 5
	}
	if cfg.RiseN <= 0 {
		cfg.RiseN = 3
	}
	if cfg.DropGradeScans <= 0 {
		cfg.DropGradeScans = 2
	}
	if cfg.FallScans <= 0 {
		cfg.FallScans = 2
	}
	if cfg.TTL <= 0 {
		cfg.TTL = 30 * time.Minute
	}
	if cfg.StateDecayMin <= 0 {
		cfg.StateDecayMin = 25
	}
	if cfg.StaleImpulseMin <= 0 {
		cfg.StaleImpulseMin = 20
	}
	return &Tracker{
		side: strings.ToLower(strings.TrimSpace(side)),
		cfg:  cfg,
		data: map[string]*symbolState{},
	}
}

func (t *Tracker) Update(now time.Time, rows []market.Scored) {
	t.mu.Lock()
	defer t.mu.Unlock()

	minGradeVal := market.GradeValue(t.cfg.MinGrade)
	for _, row := range rows {
		sym := strings.ToUpper(strings.TrimSpace(row.Symbol))
		if sym == "" {
			continue
		}
		g := market.GradeForSide(row, t.side)
		if g == "" {
			g = market.FallbackGradeDirectional(market.SideScore(row, t.side), row.Change24h, t.side)
		}

		ss := t.data[sym]
		if ss == nil {
			ss = &symbolState{firstSeen: now, state: StateHeating, stateSince: now}
			t.data[sym] = ss
		}
		ss.lastSeen = now
		ss.history = append(ss.history, scorePoint{
			ts:           now,
			score:        market.SideScore(row, t.side),
			grade:        g,
			vol:          row.VolumeUSD,
			price:        row.MarkPrice,
			change:       row.Change24h,
			completeness: row.Completeness,
			confidence:   row.Confidence,
			uncertainty:  row.Uncertainty,
		})
		if len(ss.history) > t.cfg.HistoryN {
			ss.history = append([]scorePoint(nil), ss.history[len(ss.history)-t.cfg.HistoryN:]...)
		}

		if market.GradeValue(g) <= market.GradeValue("D") {
			ss.dStreak++
		} else {
			ss.dStreak = 0
		}

		slope := calcSlope(ss.history)
		if slope < 0 {
			ss.fallStreak++
		} else {
			ss.fallStreak = 0
		}

		rising := isRising(ss.history, t.cfg.RiseN)
		falling := isFalling(ss.history, t.cfg.RiseN)
		gradeOK := market.GradeValue(g) >= minGradeVal
		volOK := row.VolumeUSD >= t.cfg.MinVolumeUSD
		priceFav := favorablePriceMove(t.side, ss.history)
		volRise := volumeRising(ss.history)
		volFall := volumeFalling(ss.history)
		signFlipAgainst := change24hFlipAgainst(t.side, ss.history)
		dropPct := peakDropPct(ss.history)
		aPlusLosing := market.GradeValue(g) >= market.GradeValue("A+") && (dropPct >= 0.08 || slope <= -0.8) && (!priceFav || volFall)
		momentumLoss := (falling && !priceFav && volFall) || signFlipAgainst || aPlusLosing
		exhausted := (ss.state == StatePumping || ss.state == StateInPlay || market.GradeValue(g) >= market.GradeValue("A")) &&
			(dropPct >= 0.06 || (slope < -0.45 && volFall) || signFlipAgainst)

		nextState := ss.state
		switch {
		case gradeOK && volOK && rising && priceFav && volRise:
			nextState = StatePumping
		case gradeOK && volOK && rising:
			nextState = StateInPlay
		case exhausted:
			nextState = StateExhausted
		case momentumLoss:
			nextState = StateDumping
		case rising || (slope > 0 && (priceFav || !volFall)):
			nextState = StateHeating
		case math.Abs(slope) < 0.10 || (!volRise && !volFall):
			nextState = StateBalanced
		case slope <= 0 || volFall || !priceFav:
			nextState = StateCooling
		default:
			nextState = StateBalanced
		}
		if nextState != ss.state {
			ss.state = nextState
			ss.stateSince = now
		}

		if ss.dStreak >= t.cfg.DropGradeScans || ss.fallStreak >= t.cfg.FallScans {
			delete(t.data, sym)
		}
	}

	for sym, ss := range t.data {
		if now.Sub(ss.lastSeen) > t.cfg.TTL {
			delete(t.data, sym)
		}
	}
}

func (t *Tracker) Entries() []Entry {
	t.mu.RLock()
	defer t.mu.RUnlock()

	out := make([]Entry, 0, len(t.data))
	for sym, ss := range t.data {
		if len(ss.history) == 0 {
			continue
		}
		last := ss.history[len(ss.history)-1]
		e := Entry{
			Symbol:           sym,
			SideBias:         t.side,
			CurrentGrade:     last.grade,
			CurrentScore:     last.score,
			ScoreSlope:       calcSlope(ss.history),
			FirstSeen:        ss.firstSeen,
			LastSeen:         ss.lastSeen,
			StateSince:       ss.stateSince,
			State:            ss.state,
			Momentum:         (calcSlope(ss.history) > 0 && isRising(ss.history, t.cfg.RiseN)) || ss.state == StatePumping,
			MarketConfidence: clamp(last.confidence, 0, 1),
			Completeness:     clamp(last.completeness, 0, 1),
			Uncertainty:      clamp(last.uncertainty, 0, 1),
		}
		e.TimeInStateMin = maxF(0, ss.lastSeen.Sub(ss.stateSince).Minutes())
		e.Rank, e.StateBoostRaw, e.StateBoostDecayed, e.StalenessPenalty = rankFor(e, t.cfg)
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Rank > out[j].Rank })
	return out
}

func rankFor(e Entry, cfg Config) (float64, float64, float64, float64) {
	stateBoost := 0.0
	switch e.State {
	case StatePumping:
		stateBoost = 35
	case StateInPlay:
		stateBoost = 25
	case StateHeating:
		stateBoost = 10
	case StateBalanced:
		stateBoost = 2
	case StateCooling:
		stateBoost = -5
	case StateDumping:
		stateBoost = -12
	case StateExhausted:
		stateBoost = -18
	}
	momentum := 0.0
	if e.Momentum {
		momentum = 5
	}
	decayedBoost := stateBoost
	if cfg.EnableStateDecay && cfg.StateDecayMin > 0 {
		decayedBoost = stateBoost * math.Exp(-e.TimeInStateMin/cfg.StateDecayMin)
	}
	stalenessPenalty := 0.0
	if cfg.EnableStalenessPenalty && cfg.StaleImpulseMin > 0 &&
		e.TimeInStateMin >= cfg.StaleImpulseMin && math.Abs(e.ScoreSlope) < 0.08 && !e.Momentum {
		stalenessPenalty = 6 + minF(12, (e.TimeInStateMin-cfg.StaleImpulseMin)*0.12)
	}
	confAdj := 0.0
	if e.MarketConfidence > 0 {
		confAdj = (e.MarketConfidence - 0.5) * 8
	}
	rank := 20*float64(market.GradeValue(e.CurrentGrade)) + 0.4*e.CurrentScore + 8*e.ScoreSlope + decayedBoost + momentum + confAdj - stalenessPenalty
	return rank, stateBoost, decayedBoost, stalenessPenalty
}

func calcSlope(points []scorePoint) float64 {
	n := len(points)
	if n < 2 {
		return 0
	}
	return (points[n-1].score - points[0].score) / math.Max(1, float64(n-1))
}

func isRising(points []scorePoint, riseN int) bool {
	if len(points) < 2 {
		return false
	}
	if riseN <= 1 {
		riseN = 2
	}
	if len(points) < riseN {
		riseN = len(points)
	}
	start := len(points) - riseN
	rises := 0
	for i := start + 1; i < len(points); i++ {
		if points[i].score > points[i-1].score {
			rises++
		}
	}
	return rises >= riseN-1
}

func isFalling(points []scorePoint, n int) bool {
	if len(points) < 2 {
		return false
	}
	if n <= 1 {
		n = 2
	}
	if len(points) < n {
		n = len(points)
	}
	start := len(points) - n
	falls := 0
	for i := start + 1; i < len(points); i++ {
		if points[i].score < points[i-1].score {
			falls++
		}
	}
	return falls >= n-1
}

func favorablePriceMove(side string, points []scorePoint) bool {
	if len(points) < 2 {
		return false
	}
	last := points[len(points)-1]
	prev := points[len(points)-2]
	if side == "short" {
		return last.price < prev.price
	}
	return last.price > prev.price
}

func volumeRising(points []scorePoint) bool {
	if len(points) < 2 {
		return false
	}
	return points[len(points)-1].vol >= points[0].vol
}

func volumeFalling(points []scorePoint) bool {
	if len(points) < 2 {
		return false
	}
	return points[len(points)-1].vol <= points[0].vol
}

func change24hFlipAgainst(side string, points []scorePoint) bool {
	if len(points) == 0 {
		return false
	}
	last := points[len(points)-1].change
	if side == "short" {
		return last > 0
	}
	return last < 0
}

func peakDropPct(points []scorePoint) float64 {
	if len(points) < 2 {
		return 0
	}
	peak := points[0].score
	trough := peak
	for _, point := range points {
		if point.score > peak {
			peak = point.score
		}
		if point.score < trough {
			trough = point.score
		}
	}
	if peak <= 0 {
		return 0
	}
	return (peak - trough) / peak
}

func clamp(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func maxF(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}

func minF(a, b float64) float64 {
	if a < b {
		return a
	}
	return b
}
