package market

import (
	"math"
	"sort"
	"strings"
	"time"
)

type scoredValue struct {
	Key   string
	Value float64
}

func ScoreAndFilter(markets []Market) []Scored {
	out := make([]Scored, 0, len(markets))
	if len(markets) == 0 {
		return out
	}

	cfg := CurrentRankConfig()
	medianVolume := medianMetric(markets, func(m Market) float64 { return math.Max(m.VolumeUSD, 0) })
	if medianVolume <= 0 {
		medianVolume = 1
	}

	absChangeRank := rankBy(markets, func(m Market) float64 { return math.Abs(m.Change24h) })
	posChangeRank := rankBy(markets, func(m Market) float64 { return math.Max(m.Change24h, 0) })
	negChangeRank := rankBy(markets, func(m Market) float64 { return math.Max(-m.Change24h, 0) })
	volumeRank := rankBy(markets, func(m Market) float64 { return math.Max(m.VolumeUSD, 0) })
	oiRank := rankBy(markets, func(m Market) float64 { return math.Max(m.OIUSD, 0) })
	posBasisRank := rankBy(markets, func(m Market) float64 { return math.Max(m.BasisPct, 0) })
	negBasisRank := rankBy(markets, func(m Market) float64 { return math.Max(-m.BasisPct, 0) })
	fundingAbsRank := rankBy(markets, func(m Market) float64 { return math.Abs(m.FundingRate) })

	now := time.Now().UTC()
	for _, m := range markets {
		key := rankKey(m.Symbol, m.MarketID)
		activity := weightedScore(
			component{Value: volumeRank[key], Weight: 0.45},
			component{Value: oiRank[key], Weight: 0.35},
			component{Value: absChangeRank[key], Weight: 0.20},
		)
		calmFunding := clamp(100-(fundingAbsRank[key]*0.65), 20, 100)
		fundingHeat := clamp(100-fundingAbsRank[key], 20, 100)

		baseLong := weightedScore(
			component{Value: posChangeRank[key], Weight: 0.40},
			component{Value: posBasisRank[key], Weight: 0.20},
			component{Value: activity, Weight: 0.30},
			component{Value: calmFunding, Weight: 0.10},
		)
		baseShort := weightedScore(
			component{Value: negChangeRank[key], Weight: 0.40},
			component{Value: negBasisRank[key], Weight: 0.20},
			component{Value: activity, Weight: 0.30},
			component{Value: calmFunding, Weight: 0.10},
		)

		if m.Change24h <= 0 {
			baseLong *= 0.72
		}
		if m.Change24h >= 0 {
			baseShort *= 0.72
		}

		longMom := evalMomentum(m, "long", cfg)
		shortMom := evalMomentum(m, "short", cfg)
		longRev := evalReversalSignal(longMom, "long")
		shortRev := evalReversalSignal(shortMom, "short")
		integ := evalIntegrity(m, cfg, now)
		exec := evalExecution(m, cfg)

		longRaw := round2(baseLong + longMom.Score - integ.IntegrityPenalty - exec.Penalty)
		shortRaw := round2(baseShort + shortMom.Score - integ.IntegrityPenalty - exec.Penalty)
		longNorm := normalizeRawScore(longRaw, cfg.NormMinRaw, cfg.NormMaxRaw)
		shortNorm := normalizeRawScore(shortRaw, cfg.NormMinRaw, cfg.NormMaxRaw)
		execFrac := 0.0
		if cfg.ExecMaxPenalty > 0 {
			execFrac = exec.Penalty / cfg.ExecMaxPenalty
		}
		longConf := confidenceFromParts(cfg, integ.Completeness, longMom.Agreement, execFrac)
		shortConf := confidenceFromParts(cfg, integ.Completeness, shortMom.Agreement, execFrac)

		longScoreOut := longRaw
		shortScoreOut := shortRaw
		if cfg.EnableNormalizedScore && cfg.UseNormalizedInScore {
			longScoreOut = longNorm
			shortScoreOut = shortNorm
		}

		dominantSide := "long"
		rawScore := longRaw
		normalized := longNorm
		scoreOut := longScoreOut
		confidence := longConf
		uncertainty := 1 - longConf
		regime := longMom.Regime
		reversal := longRev
		agreement := longMom.Agreement
		mom5, mom30, mom4h, mom24h := longMom.M5m, longMom.M30m, longMom.M4h, longMom.M24h
		if shortScoreOut > longScoreOut {
			dominantSide = "short"
			rawScore = shortRaw
			normalized = shortNorm
			scoreOut = shortScoreOut
			confidence = shortConf
			uncertainty = 1 - shortConf
			regime = shortMom.Regime
			reversal = shortRev
			agreement = shortMom.Agreement
			mom5, mom30, mom4h, mom24h = shortMom.M5m, shortMom.M30m, shortMom.M4h, shortMom.M24h
		}

		flags := append([]string{}, integ.Flags...)
		flags = append(flags, exec.Flags...)
		eligible, reason := Eligible(m)
		if eligible && cfg.EnableDataIntegrity && integ.Completeness < cfg.MinCompleteness {
			eligible = false
			reason = "low_completeness"
		}
		if eligible && cfg.EnableConfidence && confidence < cfg.MinConfidence {
			eligible = false
			reason = "low_confidence"
		}

		inPlayScore := weightedScore(
			component{Value: activity, Weight: 0.40},
			component{Value: math.Max(longScoreOut, shortScoreOut), Weight: 0.30},
			component{Value: clamp(confidence*100, 0, 100), Weight: 0.15},
			component{Value: clamp(integ.Completeness*100, 0, 100), Weight: 0.10},
			component{Value: fundingHeat, Weight: 0.05},
		)

		out = append(out, Scored{
			Market:            m,
			Eligible:          eligible,
			Reason:            reason,
			Score:             round2(scoreOut),
			LongScore:         round2(longScoreOut),
			ShortScore:        round2(shortScoreOut),
			InPlayScore:       round2(inPlayScore),
			VolumeRank:        round2(volumeRank[key]),
			OIRank:            round2(oiRank[key]),
			VolumeRatio:       round2(m.VolumeUSD / medianVolume),
			GradeLong:         gradeFromNormalized(longNorm),
			GradeShort:        gradeFromNormalized(shortNorm),
			DominantSide:      dominantSide,
			RawScore:          round2(rawScore),
			NormalizedScore:   round2(normalized),
			Grade:             gradeFromNormalized(normalized),
			Completeness:      round2(integ.Completeness),
			IntegrityPenalty:  round2(integ.IntegrityPenalty),
			ExecutionPenalty:  round2(exec.Penalty),
			SpreadBpsVal:      round2(exec.SpreadBps),
			EstSlippageBpsVal: round2(exec.EstSlippageBps),
			TopBookUSDVal:     round2(exec.TopBookUSD),
			Momentum5m:        round2(mom5 * 100),
			Momentum30m:       round2(mom30 * 100),
			Momentum4h:        round2(mom4h * 100),
			Momentum24h:       round2(mom24h * 100),
			MomentumAgreement: round2(agreement),
			Regime:            regime,
			Confidence:        round2(confidence),
			Uncertainty:       round2(uncertainty),
			DataFlags:         flags,
			ReversalSignal:    reversal,
		})
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].InPlayScore == out[j].InPlayScore {
			return out[i].VolumeUSD > out[j].VolumeUSD
		}
		return out[i].InPlayScore > out[j].InPlayScore
	})
	return out
}

