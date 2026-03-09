"use client";

import React, { useEffect, useMemo, useState } from "react";

const API_BASE =
  process.env.NEXT_PUBLIC_API_BASE?.replace(/\/$/, "") ||
  "http://localhost:8080";

type ScannerMarketRow = {
  symbol: string;
  market_id: number;
  status: string;
  index_price: number;
  mark_price: number;
  last_price: number;
  open_24h_price: number;
  change_24h_pct: number;
  open_interest_usd: number;
  volume_24h_usd: number;
  funding_rate_8h: number;
  basis_pct: number;
  in_play_score: number;
  long_score: number;
  short_score: number;
  score: number;
  normalized_score: number;
  grade: string;
  confidence: number;
  completeness: number;
  regime: string;
  bias: "long" | "short" | "neutral" | string;
  reason: string;
  data_flags?: string[];
  long_grade?: string;
  short_grade?: string;
  long_state?: string;
  short_state?: string;
  long_slope?: number;
  short_slope?: number;
  long_rank?: number;
  short_rank?: number;
  long_momentum?: boolean;
  short_momentum?: boolean;
};

type ScannerResponse = {
  generated_at: number;
  markets: ScannerMarketRow[];
  qualified: ScannerMarketRow[];
  in_play: ScannerMarketRow[];
  longs: ScannerMarketRow[];
  shorts: ScannerMarketRow[];
};

type FilterMode = "all" | "gainers" | "losers";
type SortKey =
  | "symbol"
  | "index_price"
  | "score"
  | "grade"
  | "state"
  | "confidence"
  | "change_24h_pct"
  | "volume_24h_usd"
  | "open_interest_usd"
  | "funding_rate_8h"
  | "in_play_score"
  | "long_score"
  | "short_score"
  | "bias";

type SortDirection = "asc" | "desc";

function getErrorMessage(error: unknown): string {
  if (error instanceof Error) return error.message;
  return "Failed to fetch scanner";
}

