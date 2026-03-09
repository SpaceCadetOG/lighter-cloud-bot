package internal

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
)

type MarketScannerInput struct {
	Symbol          string
	MarketID        int
	Status          string
	IndexPrice      float64
	MarkPrice       float64
	Change24hPct    float64
	OpenInterestUsd float64
	Volume24hUsd    float64
	FundingRate8h   float64
}

type MarketScannerRow struct {
	Symbol          string  `json:"symbol"`
	MarketID        int     `json:"market_id"`
	Status          string  `json:"status"`
	IndexPrice      float64 `json:"index_price"`
	MarkPrice       float64 `json:"mark_price"`
	LastPrice       float64 `json:"last_price"`
	Open24hPrice    float64 `json:"open_24h_price"`
	Change24hPct    float64 `json:"change_24h_pct"`
	OpenInterestUsd float64 `json:"open_interest_usd"`
	Volume24hUsd    float64 `json:"volume_24h_usd"`
	FundingRate8h   float64 `json:"funding_rate_8h"`
	BasisPct        float64 `json:"basis_pct"`
	InPlayScore     int     `json:"in_play_score"`
	LongScore       int     `json:"long_score"`
	ShortScore      int     `json:"short_score"`
	Score           float64 `json:"score"`
	NormalizedScore float64 `json:"normalized_score"`
	Grade           string  `json:"grade"`
	Confidence      float64 `json:"confidence"`
	Completeness    float64 `json:"completeness"`
	Regime          string  `json:"regime"`
	Qualified       bool    `json:"qualified"`
	Bias            string  `json:"bias"`
	Reason          string  `json:"reason"`
	DataFlags       []string `json:"data_flags,omitempty"`

	LongGrade    string  `json:"long_grade,omitempty"`
	ShortGrade   string  `json:"short_grade,omitempty"`
	LongState    string  `json:"long_state,omitempty"`
	ShortState   string  `json:"short_state,omitempty"`
	LongSlope    float64 `json:"long_slope,omitempty"`
	ShortSlope   float64 `json:"short_slope,omitempty"`
	LongRank     float64 `json:"long_rank,omitempty"`
	ShortRank    float64 `json:"short_rank,omitempty"`
	LongMomentum bool    `json:"long_momentum,omitempty"`
	ShortMomentum bool   `json:"short_momentum,omitempty"`
}

type MarketScannerResponse struct {
	GeneratedAt int64              `json:"generated_at"`
	Markets     []MarketScannerRow `json:"markets"`
	Qualified   []MarketScannerRow `json:"qualified"`
	InPlay      []MarketScannerRow `json:"in_play"`
	Longs       []MarketScannerRow `json:"longs"`
	Shorts      []MarketScannerRow `json:"shorts"`
}

