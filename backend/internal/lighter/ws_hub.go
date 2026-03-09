package internal

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gorilla/websocket"
)

type publicWSHub struct {
	url           string
	marketIDs     []int
	onTrade       func(int, []TradeTick)
	onOrderBook   func(int, BookSnapshot)
	onMarketStats func(MarketStatsSnapshot)
	onConnection  func(bool, error)
}

func (h *publicWSHub) Run(ctx context.Context) {
	backoff := time.Second
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}

		if err := h.runOnce(ctx); err != nil {
			if h.onConnection != nil {
				h.onConnection(false, err)
			}
			timer := time.NewTimer(backoff)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
			if backoff < 30*time.Second {
				backoff *= 2
			}
			continue
		}
		backoff = time.Second
	}
}

func (h *publicWSHub) runOnce(ctx context.Context) error {
	conn, _, err := websocket.DefaultDialer.DialContext(ctx, h.url, http.Header{})
	if err != nil {
		return err
	}
	defer conn.Close()

	if h.onConnection != nil {
		h.onConnection(true, nil)
	}

	for _, marketID := range h.marketIDs {
		if err := h.subscribe(conn, fmt.Sprintf("trade/%d", marketID)); err != nil {
			return err
		}
		if err := h.subscribe(conn, fmt.Sprintf("order_book/%d", marketID)); err != nil {
			return err
		}
		if err := h.subscribe(conn, fmt.Sprintf("market_stats/%d", marketID)); err != nil {
			return err
		}
	}

	for {
		select {
		case <-ctx.Done():
			return nil
		default:
		}

		var envelope map[string]json.RawMessage
		if err := conn.ReadJSON(&envelope); err != nil {
			return err
		}

		channel := stringValue(envelope, "channel")
		msgType := stringValue(envelope, "type")
		switch {
		case strings.HasPrefix(msgType, "update/trade"):
			marketID := marketIDFromChannel(channel)
			var payload struct {
				Trades []struct {
					ID          int64  `json:"id"`
					Price       string `json:"price"`
					Size        string `json:"size"`
					IsMakerAsk  bool   `json:"is_maker_ask"`
					TimestampMs int64  `json:"timestamp"`
				} `json:"trades"`
			}
			if err := decodePayload(envelope, "trades", &payload.Trades); err != nil {
				continue
			}
			trades := make([]TradeTick, 0, len(payload.Trades))
			for _, rawTrade := range payload.Trades {
				price := parseFloat(rawTrade.Price)
				size := parseFloat(rawTrade.Size)
				ts := time.UnixMilli(rawTrade.TimestampMs)
				if rawTrade.TimestampMs == 0 {
					ts = time.Now()
				}
				trades = append(trades, TradeTick{
					ID:             rawTrade.ID,
					Price:          price,
					Size:           size,
					USDNotional:    price * size,
					AggressiveBuy:  rawTrade.IsMakerAsk,
					Timestamp:      ts,
					BlockTimestamp: rawTrade.TimestampMs,
				})
			}
			if h.onTrade != nil && len(trades) > 0 {
				h.onTrade(marketID, trades)
			}
		case strings.HasPrefix(msgType, "update/order_book"), strings.HasPrefix(msgType, "subscribed/order_book"):
			marketID := marketIDFromChannel(channel)
			var payload struct {
				OrderBook struct {
					Asks       []bookLevelPayload `json:"asks"`
					Bids       []bookLevelPayload `json:"bids"`
					Nonce      int64              `json:"nonce"`
					BeginNonce int64              `json:"begin_nonce"`
				} `json:"order_book"`
			}
			if err := decodePayload(envelope, "order_book", &payload.OrderBook); err != nil {
				continue
			}
			book := BookSnapshot{
				Asks:       parseBookLevels(payload.OrderBook.Asks),
				Bids:       parseBookLevels(payload.OrderBook.Bids),
				Nonce:      payload.OrderBook.Nonce,
				BeginNonce: payload.OrderBook.BeginNonce,
				Timestamp:  time.Now(),
			}
			if h.onOrderBook != nil {
				h.onOrderBook(marketID, book)
			}
		case strings.HasPrefix(msgType, "update/market_stats"), strings.HasPrefix(msgType, "subscribed/market_stats"):
			marketID := marketIDFromChannel(channel)
			var payload struct {
				MarketStats struct {
					Symbol             string `json:"symbol"`
					MarketID           int    `json:"market_id"`
					IndexPrice         string `json:"index_price"`
					MarkPrice          string `json:"mark_price"`
					LastTradePrice     string `json:"last_trade_price"`
					OpenInterest       string `json:"open_interest"`
					CurrentFundingRate string `json:"current_funding_rate"`
					FundingRate        string `json:"funding_rate"`
					DailyBaseVolume    string `json:"daily_base_token_volume"`
					DailyQuoteVolume   string `json:"daily_quote_token_volume"`
					DailyPriceLow      string `json:"daily_price_low"`
					DailyPriceHigh     string `json:"daily_price_high"`
					DailyPriceChange   string `json:"daily_price_change"`
				} `json:"market_stats"`
			}
			if err := decodePayload(envelope, "market_stats", &payload.MarketStats); err != nil {
				continue
			}
			stats := MarketStatsSnapshot{
				MarketID:           marketID,
				Symbol:             payload.MarketStats.Symbol,
				IndexPrice:         parseFloat(payload.MarketStats.IndexPrice),
				MarkPrice:          parseFloat(payload.MarketStats.MarkPrice),
				LastTradePrice:     parseFloat(payload.MarketStats.LastTradePrice),
				OpenInterest:       parseFloat(payload.MarketStats.OpenInterest),
				CurrentFundingRate: parseFloat(payload.MarketStats.CurrentFundingRate),
				FundingRate:        parseFloat(payload.MarketStats.FundingRate),
				DailyBaseVolume:    parseFloat(payload.MarketStats.DailyBaseVolume),
				DailyQuoteVolume:   parseFloat(payload.MarketStats.DailyQuoteVolume),
				DailyPriceLow:      parseFloat(payload.MarketStats.DailyPriceLow),
				DailyPriceHigh:     parseFloat(payload.MarketStats.DailyPriceHigh),
				DailyPriceChange:   parseFloat(payload.MarketStats.DailyPriceChange),
				Timestamp:          time.Now(),
			}
			if payload.MarketStats.MarketID != 0 {
				stats.MarketID = payload.MarketStats.MarketID
			}
			if h.onMarketStats != nil {
				h.onMarketStats(stats)
			}
		}
	}
}

