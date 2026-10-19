"use client";

import { Badge } from "@/components/badge";
import { useTradingUnavailable } from "@/components/trading-context";

/** Decorative ECG and a textual status; readiness comes from public release checks. */
export function TradingHeartbeat({ message }: { message: string | null }) {
  const checking = message?.startsWith("Checking") ?? false;
  const live = message === null;
  const label = checking ? "Checking" : live ? "Live" : "Offline";
  return <Badge size="s" variant={live ? "up" : "default"} className="market-heartbeat" data-live={live} data-testid="live-badge" title={message ?? "Aggro trading is available"}
    role="status" aria-label={`Aggro trading: ${label}${message && !checking ? `. ${message}` : ""}`}>
    <span className="market-heartbeat-dot" aria-hidden="true" />
    {label}
    <svg viewBox="0 0 64 20" className="h-5 w-16" aria-hidden="true" fill="none">
      <path d={live ? "M0 10H15L20 10L23 3L27 17L31 6L34 10H64" : "M0 10H64"} stroke="currentColor" strokeWidth="1.5" strokeLinejoin="round" />
    </svg>
  </Badge>;
}
/** Home presentation reads the same release state without importing the provider. */
export function MarketHeartbeat() {
  return <TradingHeartbeat message={useTradingUnavailable()} />;
}
