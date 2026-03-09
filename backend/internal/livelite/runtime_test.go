package livelite

import (
	"math"
	"testing"
	"time"

	adapterlighter "github.com/SpaceCadetOG/lighter-cloud-bot/backend/adapters/lighter"
	"github.com/SpaceCadetOG/lighter-cloud-bot/backend/internal/inplay"
	"github.com/SpaceCadetOG/lighter-cloud-bot/backend/internal/market"
)

func TestPctChangeAtHorizon(t *testing.T) {
	now := time.Date(2026, 3, 8, 12, 0, 0, 0, time.UTC)
	history := []pricePoint{
		{At: now.Add(-40 * time.Minute), Price: 100},
		{At: now.Add(-5 * time.Minute), Price: 104},
		{At: now, Price: 105},
	}

	change5m, ok := pctChangeAtHorizon(history, now, 5*time.Minute)
	if !ok {
		t.Fatalf("expected 5m change to be available")
	}
	if math.Abs(change5m-0.961538) > 0.0001 {
		t.Fatalf("unexpected 5m change %.6f", change5m)
	}

	change30m, ok := pctChangeAtHorizon(history, now, 30*time.Minute)
	if !ok {
		t.Fatalf("expected 30m change to be available")
	}
	if math.Abs(change30m-5) > 0.0001 {
		t.Fatalf("unexpected 30m change %.6f", change30m)
	}
}

func TestPositionNotionalUSDDynamic(t *testing.T) {
	rt := &Runtime{
		cfg: Config{
			OrderSizeUSD: 25,
			Leverage:     5,
			ReserveMode:  "dynamic",
			ReservePct:   0.20,
			ReserveFixed: 25,
			MarginMode:   "dynamic",
			MarginPct:    0.10,
			MarginFixed:  10,
			MarginMin:    5,
			MarginMax:    100,
			Slots:        4,
		},
		account: accountState{
			AccountSnapshot: adapterlighter.AccountSnapshot{
				BalanceUSD:   200,
				EquityUSD:    200,
				AvailableUSD: 160,
			},
		},
	}

	notional := rt.positionNotionalUSD()
	if math.Abs(notional-100) > 0.0001 {
		t.Fatalf("expected dynamic notional 100, got %.4f", notional)
	}
}

func TestFinalSortRankUsesConfidenceCompletenessAndReliability(t *testing.T) {
	rt := &Runtime{
		cfg: Config{
			UseConfidenceSort:   true,
			ConfidenceWeight:    1,
			UseCompletenessSort: true,
			CompletenessWeight:  1,
			UseReliabilitySort:  true,
			ReliabilityWeight:   1,
		},
	}
	entry := inplay.Entry{Rank: 100}
	row := market.Scored{Completeness: 0.90, Confidence: 0.80}
	got := rt.finalSortRank(entry, row, 2)
	if got <= 178 || got >= 179 {
		t.Fatalf("unexpected final priority %.4f", got)
	}
}
