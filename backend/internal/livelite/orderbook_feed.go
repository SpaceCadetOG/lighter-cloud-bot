package livelite

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/SpaceCadetOG/lighter-cloud-bot/backend/internal/risk"
	"github.com/gorilla/websocket"
)

const (
	orderBookReadWait  = 45 * time.Second
	orderBookPingEvery = 15 * time.Second
	orderBookWriteWait = 5 * time.Second
)

type bookSnapshot struct {
	Bids      []risk.Level
	Asks      []risk.Level
	Nonce     int64
	Timestamp time.Time
}

type orderBookFeed struct {
	url          string
	marketIDs    []int
	onBook       func(int, bookSnapshot)
	onConnection func(bool, error)
}

func (f *orderBookFeed) Run(ctx context.Context) {
	backoff := time.Second
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}

		if err := f.runOnce(ctx); err != nil {
			if f.onConnection != nil {
				f.onConnection(false, err)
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

func (f *orderBookFeed) runOnce(ctx context.Context) error {
	conn, _, err := websocket.DefaultDialer.DialContext(ctx, f.url, http.Header{})
	if err != nil {
		return err
	}
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(orderBookReadWait))
	conn.SetPongHandler(func(string) error {
		return conn.SetReadDeadline(time.Now().Add(orderBookReadWait))
	})
	conn.SetPingHandler(func(appData string) error {
		_ = conn.SetReadDeadline(time.Now().Add(orderBookReadWait))
		return conn.WriteControl(websocket.PongMessage, []byte(appData), time.Now().Add(orderBookWriteWait))
	})

	if f.onConnection != nil {
		f.onConnection(true, nil)
	}

	pingCtx, cancelPing := context.WithCancel(ctx)
	defer cancelPing()
	go func() {
		ticker := time.NewTicker(orderBookPingEvery)
		defer ticker.Stop()
		for {
			select {
			case <-pingCtx.Done():
				return
			case <-ticker.C:
				_ = conn.WriteControl(websocket.PingMessage, []byte("lighter-live-lite"), time.Now().Add(orderBookWriteWait))
			}
		}
	}()

	for _, marketID := range f.marketIDs {
		_ = conn.SetWriteDeadline(time.Now().Add(orderBookWriteWait))
		if err := conn.WriteJSON(map[string]string{
			"type":    "subscribe",
			"channel": fmt.Sprintf("order_book/%d", marketID),
		}); err != nil {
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

		msgType := wsStringValue(envelope, "type")
		if !strings.HasPrefix(msgType, "update/order_book") && !strings.HasPrefix(msgType, "subscribed/order_book") {
			continue
		}
		marketID := wsMarketIDFromChannel(wsStringValue(envelope, "channel"))
		if marketID == 0 {
			continue
		}
		var payload struct {
			OrderBook struct {
				Asks  []wsBookLevel `json:"asks"`
				Bids  []wsBookLevel `json:"bids"`
				Nonce int64         `json:"nonce"`
			} `json:"order_book"`
		}
		if err := wsDecodePayload(envelope, "order_book", &payload.OrderBook); err != nil {
			continue
		}
		if f.onBook != nil {
			f.onBook(marketID, bookSnapshot{
				Asks:      wsParseBookLevels(payload.OrderBook.Asks),
				Bids:      wsParseBookLevels(payload.OrderBook.Bids),
				Nonce:     payload.OrderBook.Nonce,
				Timestamp: time.Now().UTC(),
			})
		}
	}
}

type wsBookLevel struct {
	Price string `json:"price"`
	Size  string `json:"size"`
}

func wsParseBookLevels(levels []wsBookLevel) []risk.Level {
	out := make([]risk.Level, 0, len(levels))
	for _, level := range levels {
		out = append(out, risk.Level{
			Price: wsParseFloat(level.Price),
			Size:  wsParseFloat(level.Size),
		})
	}
	return out
}

func wsParseFloat(value string) float64 {
	f, _ := strconv.ParseFloat(value, 64)
	return f
}

func wsStringValue(envelope map[string]json.RawMessage, key string) string {
	var value string
	_ = json.Unmarshal(envelope[key], &value)
	return value
}

func wsDecodePayload(envelope map[string]json.RawMessage, key string, target any) error {
	raw, ok := envelope[key]
	if !ok {
		return fmt.Errorf("missing payload: %s", key)
	}
	return json.Unmarshal(raw, target)
}

func wsMarketIDFromChannel(channel string) int {
	if channel == "" {
		return 0
	}
	idx := strings.LastIndexAny(channel, "/:")
	if idx >= 0 && idx+1 < len(channel) {
		channel = channel[idx+1:]
	}
	value, _ := strconv.Atoi(channel)
	return value
}
