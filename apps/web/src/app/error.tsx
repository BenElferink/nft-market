"use client";

import { Button } from "@/components/ui/button";
import Link from "next/link";
import { RefreshCw } from "lucide-react";

export default function MarketError() {
  return <section className="glass p-3 sm:p-4" role="alert">
    <h1 className="text-xl font-semibold sm:text-2xl">Market temporarily unavailable</h1>
    <p className="mt-2 text-sm text-muted">We couldn’t load the public API. Your wallet and saved favorites haven’t been changed.</p>
    <div className="mt-3 flex flex-wrap gap-2">
      <Button variant="primary" type="button" className="inline-flex items-center gap-2 px-4 py-2" onClick={() => window.location.reload()}><RefreshCw aria-hidden="true" className="h-4 w-4" />Try again</Button>
      <Link href="/favorites" className="btn-ghost px-4 py-2">Open favorites</Link>
    </div>
  </section>;
}
