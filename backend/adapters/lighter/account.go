package lighter

import (
	"context"
	"os"
	"strconv"
	"strings"
)

type AccountSnapshot struct {
	Address       string
	BalanceUSD    float64
	EquityUSD     float64
	AvailableUSD  float64
	MarginUsedUSD float64
	Accounts      int
}

func (c *Client) AccountSnapshot(ctx context.Context) (AccountSnapshot, bool, error) {
	if c == nil || c.public == nil {
		return AccountSnapshot{}, false, nil
	}
	addr := strings.TrimSpace(os.Getenv("LIGHTER_L1_ADDRESS"))
	if addr == "" {
		return AccountSnapshot{}, false, nil
	}

	resp, err := c.public.AccountByL1(ctx, addr)
	if err != nil {
		return AccountSnapshot{}, true, err
	}

	snap := AccountSnapshot{Address: addr, Accounts: len(resp.Accounts)}
	for _, acct := range resp.Accounts {
		snap.BalanceUSD += firstPositive(
			parseFloat(acct.TotalAssetValue),
			parseFloat(acct.Collateral),
			parseFloat(acct.CrossAssetValue),
		)
		snap.AvailableUSD += parseFloat(acct.AvailableBalance)
		for _, pos := range acct.Positions {
			snap.MarginUsedUSD += parseFloat(pos.AllocatedMargin)
		}
	}
	if snap.BalanceUSD <= 0 {
		snap.BalanceUSD = snap.AvailableUSD + snap.MarginUsedUSD
	}
	if snap.BalanceUSD <= 0 {
		snap.BalanceUSD = snap.AvailableUSD
	}
	snap.EquityUSD = snap.BalanceUSD
	if snap.AvailableUSD <= 0 && snap.BalanceUSD > 0 {
		snap.AvailableUSD = maxf(0, snap.BalanceUSD-snap.MarginUsedUSD)
	}
	return snap, true, nil
}

func parseFloat(value string) float64 {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0
	}
	f, err := strconv.ParseFloat(value, 64)
	if err != nil {
		return 0
	}
	return f
}

func firstPositive(values ...float64) float64 {
	for _, value := range values {
		if value > 0 {
			return value
		}
	}
	return 0
}

func maxf(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}