export default function MarketsPage() {
  const [scanner, setScanner] = useState<ScannerResponse | null>(null);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [search, setSearch] = useState("");
  const [filterMode, setFilterMode] = useState<FilterMode>("all");
  const [sortKey, setSortKey] = useState<SortKey>("score");
  const [sortDir, setSortDir] = useState<SortDirection>("desc");
  const [selectedSymbol, setSelectedSymbol] = useState<string | null>(null);

  useEffect(() => {
    let cancelled = false;

    async function load() {
      try {
        setLoading(true);
        setError(null);

        const res = await fetch(`${API_BASE}/api/markets/scanner`);
        if (!res.ok) throw new Error(`HTTP ${res.status}`);

        const data = (await res.json()) as ScannerResponse;
        if (!cancelled) {
          setScanner(data);
        }
      } catch (err: unknown) {
        if (!cancelled) {
          console.error("load scanner error:", err);
          setError(getErrorMessage(err));
        }
      } finally {
        if (!cancelled) {
          setLoading(false);
        }
      }
    }

    load();
    const timer = window.setInterval(load, 8000);
    return () => {
      cancelled = true;
      window.clearInterval(timer);
    };
  }, []);

  const visibleRows = useMemo(() => {
    const markets =
      scanner?.qualified && scanner.qualified.length > 0
        ? scanner.qualified
        : scanner?.markets ?? [];
    return [...markets]
      .filter((market) => {
        const term = search.trim().toUpperCase();
        if (term && !market.symbol.toUpperCase().includes(term)) return false;

        if (filterMode === "gainers") return market.change_24h_pct > 0;
        if (filterMode === "losers") return market.change_24h_pct < 0;
        return true;
      })
      .sort((a, b) => compareRows(a, b, sortKey, sortDir));
  }, [filterMode, scanner, search, sortDir, sortKey]);

  useEffect(() => {
    if (visibleRows.length === 0) {
      setSelectedSymbol(null);
      return
    }

    const stillVisible = selectedSymbol
      ? visibleRows.some((market) => market.symbol === selectedSymbol)
      : false;

    if (!stillVisible) {
      setSelectedSymbol(visibleRows[0].symbol);
    }
  }, [selectedSymbol, visibleRows]);

  const selectedMarket = useMemo(() => {
    if (!selectedSymbol) return visibleRows[0] ?? null;
    return (
      visibleRows.find((market) => market.symbol === selectedSymbol) ??
      scanner?.qualified?.find((market) => market.symbol === selectedSymbol) ??
      scanner?.markets?.find((market) => market.symbol === selectedSymbol) ??
      null
    );
  }, [scanner, selectedSymbol, visibleRows]);

  const inPlayRows = useMemo(() => {
    const rows =
      scanner?.in_play && scanner.in_play.length > 0
        ? scanner.in_play
        : scanner?.markets ?? [];
    return [...rows]
      .sort((a, b) => compareByRating(a, b, "in_play"))
      .slice(0, 6);
  }, [scanner]);

  const longRows = useMemo(() => {
    const baseRows =
      scanner?.longs && scanner.longs.length > 0
        ? scanner.longs
        : filterSideRows(scanner?.markets ?? [], "long");
    const rows =
      baseRows.length > 0 ? baseRows : filterSideRows(scanner?.qualified ?? [], "long");
    return [...rows]
      .sort((a, b) => compareByRating(a, b, "long"))
      .slice(0, 6);
  }, [scanner]);

  const shortRows = useMemo(() => {
    const baseRows =
      scanner?.shorts && scanner.shorts.length > 0
        ? scanner.shorts
        : filterSideRows(scanner?.markets ?? [], "short");
    const rows =
      baseRows.length > 0 ? baseRows : filterSideRows(scanner?.qualified ?? [], "short");
    return [...rows]
      .sort((a, b) => compareByRating(a, b, "short"))
      .slice(0, 6);
  }, [scanner]);

  return (
    <main className="min-h-screen bg-gradient-to-b from-[#140025] via-[#090012] to-black px-4 py-8 text-white">
      <div className="mx-auto max-w-7xl">
        <header className="mb-6 flex flex-col gap-1">
          <h1 className="text-3xl font-bold tracking-wide">Markets Scanner</h1>
          <p className="text-sm text-purple-200/80">
            All qualified Lighter assets ranked by the live-lite scanner via{" "}
            <span className="font-mono">/api/markets/scanner</span>.
          </p>
        </header>

        <section className="mb-6 grid gap-4 lg:grid-cols-3">
          <ScannerCard
            title="In-Play Hot Markets"
            subtitle="Highest combined activity, confidence, and active scanner pressure."
            rows={inPlayRows}
            scoreKey="score"
            selectedSymbol={selectedSymbol}
            onSelect={setSelectedSymbol}
          />
          <ScannerCard
            title="Best Long Confluence"
            subtitle="Lighter longs ranked by scanner priority and in-play state."
            rows={longRows}
            scoreKey="long_score"
            selectedSymbol={selectedSymbol}
            onSelect={setSelectedSymbol}
          />
          <ScannerCard
            title="Best Short Confluence"
            subtitle="Lighter shorts ranked by scanner priority and in-play state."
            rows={shortRows}
            scoreKey="short_score"
            selectedSymbol={selectedSymbol}
            onSelect={setSelectedSymbol}
          />
        </section>

        {selectedMarket && (
          <section className="mb-6 grid gap-4 lg:grid-cols-[1.1fr_0.9fr]">
            <SelectedMarketCard market={selectedMarket} />
            <MarketNarrativeCard market={selectedMarket} />
          </section>
        )}

        <section className="mb-4">
          <div className="flex flex-wrap items-center gap-3">
            <input
              type="text"
              placeholder="Search markets..."
              className="rounded border border-purple-700 bg-black/40 px-3 py-1 text-sm outline-none focus:ring-2 focus:ring-purple-400"
              value={search}
              onChange={(event) => setSearch(event.target.value)}
            />

            <div className="inline-flex overflow-hidden rounded border border-purple-700 text-sm">
              <FilterButton
                active={filterMode === "all"}
                label="All"
                onClick={() => setFilterMode("all")}
              />
              <FilterButton
                active={filterMode === "gainers"}
                label="Gainers"
                onClick={() => setFilterMode("gainers")}
              />
              <FilterButton
                active={filterMode === "losers"}
                label="Losers"
                onClick={() => setFilterMode("losers")}
              />
            </div>

            <div className="text-xs text-purple-200/70">
              {loading
                ? "Refreshing scanner..."
                : `${generatedAt(scanner?.generated_at)} • ${visibleRows.length} qualified assets`}
            </div>

            {error && <span className="text-sm text-red-400">Error: {error}</span>}
          </div>
        </section>

        <section className="overflow-x-auto rounded-lg border border-purple-900 bg-black/40">
          <table className="min-w-full text-sm">
            <thead className="border-b border-purple-800 bg-purple-950/70 text-xs uppercase text-purple-200">
              <tr>
                <SortableTh label="Symbol" onClick={() => toggleSort("symbol", sortKey, sortDir, setSortKey, setSortDir)} sortKey={sortKey} activeKey="symbol" sortDir={sortDir} align="left" />
                <SortableTh label="Price" onClick={() => toggleSort("index_price", sortKey, sortDir, setSortKey, setSortDir)} sortKey={sortKey} activeKey="index_price" sortDir={sortDir} />
                <SortableTh label="Score" onClick={() => toggleSort("score", sortKey, sortDir, setSortKey, setSortDir)} sortKey={sortKey} activeKey="score" sortDir={sortDir} />
                <SortableTh label="Grade" onClick={() => toggleSort("grade", sortKey, sortDir, setSortKey, setSortDir)} sortKey={sortKey} activeKey="grade" sortDir={sortDir} align="left" />
                <SortableTh label="State" onClick={() => toggleSort("state", sortKey, sortDir, setSortKey, setSortDir)} sortKey={sortKey} activeKey="state" sortDir={sortDir} align="left" />
                <SortableTh label="Conf" onClick={() => toggleSort("confidence", sortKey, sortDir, setSortKey, setSortDir)} sortKey={sortKey} activeKey="confidence" sortDir={sortDir} />
                <SortableTh label="24h %" onClick={() => toggleSort("change_24h_pct", sortKey, sortDir, setSortKey, setSortDir)} sortKey={sortKey} activeKey="change_24h_pct" sortDir={sortDir} />
                <SortableTh label="In Play" onClick={() => toggleSort("in_play_score", sortKey, sortDir, setSortKey, setSortDir)} sortKey={sortKey} activeKey="in_play_score" sortDir={sortDir} />
                <SortableTh label="Long" onClick={() => toggleSort("long_score", sortKey, sortDir, setSortKey, setSortDir)} sortKey={sortKey} activeKey="long_score" sortDir={sortDir} />
                <SortableTh label="Short" onClick={() => toggleSort("short_score", sortKey, sortDir, setSortKey, setSortDir)} sortKey={sortKey} activeKey="short_score" sortDir={sortDir} />
                <SortableTh label="Bias" onClick={() => toggleSort("bias", sortKey, sortDir, setSortKey, setSortDir)} sortKey={sortKey} activeKey="bias" sortDir={sortDir} align="left" />
                <SortableTh label="Volume 24h" onClick={() => toggleSort("volume_24h_usd", sortKey, sortDir, setSortKey, setSortDir)} sortKey={sortKey} activeKey="volume_24h_usd" sortDir={sortDir} />
                <SortableTh label="OI USD" onClick={() => toggleSort("open_interest_usd", sortKey, sortDir, setSortKey, setSortDir)} sortKey={sortKey} activeKey="open_interest_usd" sortDir={sortDir} />
                <SortableTh label="Funding 8h" onClick={() => toggleSort("funding_rate_8h", sortKey, sortDir, setSortKey, setSortDir)} sortKey={sortKey} activeKey="funding_rate_8h" sortDir={sortDir} />
                <th className="py-2 pr-4 text-left">Reason</th>
              </tr>
            </thead>
            <tbody>
              {visibleRows.map((market) => {
                const isUp = market.change_24h_pct > 0;
                const isDown = market.change_24h_pct < 0;
                return (
                  <tr
                    key={market.symbol}
                    className={`cursor-pointer border-b border-purple-900/40 hover:bg-purple-900/30 ${
                      selectedMarket?.symbol === market.symbol ? "bg-purple-900/35" : ""
                    }`}
                    onClick={() => setSelectedSymbol(market.symbol)}
                  >
                    <td className="py-2 pl-4 pr-4 font-medium">{market.symbol}</td>
                    <td className="py-2 pr-4 text-right">{market.index_price.toFixed(4)}</td>
                    <td className="py-2 pr-4 text-right font-mono">{market.score.toFixed(2)}</td>
                    <td className="py-2 pr-4 text-left">
                      <GradePill grade={market.grade} />
                    </td>
                    <td className="py-2 pr-4 text-left text-xs text-slate-300">
                      {dominantState(market)}
                    </td>
                    <td className="py-2 pr-4 text-right">{Math.round(market.confidence * 100)}%</td>
                    <td
                      className={`py-2 pr-4 text-right ${
                        isUp ? "text-emerald-400" : isDown ? "text-red-400" : "text-gray-200"
                      }`}
                    >
                      {formatPct(market.change_24h_pct)}
                    </td>
                    <td className="py-2 pr-4 text-right">
                      <ScorePill score={market.in_play_score} tone="hot" />
                    </td>
                    <td className="py-2 pr-4 text-right">
                      <ScorePill score={market.long_score} tone="long" />
                    </td>
                    <td className="py-2 pr-4 text-right">
                      <ScorePill score={market.short_score} tone="short" />
                    </td>
                    <td className="py-2 pr-4 text-left">
                      <BiasPill bias={market.bias} />
                    </td>
                    <td className="py-2 pr-4 text-right">{formatUsd(market.volume_24h_usd)}</td>
                    <td className="py-2 pr-4 text-right">{formatUsd(market.open_interest_usd)}</td>
                    <td
                      className={`py-2 pr-4 text-right ${
                        market.funding_rate_8h > 0
                          ? "text-emerald-400"
                          : market.funding_rate_8h < 0
                            ? "text-red-400"
                            : "text-gray-200"
                      }`}
                    >
                      {market.funding_rate_8h.toFixed(6)}
                    </td>
                    <td className="py-2 pr-4 text-left text-xs text-slate-300">
                      {market.reason}
                    </td>
                  </tr>
                );
              })}

              {!loading && visibleRows.length === 0 && (
                <tr>
                  <td className="py-4 text-center text-gray-300" colSpan={15}>
                    No markets match your filters.
                  </td>
                </tr>
              )}
            </tbody>
          </table>
        </section>
      </div>
    </main>
  );
}

