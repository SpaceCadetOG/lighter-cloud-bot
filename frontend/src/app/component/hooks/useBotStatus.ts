"use client";

import { useCallback, useEffect, useState } from "react";

const API_BASE =
  process.env.NEXT_PUBLIC_API_BASE?.replace(/\/$/, "") ||
  "http://localhost:8080";

export type BotFeatures = {
  price: number;
  mark_price: number;
  poc: number;
  val: number;
  vah: number;
  avwap: number;
  lower_1: number;
  upper_1: number;
  atr_10m: number;
  spread_pct: number;
  delta_1m: number;
  cumulative_delta: number;
  absorb_long: number;
  absorb_short: number;
  warmup_remaining: number;
};

export type BotSignal = {
  symbol: string;
  direction: "long" | "short";
  regime: string;
  score: number;
  grade: string;
  entry_price: number;
  stop_price: number;
  take_profit_1: number;
  take_profit_2: number;
  reasons: string[];
  features: BotFeatures;
  generated_at: string;
};

export type BotPosition = {
  id: string;
  symbol: string;
  direction: "long" | "short";
  status: string;
  entry_price: number;
  stop_price: number;
  take_profit_1: number;
  exit_price: number;
  size_usd: number;
  leverage: number;
  opened_at: string;
  closed_at?: string;
  exit_reason?: string;
  realized_pnl: number;
  signal_grade: string;
};

export type BotMarket = {
  symbol: string;
  market_id: number;
  status: string;
  last_trade_at: number;
  regime: string;
  features: BotFeatures;
  last_signal?: BotSignal | null;
  open_position?: BotPosition | null;
};

export type BotStatus = {
  running: boolean;
  connected: boolean;
  mode: string;
  executor: string;
  equity_usd: number;
  last_error?: string;
  last_update_at: number;
  markets: BotMarket[];
  open_positions: BotPosition[];
  closed_positions: BotPosition[];
};

type HookState = {
  status: BotStatus | null;
  loading: boolean;
  error: string | null;
  refresh: () => Promise<void>;
  start: () => Promise<void>;
  stop: () => Promise<void>;
};

function getErrorMessage(error: unknown, fallback: string): string {
  if (error instanceof Error) return error.message;
  return fallback;
}

export function useBotStatus(): HookState {
  const [status, setStatus] = useState<BotStatus | null>(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const fetchStatus = useCallback(async () => {
    try {
      setLoading(true);
      setError(null);
      const res = await fetch(`${API_BASE}/api/bot/status`);
      if (!res.ok) throw new Error(`status: ${res.status}`);
      const json = (await res.json()) as BotStatus;
      setStatus(json);
    } catch (err: unknown) {
      setError(getErrorMessage(err, "Failed to load bot status"));
    } finally {
      setLoading(false);
    }
  }, []);

  const sendControl = useCallback(
    async (action: "start" | "stop") => {
      try {
        setLoading(true);
        setError(null);
        const res = await fetch(`${API_BASE}/api/bot/control`, {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ action }),
        });
        if (!res.ok) throw new Error(`${action}: ${res.status}`);
        const json = (await res.json()) as BotStatus;
        setStatus(json);
      } catch (err: unknown) {
        setError(getErrorMessage(err, `Failed to ${action} bot`));
      } finally {
        setLoading(false);
      }
    },
    [],
  );

  useEffect(() => {
    fetchStatus();
    const timer = window.setInterval(fetchStatus, 2500);
    return () => window.clearInterval(timer);
  }, [fetchStatus]);

  return {
    status,
    loading,
    error,
    refresh: fetchStatus,
    start: () => sendControl("start"),
    stop: () => sendControl("stop"),
  };
}
