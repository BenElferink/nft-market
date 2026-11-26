"use client";

import { Badge } from "@/components/badge";
import { TRADING_CHECKING_MESSAGE, TRADING_RELEASE_PENDING_MESSAGE, useTradingUnavailable } from "@/components/trading-context";

/** Textual status with a decorative ECG only while live; readiness comes from public release checks. */
export function TradingHeartbeat({ message }: { message: string | null }) {
  const checking = message?.startsWith("Checking") ?? false;
  const live = message === null;
  const label = checking ? "Checking" : live ? "Live" : "Offline";
  return <Badge size="s" variant={live ? "up" : "default"} className="market-heartbeat" data-live={live} data-testid="live-badge" title={message ?? "Aggro trading is available"}
    role="status" aria-label={`Aggro trading: ${label}${message && !checking ? `. ${message}` : ""}`}>
    <span className="market-heartbeat-dot" aria-hidden="true" />
    {label}
    {live ? <svg viewBox="0 0 64 20" className="h-5 w-16" aria-hidden="true" fill="none">
      <path d="M0 10H15L20 10L23 3L27 17L31 6L34 10H64" stroke="currentColor" strokeWidth="1.5" strokeLinejoin="round" />
    </svg> : null}
  </Badge>;
}
/** Home presentation reads the same release state without importing the provider. */
export function MarketHeartbeat() {
  return <TradingHeartbeat message={useTradingUnavailable()} />;
}

/**
 * One plain status for a market that has nothing to show yet. It names the state a guest can
 * act on and carries no trading authority: readiness still comes from the release checks.
 */
export function TradingOpensSoon({ message }: { message: string | null }) {
  const label = message === TRADING_CHECKING_MESSAGE ? "Checking trading"
    : message === TRADING_RELEASE_PENDING_MESSAGE ? "Trading opens soon"
      : "Trading unavailable";
  return <Badge size="s" variant="accent" className="market-heartbeat" data-testid="trading-opens-soon" title={message ?? undefined} role="status"
    aria-label={`${label}${message ? `. ${message}` : ""}`}>
    <span className="market-heartbeat-dot" aria-hidden="true" />
    {label}
  </Badge>;
}
