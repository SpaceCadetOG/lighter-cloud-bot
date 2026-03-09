"use client";

import Link from "next/link";
import EngineCard from "../component/EngineCard";

const links = [
  {
    href: "/dashboard/trades",
    title: "Trades",
    description: "Paper bot status, open positions, and account views.",
  },
  {
    href: "/dashboard/markets",
    title: "Markets",
    description: "Live Lighter market list with pricing, volume, and funding.",
  },
  {
    href: "/dashboard/account",
    title: "Account",
    description: "Balance, positions, margin, and recent local order state.",
  },
];

export default function DashboardPage() {
  return (
    <main className="min-h-screen bg-gradient-to-b from-[#1a0030] via-[#0a0017] to-black px-4 py-8 text-white">
      <div className="mx-auto max-w-6xl">
        <header className="mb-6">
          <h1 className="text-3xl font-bold tracking-wide">Dashboard</h1>
          <p className="mt-1 text-sm text-purple-200/80">
            Entry point for the Lighter monitor and paper bot controls.
          </p>
        </header>

        <section className="mb-8 grid gap-4 md:grid-cols-3">
          {links.map((link) => (
            <Link
              key={link.href}
              href={link.href}
              className="rounded-2xl border border-purple-500/30 bg-black/40 p-5 transition hover:border-purple-400/60 hover:bg-purple-950/40"
            >
              <div className="text-lg font-semibold text-purple-100">
                {link.title}
              </div>
              <p className="mt-2 text-sm text-slate-300">{link.description}</p>
            </Link>
          ))}
        </section>

        <EngineCard />
      </div>
    </main>
  );
}