function ScannerCard({
  title,
  subtitle,
  rows,
  scoreKey,
  selectedSymbol,
  onSelect,
}: {
  title: string;
  subtitle: string;
  rows: ScannerMarketRow[];
  scoreKey: "score" | "in_play_score" | "long_score" | "short_score";
  selectedSymbol: string | null;
  onSelect: (symbol: string) => void;
}) {
  return (
    <section className="rounded-2xl border border-purple-500/30 bg-black/40 p-4">
      <div className="mb-3">
        <h2 className="text-lg font-semibold text-purple-100">{title}</h2>
        <p className="text-xs text-slate-300">{subtitle}</p>
      </div>

      <div className="space-y-2">
        {rows.length === 0 && (
          <div className="rounded-lg border border-white/5 bg-black/30 px-3 py-3 text-xs text-slate-300">
            No markets qualified yet.
          </div>
        )}
        {rows.map((row) => (
          <button
            type="button"
            key={`${title}-${row.symbol}`}
            onClick={() => onSelect(row.symbol)}
            className={`w-full rounded-lg border px-3 py-3 text-left transition ${
              selectedSymbol === row.symbol
                ? "border-purple-400/60 bg-purple-950/40"
                : "border-white/5 bg-black/30 hover:border-purple-400/30 hover:bg-purple-950/20"
            }`}
          >
            <div className="flex items-center justify-between gap-3">
              <div>
                <div className="font-semibold">{row.symbol}</div>
                <div className="text-[11px] text-slate-300">{row.reason}</div>
                <div className="mt-1 text-[11px] font-mono text-slate-400">
                  {scannerTapeLine(row, scoreKey)}
                </div>
              </div>
              <div className="text-right">
                <ScorePill
                  score={row[scoreKey]}
                  tone={
                    scoreKey === "long_score"
                      ? "long"
                      : scoreKey === "short_score"
                        ? "short"
                        : "hot"
                  }
                />
                <div className="mt-1 text-[11px] text-slate-400">
                  {row.change_24h_pct.toFixed(2)}%
                </div>
              </div>
            </div>
          </button>
        ))}
      </div>
    </section>
  );
}