func BuildMarketScanner(inputs []MarketScannerInput, now time.Time) MarketScannerResponse {
	rows := make([]MarketScannerRow, 0, len(inputs))
	if len(inputs) == 0 {
		return MarketScannerResponse{
			GeneratedAt: now.Unix(),
			Markets:     rows,
			Qualified:   rows,
			InPlay:      rows,
			Longs:       rows,
			Shorts:      rows,
		}
	}

	absChangeVals := make([]scoredValue, 0, len(inputs))
	posChangeVals := make([]scoredValue, 0, len(inputs))
	negChangeVals := make([]scoredValue, 0, len(inputs))
	volumeVals := make([]scoredValue, 0, len(inputs))
	openInterestVals := make([]scoredValue, 0, len(inputs))
	posBasisVals := make([]scoredValue, 0, len(inputs))
	negBasisVals := make([]scoredValue, 0, len(inputs))
	fundingAbsVals := make([]scoredValue, 0, len(inputs))

	for _, input := range inputs {
		key := scannerKey(input.Symbol, input.MarketID)
		basisPct := basisPercent(input.MarkPrice, input.IndexPrice)
		absChangeVals = append(absChangeVals, scoredValue{Key: key, Value: math.Abs(input.Change24hPct)})
		posChangeVals = append(posChangeVals, scoredValue{Key: key, Value: math.Max(input.Change24hPct, 0)})
		negChangeVals = append(negChangeVals, scoredValue{Key: key, Value: math.Max(-input.Change24hPct, 0)})
		volumeVals = append(volumeVals, scoredValue{Key: key, Value: math.Max(input.Volume24hUsd, 0)})
		openInterestVals = append(openInterestVals, scoredValue{Key: key, Value: math.Max(input.OpenInterestUsd, 0)})
		posBasisVals = append(posBasisVals, scoredValue{Key: key, Value: math.Max(basisPct, 0)})
		negBasisVals = append(negBasisVals, scoredValue{Key: key, Value: math.Max(-basisPct, 0)})
		fundingAbsVals = append(fundingAbsVals, scoredValue{Key: key, Value: math.Abs(input.FundingRate8h)})
	}

	absChangeRank := rankValues(absChangeVals)
	posChangeRank := rankValues(posChangeVals)
	negChangeRank := rankValues(negChangeVals)
	volumeRank := rankValues(volumeVals)
	openInterestRank := rankValues(openInterestVals)
	posBasisRank := rankValues(posBasisVals)
	negBasisRank := rankValues(negBasisVals)
	fundingAbsRank := rankValues(fundingAbsVals)

	for _, input := range inputs {
		key := scannerKey(input.Symbol, input.MarketID)
		basisPct := basisPercent(input.MarkPrice, input.IndexPrice)
		active := strings.EqualFold(input.Status, "active") && input.MarkPrice > 0

		activityScore := weightedScore(
			scoredComponent{Value: volumeRank[key], Weight: 0.45},
			scoredComponent{Value: openInterestRank[key], Weight: 0.35},
			scoredComponent{Value: absChangeRank[key], Weight: 0.20},
		)
		calmFunding := clamp(100-(fundingAbsRank[key]*0.65), 20, 100)
		fundingHeat := clamp(100-fundingAbsRank[key], 20, 100)
		longScore := weightedScore(
			scoredComponent{Value: posChangeRank[key], Weight: 0.40},
			scoredComponent{Value: posBasisRank[key], Weight: 0.20},
			scoredComponent{Value: float64(activityScore), Weight: 0.30},
			scoredComponent{Value: calmFunding, Weight: 0.10},
		)
		shortScore := weightedScore(
			scoredComponent{Value: negChangeRank[key], Weight: 0.40},
			scoredComponent{Value: negBasisRank[key], Weight: 0.20},
			scoredComponent{Value: float64(activityScore), Weight: 0.30},
			scoredComponent{Value: calmFunding, Weight: 0.10},
		)

		if input.Change24hPct <= 0 {
			longScore = int(math.Round(float64(longScore) * 0.72))
		}
		if input.Change24hPct >= 0 {
			shortScore = int(math.Round(float64(shortScore) * 0.72))
		}
		if !active {
			longScore = 0
			shortScore = 0
			activityScore = 0
		}

		inPlayScore := weightedScore(
			scoredComponent{Value: float64(activityScore), Weight: 0.55},
			scoredComponent{Value: float64(maxInt(longScore, shortScore)), Weight: 0.30},
			scoredComponent{Value: fundingHeat, Weight: 0.15},
		)
		if !active {
			inPlayScore = 0
		}

		row := MarketScannerRow{
			Symbol:          input.Symbol,
			MarketID:        input.MarketID,
			Status:          input.Status,
			IndexPrice:      input.IndexPrice,
			MarkPrice:       input.MarkPrice,
			Change24hPct:    input.Change24hPct,
			OpenInterestUsd: input.OpenInterestUsd,
			Volume24hUsd:    input.Volume24hUsd,
			FundingRate8h:   input.FundingRate8h,
			BasisPct:        basisPct,
			InPlayScore:     inPlayScore,
			LongScore:       longScore,
			ShortScore:      shortScore,
		}
		row.Qualified = scannerQualified(row)
		row.Bias, row.Reason = scannerNarrative(row, float64(activityScore), fundingAbsRank[key])
		rows = append(rows, row)
	}

	inPlay := copyScannerRows(rows)
	sort.Slice(inPlay, func(i, j int) bool {
		if inPlay[i].InPlayScore == inPlay[j].InPlayScore {
			return inPlay[i].Volume24hUsd > inPlay[j].Volume24hUsd
		}
		return inPlay[i].InPlayScore > inPlay[j].InPlayScore
	})

	longs := copyScannerRows(rows)
	sort.Slice(longs, func(i, j int) bool {
		if longs[i].LongScore == longs[j].LongScore {
			return longs[i].InPlayScore > longs[j].InPlayScore
		}
		return longs[i].LongScore > longs[j].LongScore
	})

	shorts := copyScannerRows(rows)
	sort.Slice(shorts, func(i, j int) bool {
		if shorts[i].ShortScore == shorts[j].ShortScore {
			return shorts[i].InPlayScore > shorts[j].InPlayScore
		}
		return shorts[i].ShortScore > shorts[j].ShortScore
	})

	qualified := make([]MarketScannerRow, 0, len(rows))
	for _, row := range inPlay {
		if row.Qualified {
			qualified = append(qualified, row)
		}
	}

	return MarketScannerResponse{
		GeneratedAt: now.Unix(),
		Markets:     inPlay,
		Qualified:   qualified,
		InPlay:      topActiveRows(qualified, 6, func(row MarketScannerRow) bool { return row.InPlayScore > 0 }),
		Longs:       topActiveRows(longs, 6, func(row MarketScannerRow) bool { return row.Qualified && row.LongScore > 0 }),
		Shorts:      topActiveRows(shorts, 6, func(row MarketScannerRow) bool { return row.Qualified && row.ShortScore > 0 }),
	}
}

