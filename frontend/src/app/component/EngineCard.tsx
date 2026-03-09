"use client";

import { useBotStatus } from "./hooks/useBotStatus";

export default function EngineCard() {
  const { status, loading, error, refresh, start, stop } = useBotStatus();
  const primaryMarket = status?.markets?.[0] ?? null;

  return (
    <div className="max-w-6xl mx-auto px-4 pb-10 text-slate-100">
      <h2 className="text-lg font-semibold mb-2">Engine Status</h2>
      <div className="rounded-xl border border-white/5 bg-black/30 px-4 py-4 text-sm">
        <div className="flex flex-col gap-3 md:flex-row md:items-start md:justify-between">
          <div className="space-y-1">
            <p>
              Bot Status:{" "}
              <span className="font-semibold">
                {status?.running ? "RUNNING" : "STOPPED"}
              </span>
            </p>
            <p>
              Feed:{" "}
              <span className="font-semibold">
                {status?.connected ? "CONNECTED" : "DISCONNECTED"}
              </span>
            </p>
            <p>
              Mode: <span className="font-semibold uppercase">{status?.mode ?? "paper"}</span>
            </p>
            <p>
              Equity:{" "}
              <span className="font-semibold">
                ${status?.equity_usd?.toFixed(2) ?? "0.00"}
              </span>
            </p>
          </div>

          <div className="flex flex-wrap gap-2">
            <button
              type="button"
              onClick={start}
              disabled={loading}
              className="rounded-md border border-emerald-400/40 bg-emerald-700/60 px-3 py-1.5 text-xs font-medium hover:bg-emerald-600/70 disabled:opacity-50"
            >
              Start
            </button>
            <button
              type="button"
              onClick={stop}
              disabled={loading}
              className="rounded-md border border-amber-400/40 bg-amber-700/60 px-3 py-1.5 text-xs font-medium hover:bg-amber-600/70 disabled:opacity-50"
            >
              Stop
            </button>
            <button
              type="button"
              onClick={refresh}
              disabled={loading}
              className="rounded-md border border-purple-400/40 bg-purple-700/60 px-3 py-1.5 text-xs font-medium hover:bg-purple-600/70 disabled:opacity-50"
            >
              Refresh
            </button>
          </div>
        </div>

        {error && (
          <div className="mt-3 rounded-md border border-red-500/40 bg-red-900/30 px-3 py-2 text-xs text-red-200">
            {error}
          </div>
        )}

        {status?.last_error && (
          <div className="mt-3 rounded-md border border-amber-500/40 bg-amber-900/30 px-3 py-2 text-xs text-amber-100">
            Last backend error: {status.last_error}
          </div>
        )}

        {primaryMarket && (
          <div className="mt-4 grid gap-3 lg:grid-cols-[1.1fr_1fr]">
            <div className="rounded-lg border border-white/5 bg-black/30 px-3 py-3">
              <div className="mb-2 flex items-center justify-between">
                <div className="font-semibold">{primaryMarket.symbol}</div>
                <div className="text-xs uppercase text-purple-200/80">
                  {primaryMarket.regime}
                </div>
              </div>

              <div className="grid grid-cols-2 gap-2 text-xs">
                <Metric label="Price" value={fmt(primaryMarket.features.price)} />
                <Metric label="Mark" value={fmt(primaryMarket.features.mark_price)} />
                <Metric label="POC" value={fmt(primaryMarket.features.poc)} />
                <Metric label="AVWAP" value={fmt(primaryMarket.features.avwap)} />
                <Metric label="VAL" value={fmt(primaryMarket.features.val)} />
                <Metric label="VAH" value={fmt(primaryMarket.features.vah)} />
                <Metric label="Delta 1m" value={compact(primaryMarket.features.delta_1m)} />
                <Metric label="Cum Delta" value={compact(primaryMarket.features.cumulative_delta)} />
                <Metric
                  label="Spread %"
                  value={`${(primaryMarket.features.spread_pct * 100).toFixed(3)}%`}
                />
                <Metric label="ATR 10m" value={fmt(primaryMarket.features.atr_10m)} />
              </div>
            </div>

            <div className="rounded-lg border border-white/5 bg-black/30 px-3 py-3">
              <div className="mb-2 font-semibold">Latest Signal</div>
              {primaryMarket.last_signal ? (
                <div className="space-y-2 text-xs">
                  <div className="flex items-center justify-between">
                    <span className="uppercase text-slate-300">
                      {primaryMarket.last_signal.direction}
                    </span>
                    <span className="font-semibold">
                      {primaryMarket.last_signal.grade} / {primaryMarket.last_signal.score}
                    </span>
                  </div>
                  <div>Entry {fmt(primaryMarket.last_signal.entry_price)}</div>
                  <div>Stop {fmt(primaryMarket.last_signal.stop_price)}</div>
                  <div>TP1 {fmt(primaryMarket.last_signal.take_profit_1)}</div>
                  <div className="text-slate-300">
                    {primaryMarket.last_signal.reasons.join(", ")}
                  </div>
                </div>
              ) : (
                <div className="text-xs text-slate-300/80">
                  No trade-grade signal yet. Warmup remaining:{" "}
                  {primaryMarket.features.warmup_remaining}
                </div>
              )}
            </div>
          </div>
        )}

        {!!status?.open_positions?.length && (
          <div className="mt-4 rounded-lg border border-white/5 bg-black/30 px-3 py-3">
            <div className="mb-2 font-semibold">Open Paper Positions</div>
            <div className="space-y-1 text-xs">
              {status.open_positions.map((position) => (
                <div key={position.id} className="flex items-center justify-between gap-3">
                  <span>
                    {position.symbol} {position.direction} {position.leverage.toFixed(1)}x
                  </span>
                  <span>
                    ${position.size_usd.toFixed(2)} at {fmt(position.entry_price)}
                  </span>
                </div>
              ))}
            </div>
          </div>
        )}

        {!status?.running && (
          <p className="mt-3 text-xs text-slate-300/80">
            Live execution is not wired yet. This engine runs paper-mode signals and managed paper positions against Lighter public market data.
          </p>
        )}
      </div>
    </div>
  );
}

function Metric({ label, value }: { label: string; value: string }) {
  return (
    <div className="rounded-md border border-white/5 bg-white/5 px-2 py-2">
      <div className="text-[10px] uppercase tracking-wide text-slate-400">{label}</div>
      <div className="mt-1 font-mono text-slate-100">{value}</div>
    </div>
  );
}

function fmt(n: number | undefined | null): string {
  if (n == null || Number.isNaN(n)) return "-";
  if (Math.abs(n) >= 1000) return n.toFixed(2);
  return n.toFixed(4);
}

function compact(n: number | undefined | null): string {
  if (n == null || Number.isNaN(n)) return "-";
  if (Math.abs(n) >= 1_000_000) return `${(n / 1_000_000).toFixed(2)}M`;
  if (Math.abs(n) >= 1_000) return `${(n / 1_000).toFixed(2)}K`;
  return n.toFixed(2);
}