function SelectedMarketCard({ market }: { market: ScannerMarketRow }) {
  const trendDirection =
    market.change_24h_pct > 0 ? "Upside pressure" : market.change_24h_pct < 0 ? "Downside pressure" : "Balanced tape";
  const grade = displayGrade(market.grade);

  return (
    <section className="rounded-2xl border border-purple-500/30 bg-black/40 p-4">
      <div className="mb-4 flex items-start justify-between gap-3">
        <div>
          <div className="text-xs uppercase tracking-[0.24em] text-purple-200/70">
            Selected Market
          </div>
          <h2 className="mt-1 text-2xl font-semibold">{market.symbol}</h2>
          <p className="mt-1 text-sm text-slate-300">{trendDirection}</p>
        </div>
        <BiasPill bias={market.bias} />
      </div>

      <div className="grid gap-3 md:grid-cols-3">
        <DetailMetric label="Index Price" value={market.index_price.toFixed(4)} />
        <DetailMetric label="Mark Price" value={market.mark_price.toFixed(4)} />
        <DetailMetric label="Open 24h" value={market.open_24h_price.toFixed(4)} />
        <DetailMetric label="Basis %" value={formatPct(market.basis_pct)} />
        {grade && <DetailMetric label="Grade" value={grade} />}
        <DetailMetric label="Score" value={market.score.toFixed(2)} />
        <DetailMetric label="In-Play Score" value={String(market.in_play_score)} tone="hot" />
        <DetailMetric label="Long Score" value={String(market.long_score)} tone="long" />
        <DetailMetric label="Short Score" value={String(market.short_score)} tone="short" />
        <DetailMetric label="Confidence" value={`${Math.round(market.confidence * 100)}%`} />
        <DetailMetric label="Completeness" value={`${Math.round(market.completeness * 100)}%`} />
        <DetailMetric label="Regime" value={formatRegime(market.regime)} />
        <DetailMetric label="24h Change" value={formatPct(market.change_24h_pct)} />
        <DetailMetric label="24h Volume" value={formatUsd(market.volume_24h_usd)} />
        <DetailMetric label="Open Interest" value={formatUsd(market.open_interest_usd)} />
      </div>
    </section>
  );
}

