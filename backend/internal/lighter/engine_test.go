package internal

import (
	"testing"
	"time"
)

func TestUpdatePositionLockedScalesOutAtTP1AndClosesAtTP2(t *testing.T) {
	engine := &BotEngine{
		cfg: BotConfig{
			TP1SizePct: 0.5,
		},
		equityUSD:     100,
		openPositions: map[string]PaperPosition{},
	}

	engine.openPositions["ETH"] = PaperPosition{
		ID:            "1",
		Symbol:        "ETH",
		Direction:     DirectionLong,
		Status:        "open",
		EntryPrice:    100,
		StopPrice:     95,
		TakeProfit1:   105,
		TakeProfit2:   110,
		SizeBase:      2,
		RemainingSize: 2,
	}

	engine.updatePositionLocked("ETH", 105, RegimeTrend, time.Now().UTC())

	pos, ok := engine.openPositions["ETH"]
	if !ok {
		t.Fatalf("expected position to remain open after TP1")
	}
	if !pos.TP1Hit {
		t.Fatalf("expected TP1 to be marked as hit")
	}
	if pos.RemainingSize != 1 {
		t.Fatalf("expected remaining size 1 after TP1, got %.4f", pos.RemainingSize)
	}
	if pos.StopPrice != pos.EntryPrice {
		t.Fatalf("expected stop to move to breakeven, got %.4f", pos.StopPrice)
	}
	if pos.RealizedPnL != 5 {
		t.Fatalf("expected realized pnl 5 after TP1, got %.4f", pos.RealizedPnL)
	}
	if engine.equityUSD != 105 {
		t.Fatalf("expected equity 105 after TP1, got %.4f", engine.equityUSD)
	}

	engine.updatePositionLocked("ETH", 110, RegimeTrend, time.Now().UTC())

	if _, ok := engine.openPositions["ETH"]; ok {
		t.Fatalf("expected position to be closed after TP2")
	}
	if len(engine.closedPositions) != 1 {
		t.Fatalf("expected one closed position, got %d", len(engine.closedPositions))
	}
	if engine.closedPositions[0].RealizedPnL != 15 {
		t.Fatalf("expected total realized pnl 15 after TP2, got %.4f", engine.closedPositions[0].RealizedPnL)
	}
	if engine.equityUSD != 115 {
		t.Fatalf("expected equity 115 after TP2, got %.4f", engine.equityUSD)
	}
}
