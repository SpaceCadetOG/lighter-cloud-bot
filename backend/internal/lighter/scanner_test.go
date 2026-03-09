package internal

import (
	"testing"
	"time"
)

func TestBuildMarketScannerRewardsCalmFundingInPlay(t *testing.T) {
	now := time.Unix(1_700_000_000, 0).UTC()
	rows := []MarketScannerInput{
		{
			Symbol:          "CALM",
			MarketID:        1,
			Status:          "active",
			IndexPrice:      100,
			MarkPrice:       100.5,
			Change24hPct:    4,
			OpenInterestUsd: 5_100_000,
			Volume24hUsd:    10_100_000,
			FundingRate8h:   0.001,
		},
		{
			Symbol:          "CROWDED",
			MarketID:        2,
			Status:          "active",
			IndexPrice:      100,
			MarkPrice:       100.5,
			Change24hPct:    4,
			OpenInterestUsd: 4_900_000,
			Volume24hUsd:    9_900_000,
			FundingRate8h:   0.05,
		},
	}

	resp := BuildMarketScanner(rows, now)
	if len(resp.Markets) != 2 {
		t.Fatalf("expected 2 markets, got %d", len(resp.Markets))
	}

	var calm, crowded MarketScannerRow
	for _, row := range resp.Markets {
		switch row.Symbol {
		case "CALM":
			calm = row
		case "CROWDED":
			crowded = row
		}
	}

	if calm.InPlayScore <= crowded.InPlayScore {
		t.Fatalf("expected calm funding to improve in-play score: calm=%d crowded=%d", calm.InPlayScore, crowded.InPlayScore)
	}
}