func TopDirectional(rows []Scored, side string, n int) []Scored {
	filtered := make([]Scored, 0, len(rows))
	for _, row := range rows {
		if !row.Eligible {
			continue
		}
		filtered = append(filtered, row)
	}
	sort.Slice(filtered, func(i, j int) bool {
		left := SideScore(filtered[i], side)
		right := SideScore(filtered[j], side)
		if left == right {
			return filtered[i].InPlayScore > filtered[j].InPlayScore
		}
		return left > right
	})
	if n > 0 && len(filtered) > n {
		return filtered[:n]
	}
	return filtered
}

type component struct {
	Value  float64
	Weight float64
}

func weightedScore(parts ...component) float64 {
	var score float64
	var total float64
	for _, part := range parts {
		score += part.Value * part.Weight
		total += part.Weight
	}
	if total == 0 {
		return 0
	}
	return score / total
}

func rankBy(markets []Market, fn func(Market) float64) map[string]float64 {
	values := make([]scoredValue, 0, len(markets))
	for _, market := range markets {
		values = append(values, scoredValue{Key: rankKey(market.Symbol, market.MarketID), Value: fn(market)})
	}
	return rankValues(values)
}

func rankValues(values []scoredValue) map[string]float64 {
	out := make(map[string]float64, len(values))
	if len(values) == 0 {
		return out
	}
	cp := append([]scoredValue(nil), values...)
	sort.Slice(cp, func(i, j int) bool { return cp[i].Value < cp[j].Value })
	if len(cp) == 1 {
		out[cp[0].Key] = 100
		return out
	}
	for idx, item := range cp {
		out[item.Key] = (float64(idx) / float64(len(cp)-1)) * 100
	}
	return out
}

