package market

type ExecutionResult struct {
	SpreadBps      float64
	TopBookUSD     float64
	EstSlippageBps float64
	Penalty        float64
	Flags          []string
}

func evalExecution(m Market, cfg RankConfig) ExecutionResult {
	r := ExecutionResult{
		SpreadBps:      ptrVal(m.SpreadBps),
		TopBookUSD:     ptrVal(m.TopBookUSD),
		EstSlippageBps: ptrVal(m.EstSlippageBps),
		Flags:          make([]string, 0, 6),
	}
	if !cfg.EnableExecPenalty {
		return r
	}

	spreadPen := 0.0
	if m.SpreadBps == nil {
		spreadPen = cfg.ExecMaxPenalty * 0.35
		r.Flags = append(r.Flags, "spread_missing")
	} else if *m.SpreadBps > cfg.SpreadBpsSoft {
		den := cfg.SpreadBpsHard - cfg.SpreadBpsSoft
		if den <= 0 {
			den = 1
		}
		spreadPen = clamp((*m.SpreadBps-cfg.SpreadBpsSoft)/den, 0, 1) * (cfg.ExecMaxPenalty * 0.45)
		if *m.SpreadBps > cfg.SpreadBpsHard {
			r.Flags = append(r.Flags, "spread_hard")
		}
	}

	depthPen := 0.0
	if m.TopBookUSD == nil || *m.TopBookUSD <= 0 {
		depthPen = cfg.ExecMaxPenalty * 0.30
		r.Flags = append(r.Flags, "topbook_missing")
	} else {
		minDepth := max(cfg.MinTopBookUSD, cfg.TargetClipUSD)
		if *m.TopBookUSD < minDepth {
			depthPen = (1 - clamp(*m.TopBookUSD/minDepth, 0, 1)) * (cfg.ExecMaxPenalty * 0.35)
			r.Flags = append(r.Flags, "topbook_thin")
		}
	}

	slipPen := 0.0
	if m.EstSlippageBps == nil {
		slipPen = cfg.ExecMaxPenalty * 0.20
		r.Flags = append(r.Flags, "slippage_missing")
	} else if cfg.MaxEstSlipBps > 0 {
		slipPen = clamp(*m.EstSlippageBps/cfg.MaxEstSlipBps, 0, 1) * (cfg.ExecMaxPenalty * 0.30)
		if *m.EstSlippageBps > cfg.MaxEstSlipBps {
			r.Flags = append(r.Flags, "slippage_high")
		}
	}

	r.Penalty = clamp(spreadPen+depthPen+slipPen, 0, cfg.ExecMaxPenalty)
	return r
}

func ptrVal(v *float64) float64 {
	if v == nil {
		return 0
	}
	return *v
}