function MarketNarrativeCard({ market }: { market: ScannerMarketRow }) {
  const edge =
    market.bias === "long"
      ? "Long setups currently have the stronger scanner edge."
      : market.bias === "short"
        ? "Short setups currently have the stronger scanner edge."
        : "This market is active, but scanner edge is still mixed.";

  return (
    <section className="rounded-2xl border border-purple-500/30 bg-black/40 p-4">
      <div className="mb-4">
        <div className="text-xs uppercase tracking-[0.24em] text-purple-200/70">
          Setup Detail
        </div>
        <h2 className="mt-1 text-xl font-semibold">Why {market.symbol} is in play</h2>
      </div>

      <div className="space-y-3 text-sm text-slate-200">
        <div className="rounded-xl border border-white/5 bg-black/30 px-3 py-3">
          <div className="text-xs uppercase tracking-wide text-slate-400">Scanner Read</div>
          <div className="mt-1 font-medium">{edge}</div>
          <div className="mt-2 font-mono text-xs text-slate-400">
            {dominantTapeLine(market)}
          </div>
        </div>
        <div className="rounded-xl border border-white/5 bg-black/30 px-3 py-3">
          <div className="text-xs uppercase tracking-wide text-slate-400">Primary Reason</div>
          <div className="mt-1">{market.reason}</div>
        </div>
        <div className="rounded-xl border border-white/5 bg-black/30 px-3 py-3">
          <div className="text-xs uppercase tracking-wide text-slate-400">In-Play State</div>
          <div className="mt-1 grid gap-2 text-xs text-slate-300 md:grid-cols-2">
            <div className="font-mono">LONG: {scannerTapeLine(market, "long_score")}</div>
            <div className="font-mono">SHORT: {scannerTapeLine(market, "short_score")}</div>
          </div>
        </div>
        <div className="grid gap-3 md:grid-cols-2">
          <div className="rounded-xl border border-white/5 bg-black/30 px-3 py-3">
            <div className="text-xs uppercase tracking-wide text-slate-400">Funding 8h</div>
            <div className="mt-1 font-mono text-base">
              {market.funding_rate_8h.toFixed(6)}
            </div>
          </div>
          <div className="rounded-xl border border-white/5 bg-black/30 px-3 py-3">
            <div className="text-xs uppercase tracking-wide text-slate-400">Status</div>
            <div className="mt-1 font-mono text-base uppercase">{market.status}</div>
          </div>
        </div>
        {market.data_flags && market.data_flags.length > 0 && (
          <div className="rounded-xl border border-white/5 bg-black/30 px-3 py-3">
            <div className="text-xs uppercase tracking-wide text-slate-400">Data Flags</div>
            <div className="mt-2 flex flex-wrap gap-2">
              {market.data_flags.map((flag) => (
                <span
                  key={flag}
                  className="rounded-full border border-amber-500/30 bg-amber-950/20 px-2 py-0.5 text-[11px] uppercase tracking-wide text-amber-200"
                >
                  {flag.replaceAll("_", " ")}
                </span>
              ))}
            </div>
          </div>
        )}
      </div>
    </section>
  );
}