type scoredValue struct {
	Key   string
	Value float64
}

type scoredComponent struct {
	Value  float64
	Weight float64
}

func rankValues(values []scoredValue) map[string]float64 {
	out := make(map[string]float64, len(values))
	cp := make([]scoredValue, len(values))
	copy(cp, values)
	sort.Slice(cp, func(i, j int) bool { return cp[i].Value < cp[j].Value })
	if len(cp) == 1 {
		out[cp[0].Key] = 100
		return out
	}
	for idx, value := range cp {
		out[value.Key] = (float64(idx) / float64(len(cp)-1)) * 100
	}
	return out
}

func weightedScore(components ...scoredComponent) int {
	var totalWeight float64
	var score float64
	for _, component := range components {
		totalWeight += component.Weight
		score += component.Value * component.Weight
	}
	if totalWeight == 0 {
		return 0
	}
	return int(math.Round(score / totalWeight))
}

func basisPercent(mark, index float64) float64 {
	if mark <= 0 || index <= 0 {
		return 0
	}
	return ((mark - index) / index) * 100
}

func scannerKey(symbol string, marketID int) string {
	return fmt.Sprintf("%s:%d", strings.ToUpper(symbol), marketID)
}

func clamp(value, low, high float64) float64 {
	if value < low {
		return low
	}
	if value > high {
		return high
	}
	return value
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func copyScannerRows(rows []MarketScannerRow) []MarketScannerRow {
	out := make([]MarketScannerRow, len(rows))
	copy(out, rows)
	return out
}

func topActiveRows(rows []MarketScannerRow, limit int, keep func(MarketScannerRow) bool) []MarketScannerRow {
	out := make([]MarketScannerRow, 0, limit)
	for _, row := range rows {
		if !strings.EqualFold(row.Status, "active") || !keep(row) {
			continue
		}
		out = append(out, row)
		if len(out) == limit {
			break
		}
	}
	return out
}

func scannerQualified(row MarketScannerRow) bool {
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

func scannerNarrative(row MarketScannerRow, activity float64, fundingAbsRank float64) (string, string) {
	bias := "neutral"
	if row.LongScore-row.ShortScore >= 8 && row.LongScore >= 60 {
		bias = "long"
	} else if row.ShortScore-row.LongScore >= 8 && row.ShortScore >= 60 {
		bias = "short"
	}

	reasons := make([]string, 0, 4)
	if activity >= 70 {
		reasons = append(reasons, "high activity")
	} else if activity >= 45 {
		reasons = append(reasons, "steady flow")
	}
	if row.Change24hPct >= 1 {
		reasons = append(reasons, "trend up")
	} else if row.Change24hPct <= -1 {
		reasons = append(reasons, "trend down")
	}
	if row.BasisPct >= 0.02 {
		reasons = append(reasons, "mark above index")
	} else if row.BasisPct <= -0.02 {
		reasons = append(reasons, "mark below index")
	}
	if fundingAbsRank >= 80 {
		reasons = append(reasons, "crowded funding")
	} else {
		reasons = append(reasons, "funding calm")
	}
	if len(reasons) == 0 {
		reasons = append(reasons, "waiting for expansion")
	}
	return bias, strings.Join(reasons, ", ")
}
