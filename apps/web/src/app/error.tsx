"use client";

export default function MarketError({ reset }: { reset: () => void }) {
  return <section className="glass rounded-2xl p-6" role="alert">
    <h1 className="text-xl font-semibold">Market temporarily unavailable</h1>
    <p className="mt-2 text-sm text-muted">We couldn’t load the public API. Your wallet and saved favorites are still available.</p>
    <button type="button" className="btn-ghost mt-4 px-4 py-2" onClick={reset}>Try again</button>
  </section>;
}
