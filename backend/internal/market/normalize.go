package market

func normalizeRawScore(raw, minRaw, maxRaw float64) float64 {
	if maxRaw <= minRaw {
		maxRaw = minRaw + 1
	}
	return clamp(((raw-minRaw)/(maxRaw-minRaw))*100, 0, 100)
}

func clamp01(v float64) float64 {
	return clamp(v, 0, 1)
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

func max(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}
