package stats

import (
	"fmt"
	"math"
	"sort"
)

type Row struct {
	Name      string
	Trades    int
	Wins      int
	Losses    int
	WinRate   float64
	PnL       float64
	AvgPnL    float64
	ProfitFac float64
}

type Report struct {
	Simulated   bool
	TotalTrades int
	Wins        int
	Losses      int
	WinRate     float64
	AvgWin      float64
	AvgLoss     float64
	Expectancy  float64
	ProfitFac   float64
	MaxDrawdown float64
	AvgR        float64
	MedianR     float64
	ByStrategy  []Row
	BySymbol    []Row
}

func Aggregate(events []Event) Report {
	var report Report
	byStrategy := map[string]*Row{}
	bySymbol := map[string]*Row{}
	pnlSeq := make([]float64, 0, len(events))
	rs := make([]float64, 0, len(events))
	var grossWin float64
	var grossLoss float64
	var winSum float64
	var lossSum float64

	for _, event := range events {
		if event.Simulated {
			report.Simulated = true
		}
		if event.Type != "POSITION_CLOSE" {
			continue
		}
		report.TotalTrades++
		pnl := event.PnLUSD
		pnlSeq = append(pnlSeq, pnl)
		if event.RiskR != 0 {
			rs = append(rs, event.RiskR)
		}
		if pnl > 0 {
			report.Wins++
			grossWin += pnl
			winSum += pnl
		} else if pnl < 0 {
			report.Losses++
			grossLoss += math.Abs(pnl)
			lossSum += pnl
		}

		strategy := event.Strategy
		if strategy == "" {
			strategy = "unknown"
		}
		if _, ok := byStrategy[strategy]; !ok {
			byStrategy[strategy] = &Row{Name: strategy}
		}
		accumulateRow(byStrategy[strategy], pnl)

		symbol := event.Symbol
		if symbol == "" {
			symbol = "unknown"
		}
		if _, ok := bySymbol[symbol]; !ok {
			bySymbol[symbol] = &Row{Name: symbol}
		}
		accumulateRow(bySymbol[symbol], pnl)
	}

	if report.Wins+report.Losses > 0 {
		report.WinRate = (100 * float64(report.Wins)) / float64(report.Wins+report.Losses)
	}
	if report.Wins > 0 {
		report.AvgWin = winSum / float64(report.Wins)
	}
	if report.Losses > 0 {
		report.AvgLoss = lossSum / float64(report.Losses)
	}
	if report.TotalTrades > 0 {
		report.Expectancy = (winSum + lossSum) / float64(report.TotalTrades)
	}
	if grossLoss > 0 {
		report.ProfitFac = grossWin / grossLoss
	}
	report.MaxDrawdown = maxDrawdown(pnlSeq)
	if len(rs) > 0 {
		var total float64
		for _, value := range rs {
			total += value
		}
		report.AvgR = total / float64(len(rs))
		report.MedianR = median(rs)
	}

	report.ByStrategy = mapRows(byStrategy)
	report.BySymbol = mapRows(bySymbol)
	return report
}

func FormatReport(report Report) string {
	mode := "live"
	if report.Simulated {
		mode = "simulated"
	}
	return fmt.Sprintf(
		"stats mode=%s trades=%d wins=%d losses=%d winRate=%.2f%% PF=%.2f expectancy=%.2f maxDD=%.2f avgR=%.2f medianR=%.2f",
		mode,
		report.TotalTrades,
		report.Wins,
		report.Losses,
		report.WinRate,
		report.ProfitFac,
		report.Expectancy,
		report.MaxDrawdown,
		report.AvgR,
		report.MedianR,
	)
}

func accumulateRow(row *Row, pnl float64) {
	row.Trades++
	row.PnL += pnl
	if pnl > 0 {
		row.Wins++
	} else if pnl < 0 {
		row.Losses++
	}
	if row.Wins+row.Losses > 0 {
		row.WinRate = (100 * float64(row.Wins)) / float64(row.Wins+row.Losses)
	}
	row.AvgPnL = row.PnL / float64(row.Trades)
	var grossWin float64
	var grossLoss float64
	if row.PnL > 0 {
		grossWin = row.PnL
	} else {
		grossLoss = math.Abs(row.PnL)
	}
	if grossLoss > 0 {
		row.ProfitFac = grossWin / grossLoss
	}
}

func mapRows(rows map[string]*Row) []Row {
	out := make([]Row, 0, len(rows))
	for _, row := range rows {
		out = append(out, *row)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Trades == out[j].Trades {
			return out[i].Name < out[j].Name
		}
		return out[i].Trades > out[j].Trades
	})
	return out
}

func maxDrawdown(pnlSeq []float64) float64 {
	var equity float64
	var peak float64
	var maxDD float64
	for _, pnl := range pnlSeq {
		equity += pnl
		if equity > peak {
			peak = equity
		}
		drawdown := peak - equity
		if drawdown > maxDD {
			maxDD = drawdown
		}
	}
	return maxDD
}

func median(values []float64) float64 {
	if len(values) == 0 {
		return 0
	}
	cp := append([]float64(nil), values...)
	sort.Float64s(cp)
	if len(cp)%2 == 1 {
		return cp[len(cp)/2]
	}
	return (cp[len(cp)/2-1] + cp[len(cp)/2]) / 2
}
