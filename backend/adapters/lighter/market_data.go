package lighter

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/SpaceCadetOG/lighter-cloud-bot/backend/internal/market"
)

type orderBookDetailsResponse struct {
	Code             int                     `json:"code"`
	OrderBookDetails []orderBookDetailsEntry `json:"order_book_details"`
}

type orderBookDetailsEntry struct {
	MarketID     int     `json:"market_id"`
	Symbol       string  `json:"symbol"`
	Status       string  `json:"status"`
	OpenInterest float64 `json:"open_interest"`
}

type exchangeStatsResponse struct {
	Code           int                 `json:"code"`
	OrderBookStats []exchangeStatEntry `json:"order_book_stats"`
}

type exchangeStatEntry struct {
	Symbol                string  `json:"symbol"`
	LastTradePrice        float64 `json:"last_trade_price"`
	DailyPriceChange      float64 `json:"daily_price_change"`
	DailyQuoteTokenVolume float64 `json:"daily_quote_token_volume"`
}

type fundingRatesResponse struct {
	Code         int                `json:"code"`
	FundingRates []fundingRateEntry `json:"funding_rates"`
}

type fundingRateEntry struct {
	Symbol string  `json:"symbol"`
	Rate   float64 `json:"rate"`
}

func (c *Client) Markets(ctx context.Context) ([]market.Market, error) {
	now := time.Now().UTC().Unix()
	rawDetails, err := c.public.OrderBookDetails(ctx)
	if err != nil {
		return nil, err
	}
	var details orderBookDetailsResponse
	if err := json.Unmarshal(rawDetails, &details); err != nil {
		return nil, fmt.Errorf("decode orderBookDetails: %w", err)
	}

	statsMap, err := c.exchangeStats(ctx)
	if err != nil {
		return nil, err
	}
	fundingMap, err := c.fundingRates(ctx)
	if err != nil {
		return nil, err
	}

	rows := make([]market.Market, 0, len(details.OrderBookDetails))
	for _, detail := range details.OrderBookDetails {
		stat := statsMap[detail.Symbol]
		price := stat.LastTradePrice
		oiUSD := detail.OpenInterest * price
		row := market.Market{
			Symbol:        detail.Symbol,
			MarketID:      detail.MarketID,
			Status:        detail.Status,
			LastPrice:     price,
			MarkPrice:     price,
			IndexPrice:    price,
			Change24h:     stat.DailyPriceChange,
			VolumeUSD:     stat.DailyQuoteTokenVolume,
			OIUSD:         oiUSD,
			FundingRate:   fundingMap[detail.Symbol],
			LastTickerTs:  &now,
			LastOITs:      &now,
			LastFundingTs: &now,
		}
		if row.IndexPrice > 0 && row.MarkPrice > 0 {
			row.BasisPct = ((row.MarkPrice - row.IndexPrice) / row.IndexPrice) * 100
		}
		rows = append(rows, row)
	}
	return rows, nil
}

func (c *Client) exchangeStats(ctx context.Context) (map[string]exchangeStatEntry, error) {
	raw, err := c.public.ExchangeStats(ctx)
	if err != nil {
		return nil, err
	}
	var resp exchangeStatsResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, fmt.Errorf("decode exchangeStats: %w", err)
	}
	out := make(map[string]exchangeStatEntry, len(resp.OrderBookStats))
	for _, row := range resp.OrderBookStats {
		out[row.Symbol] = row
	}
	return out, nil
}

func (c *Client) fundingRates(ctx context.Context) (map[string]float64, error) {
	raw, err := c.public.FundingRates(ctx)
	if err != nil {
		return nil, err
	}
	var resp fundingRatesResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, fmt.Errorf("decode funding-rates: %w", err)
	}
	out := make(map[string]float64, len(resp.FundingRates))
	for _, row := range resp.FundingRates {
		out[row.Symbol] = row.Rate
	}
	return out, nil
}