function DetailMetric({
  label,
  value,
  tone = "default",
}: {
  label: string;
  value: string;
  tone?: "default" | "hot" | "long" | "short";
}) {
  const toneClass =
    tone === "long"
      ? "border-emerald-500/20 bg-emerald-950/20"
      : tone === "short"
        ? "border-red-500/20 bg-red-950/20"
        : tone === "hot"
          ? "border-amber-500/20 bg-amber-950/20"
          : "border-white/5 bg-black/30";

  return (
    <div className={`rounded-xl border px-3 py-3 ${toneClass}`}>
      <div className="text-[11px] uppercase tracking-wide text-slate-400">{label}</div>
      <div className="mt-2 font-mono text-lg text-slate-100">{value}</div>
    </div>
  );
}

function FilterButton({
  active,
  label,
  onClick,
}: {
  active: boolean;
  label: string;
  onClick: () => void;
}) {
  return (
    <button
      className={`px-3 py-1 ${active ? "bg-purple-700" : "bg-black/40"}`}
      onClick={onClick}
    >
      {label}
    </button>
  );
}

function GradePill({ grade }: { grade: string }) {
  const display = displayGrade(grade);
  if (!display) return null;
  const tone =
    display === "A+" || display === "A"
      ? "border-emerald-500/30 bg-emerald-950/20 text-emerald-200"
      : display === "B"
        ? "border-cyan-500/30 bg-cyan-950/20 text-cyan-200"
        : display === "C" || display === "D"
          ? "border-amber-500/30 bg-amber-950/20 text-amber-200"
          : "border-white/10 bg-black/30 text-slate-300";
  return (
    <span className={`rounded-full border px-2 py-0.5 text-[11px] font-semibold uppercase tracking-wide ${tone}`}>
      {display}
    </span>
  );
}

function SortableTh({
  label,
  onClick,
  sortKey,
  activeKey,
  sortDir,
  align = "right",
}: {
  label: string;
  onClick: () => void;
  sortKey: SortKey;
  activeKey: SortKey;
  sortDir: SortDirection;
  align?: "left" | "right";
}) {
  const isActive = sortKey === activeKey;
  const className =
    align === "left"
      ? "py-2 pr-4 text-left cursor-pointer select-none"
      : "py-2 pr-4 text-right cursor-pointer select-none";
  return (
    <th className={className} onClick={onClick}>
      {label} {isActive ? (sortDir === "asc" ? "▲" : "▼") : ""}
    </th>
  );
}

function toggleSort(
  nextKey: SortKey,
  sortKey: SortKey,
  sortDir: SortDirection,
  setSortKey: React.Dispatch<React.SetStateAction<SortKey>>,
  setSortDir: React.Dispatch<React.SetStateAction<SortDirection>>,
) {
  if (sortKey === nextKey) {
    setSortDir(sortDir === "asc" ? "desc" : "asc");
    return;
  }
  setSortKey(nextKey);
  setSortDir(nextKey === "symbol" || nextKey === "bias" ? "asc" : "desc");
}

