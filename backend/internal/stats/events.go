package stats

import (
	"bufio"
	"encoding/json"
	"os"
	"strings"
	"time"
)

type Event struct {
	Timestamp     time.Time `json:"timestamp"`
	Type          string    `json:"type"`
	Simulated     bool      `json:"simulated,omitempty"`
	Symbol        string    `json:"symbol,omitempty"`
	Side          string    `json:"side,omitempty"`
	TF            string    `json:"tf,omitempty"`
	Strategy      string    `json:"strategy,omitempty"`
	Score         float64   `json:"score,omitempty"`
	Slope         float64   `json:"slope,omitempty"`
	VolumeRatio   float64   `json:"volume_ratio,omitempty"`
	EntryPx       float64   `json:"entry_px,omitempty"`
	ExitPx        float64   `json:"exit_px,omitempty"`
	SpreadBps     float64   `json:"spread_bps,omitempty"`
	BookImbalance float64   `json:"book_imbalance,omitempty"`
	TopBidDepth   float64   `json:"top_bid_depth,omitempty"`
	TopAskDepth   float64   `json:"top_ask_depth,omitempty"`
	RiskR         float64   `json:"risk_r,omitempty"`
	PnLUSD        float64   `json:"pnl_usd,omitempty"`
	PnLPct        float64   `json:"pnl_pct,omitempty"`
	Fees          float64   `json:"fees,omitempty"`
	Slippage      float64   `json:"slippage,omitempty"`
	Reason        string    `json:"reason,omitempty"`
	GateAllow     *bool     `json:"gate_allow,omitempty"`
	GateReasons   []string  `json:"gate_reasons,omitempty"`
}

func LoadEvents(path string, from, to *time.Time) ([]Event, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	out := make([]Event, 0, 1024)
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var event Event
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			continue
		}
		if from != nil && event.Timestamp.Before(*from) {
			continue
		}
		if to != nil && event.Timestamp.After(*to) {
			continue
		}
		out = append(out, event)
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return out, nil
}
