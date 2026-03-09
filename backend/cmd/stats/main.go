package main

import (
	"encoding/csv"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/SpaceCadetOG/lighter-cloud-bot/backend/internal/stats"
)

func main() {
	logPath := flag.String("log", "logs/live-lite.jsonl", "path to JSONL event log")
	fromRaw := flag.String("from", "", "start date/time (RFC3339 or YYYY-MM-DD)")
	toRaw := flag.String("to", "", "end date/time (RFC3339 or YYYY-MM-DD)")
	csvOut := flag.String("csv", "", "optional csv output path")
	flag.Parse()

	from, err := parseTime(*fromRaw, false)
	if err != nil {
		fmt.Println("invalid -from:", err)
		os.Exit(2)
	}
	to, err := parseTime(*toRaw, true)
	if err != nil {
		fmt.Println("invalid -to:", err)
		os.Exit(2)
	}

	events, err := stats.LoadEvents(*logPath, from, to)
	if err != nil {
		fmt.Println("load events:", err)
		os.Exit(1)
	}

	report := stats.Aggregate(events)
	fmt.Println(stats.FormatReport(report))
	fmt.Println("by strategy:")
	for _, row := range report.ByStrategy {
		fmt.Printf("- %s trades=%d winRate=%.2f%% pnl=%.2f avg=%.2f\n", row.Name, row.Trades, row.WinRate, row.PnL, row.AvgPnL)
	}
	fmt.Println("by symbol:")
	for _, row := range report.BySymbol {
		fmt.Printf("- %s trades=%d winRate=%.2f%% pnl=%.2f avg=%.2f\n", row.Name, row.Trades, row.WinRate, row.PnL, row.AvgPnL)
	}

	if *csvOut != "" {
		if err := writeCSV(*csvOut, report); err != nil {
			fmt.Println("write csv:", err)
			os.Exit(1)
		}
	}
}

func parseTime(raw string, endOfDay bool) (*time.Time, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	if parsed, err := time.Parse(time.RFC3339, raw); err == nil {
		return &parsed, nil
	}
	parsed, err := time.Parse("2006-01-02", raw)
	if err != nil {
		return nil, err
	}
	if endOfDay {
		parsed = parsed.Add(24*time.Hour - time.Nanosecond)
	}
	return &parsed, nil
}

func writeCSV(path string, report stats.Report) error {
	file, err := os.Create(path)
	if err != nil {
		return err
	}
	defer file.Close()

	writer := csv.NewWriter(file)
	defer writer.Flush()

	_ = writer.Write([]string{"scope", "name", "trades", "wins", "losses", "win_rate", "pnl", "avg_pnl"})
	for _, row := range report.ByStrategy {
		_ = writer.Write([]string{"strategy", row.Name, fmt.Sprint(row.Trades), fmt.Sprint(row.Wins), fmt.Sprint(row.Losses), fmt.Sprintf("%.4f", row.WinRate), fmt.Sprintf("%.8f", row.PnL), fmt.Sprintf("%.8f", row.AvgPnL)})
	}
	for _, row := range report.BySymbol {
		_ = writer.Write([]string{"symbol", row.Name, fmt.Sprint(row.Trades), fmt.Sprint(row.Wins), fmt.Sprint(row.Losses), fmt.Sprintf("%.4f", row.WinRate), fmt.Sprintf("%.8f", row.PnL), fmt.Sprintf("%.8f", row.AvgPnL)})
	}
	return writer.Error()
}
