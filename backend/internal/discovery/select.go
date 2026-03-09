package discovery

import (
	"sort"

	"github.com/SpaceCadetOG/lighter-cloud-bot/backend/internal/market"
)

type Config struct {
	TopN          int
	MinInPlay     float64
	MinSideScore  float64
	MinVolumeUSD  float64
	RequireActive bool
}

func DefaultConfig() Config {
	return Config{
		TopN:          12,
		MinInPlay:     60,
		MinSideScore:  70,
		MinVolumeUSD:  250_000,
		RequireActive: true,
	}
}

func Select(scored []market.Scored, cfg Config) []market.Scored {
	out := make([]market.Scored, 0, len(scored))
	for _, row := range scored {
		if cfg.RequireActive && !row.Eligible {
			continue
		}
		if row.InPlayScore < cfg.MinInPlay || row.VolumeUSD < cfg.MinVolumeUSD {
			continue
		}
		out = append(out, row)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].InPlayScore == out[j].InPlayScore {
			return out[i].VolumeUSD > out[j].VolumeUSD
		}
		return out[i].InPlayScore > out[j].InPlayScore
	})
	if cfg.TopN > 0 && len(out) > cfg.TopN {
		return out[:cfg.TopN]
	}
	return out
}

func SelectDirectional(scored []market.Scored, side string, cfg Config) []market.Scored {
	out := make([]market.Scored, 0, len(scored))
	for _, row := range scored {
		if cfg.RequireActive && !row.Eligible {
			continue
		}
		if row.InPlayScore < cfg.MinInPlay || row.VolumeUSD < cfg.MinVolumeUSD {
			continue
		}
		if market.SideScore(row, side) < cfg.MinSideScore {
			continue
		}
		out = append(out, row)
	}
	sort.Slice(out, func(i, j int) bool {
		left := market.SideScore(out[i], side)
		right := market.SideScore(out[j], side)
		if left == right {
			return out[i].InPlayScore > out[j].InPlayScore
		}
		return left > right
	})
	if cfg.TopN > 0 && len(out) > cfg.TopN {
		return out[:cfg.TopN]
	}
	return out
}