function compareRows(
  a: ScannerMarketRow,
  b: ScannerMarketRow,
  sortKey: SortKey,
  sortDir: SortDirection,
) {
  const values: Record<SortKey, string | number> = {
    symbol: a.symbol,
    index_price: a.index_price,
    score: a.score,
    grade: gradeWeight(a.grade),
    state: dominantState(a),
    confidence: a.confidence,
    change_24h_pct: a.change_24h_pct,
    volume_24h_usd: a.volume_24h_usd,
    open_interest_usd: a.open_interest_usd,
    funding_rate_8h: a.funding_rate_8h,
    in_play_score: a.in_play_score,
    long_score: a.long_score,
    short_score: a.short_score,
    bias: a.bias,
  };
  const otherValues: Record<SortKey, string | number> = {
    symbol: b.symbol,
    index_price: b.index_price,
    score: b.score,
    grade: gradeWeight(b.grade),
    state: dominantState(b),
    confidence: b.confidence,
    change_24h_pct: b.change_24h_pct,
    volume_24h_usd: b.volume_24h_usd,
    open_interest_usd: b.open_interest_usd,
    funding_rate_8h: b.funding_rate_8h,
    in_play_score: b.in_play_score,
    long_score: b.long_score,
    short_score: b.short_score,
    bias: b.bias,
  };

  const av = values[sortKey];
  const bv = otherValues[sortKey];
  const cmp =
    typeof av === "string" && typeof bv === "string"
      ? av.localeCompare(bv)
      : Number(av) - Number(bv);
  return sortDir === "asc" ? cmp : -cmp;
}

function ScorePill({
  score,
  tone,
}: {
  score: number;
  tone: "hot" | "long" | "short";
}) {
  const className =
    tone === "long"
      ? "border-emerald-500/40 bg-emerald-900/40 text-emerald-200"
      : tone === "short"
        ? "border-red-500/40 bg-red-900/40 text-red-200"
        : "border-amber-500/40 bg-amber-900/40 text-amber-100";
  return (
    <span className={`rounded-full border px-2 py-1 text-xs font-semibold ${className}`}>
      {score}
    </span>
  );
}

function BiasPill({ bias }: { bias: string }) {
  const normalized = bias.toLowerCase();
  const className =
    normalized === "long"
      ? "border-emerald-500/40 bg-emerald-900/40 text-emerald-200"
      : normalized === "short"
        ? "border-red-500/40 bg-red-900/40 text-red-200"
        : "border-slate-500/40 bg-slate-900/40 text-slate-200";
  return (
    <span className={`rounded-full border px-2 py-1 text-xs font-semibold uppercase ${className}`}>
      {normalized}
    </span>
  );
}

function generatedAt(timestamp?: number): string {
  if (!timestamp) return "Scanner idle";
  return `Updated ${new Date(timestamp * 1000).toLocaleTimeString()}`;
}

function formatPct(value: number): string {
  if (value === 0 || Number.isNaN(value)) return "0.00%";
  return `${value.toFixed(2)}%`;
}

function formatUsd(value: number): string {
  if (!Number.isFinite(value)) return "$0.00";
  if (Math.abs(value) >= 1_000_000_000) return `$${(value / 1_000_000_000).toFixed(2)}B`;
  if (Math.abs(value) >= 1_000_000) return `$${(value / 1_000_000).toFixed(2)}M`;
  if (Math.abs(value) >= 1_000) return `$${(value / 1_000).toFixed(2)}K`;
  return `$${value.toFixed(2)}`;
}

