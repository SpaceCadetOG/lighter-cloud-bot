package lighter

import (
	"context"

	lightercore "github.com/SpaceCadetOG/lighter-cloud-bot/backend/internal/lighter"
)

type Client struct {
	public *lightercore.LighterClient
	live   *lightercore.LighterLiveTrader
}

func NewFromEnv() (*Client, error) {
	public := lightercore.NewLighterClientFromEnv()
	live, err := lightercore.NewLighterLiveTraderFromEnv(public)
	if err != nil {
		return nil, err
	}
	return &Client{public: public, live: live}, nil
}

func NewFromCore(public *lightercore.LighterClient, live *lightercore.LighterLiveTrader) *Client {
	return &Client{public: public, live: live}
}

func (c *Client) ExecutionMode() string {
	if c != nil && c.live != nil {
		return "live"
	}
	return "paper"
}

func (c *Client) CanTradeLive() bool {
	return c != nil && c.live != nil
}

func (c *Client) Public() *lightercore.LighterClient {
	return c.public
}

func (c *Client) Ping(ctx context.Context) error {
	_, err := c.public.ExchangeStats(ctx)
	return err
}