func Eligible(m Market) (bool, string) {
	if !strings.EqualFold(strings.TrimSpace(m.Status), "active") {
		return false, "inactive"
	}
	if m.MarkPrice <= 0 && m.LastPrice <= 0 && m.IndexPrice <= 0 {
		return false, "missing price"
	}
	if m.VolumeUSD < 100_000 {
		return false, "low volume"
	}
	if m.OIUSD <= 0 {
		return false, "missing open interest"
	}
	return true, ""
}

func FallbackGradeDirectional(score, delta24h float64, side string) string {
	side = normalizeSide(side)
	if score < 0 {
		score = 0
	}
	if score > 150 {
		score = 150
	}
	mover := delta24h
	if side == "short" {
		mover = -delta24h
	}
	bonus := clamp(mover*0.25, -15, 15)
	return gradeFromNormalized(score + bonus)
}

func GradeValue(grade string) int {
	switch strings.ToUpper(strings.TrimSpace(grade)) {
	case "A+":
		return 6
	case "A":
		return 5
	case "B":
		return 4
	case "C":
		return 3
	case "D":
		return 2
	default:
		return 0
	}
}

func gradeFromNormalized(score float64) string {
	switch {
	case score >= 92:
		return "A+"
	case score >= 85:
		return "A"
	case score >= 75:
		return "B"
	case score >= 62:
		return "C"
	case score >= 50:
		return "D"
	default:
		return "N/A"
	}
}

func confidenceFromParts(cfg RankConfig, completeness, agreement, execPenaltyFrac float64) float64 {
	c := 0.45 + 0.35*clamp01(completeness) + 0.20*clamp01(agreement) - 0.15*clamp01(execPenaltyFrac)
	return clamp(c, 0.05, 1.0)
}

func round2(value float64) float64 {
	return math.Round(value*100) / 100
}

func medianMetric(markets []Market, fn func(Market) float64) float64 {
	values := make([]float64, 0, len(markets))
	for _, market := range markets {
		values = append(values, fn(market))
	}
	if len(values) == 0 {
		return 0
	}
	sort.Float64s(values)
	n := len(values)
	if n%2 == 1 {
		return values[n/2]
	}
	return (values[n/2-1] + values[n/2]) / 2
}

func rankKey(symbol string, marketID int) string {
	return strings.ToUpper(symbol) + "|" + strconvItoa(marketID)
}

func strconvItoa(v int) string {
	if v == 0 {
		return "0"
	}
	sign := ""
	if v < 0 {
		sign = "-"
		v = -v
	}
	buf := [20]byte{}
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	return sign + string(buf[i:])
}