func (h *publicWSHub) subscribe(conn *websocket.Conn, channel string) error {
	return conn.WriteJSON(map[string]string{
		"type":    "subscribe",
		"channel": channel,
	})
}

type bookLevelPayload struct {
	Price string `json:"price"`
	Size  string `json:"size"`
}

func parseBookLevels(levels []bookLevelPayload) []BookLevel {
	out := make([]BookLevel, 0, len(levels))
	for _, level := range levels {
		out = append(out, BookLevel{
			Price: parseFloat(level.Price),
			Size:  parseFloat(level.Size),
		})
	}
	return out
}

func marketIDFromChannel(channel string) int {
	parts := strings.Split(channel, ":")
	if len(parts) < 2 {
		return 0
	}
	value, _ := strconv.Atoi(parts[len(parts)-1])
	return value
}

func parseFloat(value string) float64 {
	f, _ := strconv.ParseFloat(value, 64)
	return f
}

func stringValue(envelope map[string]json.RawMessage, key string) string {
	var value string
	_ = json.Unmarshal(envelope[key], &value)
	return value
}

func decodePayload(envelope map[string]json.RawMessage, key string, target any) error {
	raw, ok := envelope[key]
	if !ok {
		return fmt.Errorf("missing payload: %s", key)
	}
	return json.Unmarshal(raw, target)
}
