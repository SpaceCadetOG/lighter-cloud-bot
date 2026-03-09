package risk

import "math"

type Level struct {
	Price float64
	Size  float64
}

func ComputeSpreadBps(bid, ask float64) float64 {
	if bid <= 0 || ask <= 0 || ask < bid {
		return 0
	}
	mid := (bid + ask) / 2
	if mid <= 0 {
		return 0
	}
	return ((ask - bid) / mid) * 10000
}

func ComputeBookImbalance(bids, asks []Level, depth int) float64 {
	bidDepth, askDepth := SumTopDepth(bids, asks, depth)
	denom := bidDepth + askDepth
	if denom <= 0 {
		return 0
	}
	return bidDepth / denom
}

func SumTopDepth(bids, asks []Level, depth int) (float64, float64) {
	if depth <= 0 {
		depth = 5
	}
	var bidDepth float64
	for i := 0; i < depth && i < len(bids); i++ {
		bidDepth += math.Max(bids[i].Size, 0)
	}
	var askDepth float64
	for i := 0; i < depth && i < len(asks); i++ {
		askDepth += math.Max(asks[i].Size, 0)
	}
	return bidDepth, askDepth
}

func SumTopNotional(levels []Level, depth int) float64 {
	if depth <= 0 {
		depth = 5
	}
	var total float64
	for i := 0; i < depth && i < len(levels); i++ {
		price := math.Max(levels[i].Price, 0)
		size := math.Max(levels[i].Size, 0)
		total += price * size
	}
	return total
}

func EstimateSlippageBps(levels []Level, clipUSD float64) float64 {
	if clipUSD <= 0 || len(levels) == 0 {
		return 0
	}
	best := 0.0
	for _, level := range levels {
		if level.Price > 0 && level.Size > 0 {
			best = level.Price
			break
		}
	}
	if best <= 0 {
		return 0
	}

	remaining := clipUSD
	var filledUSD float64
	var weightedPx float64
	for _, level := range levels {
		price := math.Max(level.Price, 0)
		size := math.Max(level.Size, 0)
		if price <= 0 || size <= 0 {
			continue
		}
		levelUSD := price * size
		takeUSD := math.Min(levelUSD, remaining)
		weightedPx += price * takeUSD
		filledUSD += takeUSD
		remaining -= takeUSD
		if remaining <= 0 {
			break
		}
	}
	if filledUSD <= 0 {
		return 0
	}
	avgPx := weightedPx / filledUSD
	if avgPx <= 0 {
		return 0
	}
	return math.Abs((avgPx-best)/best) * 10000
}