function scannerTapeLine(
  market: ScannerMarketRow,
  scoreKey: "score" | "in_play_score" | "long_score" | "short_score",
): string {
  if (scoreKey === "score") {
    const score = market.score.toFixed(2);
    const state = dominantState(market);
    return compactScannerLine(
      displayGrade(market.grade) ? `grade=${displayGrade(market.grade)}` : "",
      `score=${score}`,
      `slope=${dominantSlope(market).toFixed(3)}`,
      `state=${state}`,
      `momentum=${String(dominantMomentum(market))}`,
    );
  }
  if (scoreKey === "long_score") {
    return compactScannerLine(
      displayGrade(market.long_grade || market.grade) ? `grade=${displayGrade(market.long_grade || market.grade)}` : "",
      `score=${market.long_score.toFixed(2)}`,
      `slope=${(market.long_slope ?? 0).toFixed(3)}`,
      `state=${market.long_state || "idle"}`,
      `momentum=${String(Boolean(market.long_momentum))}`,
    );
  }
  if (scoreKey === "short_score") {
    return compactScannerLine(
      displayGrade(market.short_grade || market.grade) ? `grade=${displayGrade(market.short_grade || market.grade)}` : "",
      `score=${market.short_score.toFixed(2)}`,
      `slope=${(market.short_slope ?? 0).toFixed(3)}`,
      `state=${market.short_state || "idle"}`,
      `momentum=${String(Boolean(market.short_momentum))}`,
    );
  }
  const side = market.bias === "short" ? "short_score" : "long_score";
  return scannerTapeLine(market, side);
}

function compactScannerLine(...parts: string[]): string {
  return parts.filter(Boolean).join(" ");
}

function dominantTapeLine(market: ScannerMarketRow): string {
  return scannerTapeLine(market, market.bias === "short" ? "short_score" : "long_score");
}

function dominantState(market: ScannerMarketRow): string {
  return market.bias === "short"
    ? market.short_state || market.long_state || "idle"
    : market.long_state || market.short_state || "idle";
}

function dominantSlope(market: ScannerMarketRow): number {
  return market.bias === "short"
    ? market.short_slope ?? market.long_slope ?? 0
    : market.long_slope ?? market.short_slope ?? 0;
}

function dominantMomentum(market: ScannerMarketRow): boolean {
  return market.bias === "short"
    ? Boolean(market.short_momentum ?? market.long_momentum)
    : Boolean(market.long_momentum ?? market.short_momentum);
}

function compareByRating(
  a: ScannerMarketRow,
  b: ScannerMarketRow,
  mode: "in_play" | "long" | "short",
): number {
  if (mode === "long") {
    const longBiasCmp = sideBiasWeight(b, "long") - sideBiasWeight(a, "long");
    if (longBiasCmp !== 0) return longBiasCmp;
  }
  if (mode === "short") {
    const shortBiasCmp = sideBiasWeight(b, "short") - sideBiasWeight(a, "short");
    if (shortBiasCmp !== 0) return shortBiasCmp;
  }
  if (b.score !== a.score) return b.score - a.score;
  if (mode === "long" && b.long_score !== a.long_score) return b.long_score - a.long_score;
  if (mode === "short" && b.short_score !== a.short_score) return b.short_score - a.short_score;
  if (mode === "in_play" && b.in_play_score !== a.in_play_score) return b.in_play_score - a.in_play_score;
  return b.confidence - a.confidence;
}

function filterSideRows(
  rows: ScannerMarketRow[],
  side: "long" | "short",
): ScannerMarketRow[] {
  return rows.filter((row) => sideBiasWeight(row, side) > 0);
}

function sideBiasWeight(
  row: ScannerMarketRow,
  side: "long" | "short",
): number {
  if (side === "long") {
    if (row.bias === "long") return 3;
    if (row.long_score > row.short_score) return 2;
    if (row.long_score === row.short_score && row.score > 0) return 1;
    return 0;
  }
  if (row.bias === "short") return 3;
  if (row.short_score > row.long_score) return 2;
  if (row.short_score === row.long_score && row.score > 0) return 1;
  return 0;
}

function gradeWeight(grade: string): number {
  switch (displayGrade(grade)) {
    case "A+":
      return 6;
    case "A":
      return 5;
    case "B":
      return 4;
    case "C":
      return 3;
    case "D":
      return 2;
    default:
      return 0;
  }
}

function displayGrade(grade?: string): string {
  const value = (grade || "").trim().toUpperCase();
  if (!value || value === "N/A") return "";
  return value;
}

function formatRegime(regime: string): string {
  if (!regime) return "Mixed";
  return regime.replaceAll("_", " ");
}
