"use client";
// Isolated QA app only. Production TradingStatusProvider remains unchanged.
import { type ReactNode } from "react";
import { TradingHeartbeat } from "@/components/market-heartbeat";
export function useTradingUnavailable(): string | null {
  return null;
}
export function TradingStatusProvider({ children }: { children: ReactNode }) {
  return <>{children}</>;
}
export function TradingStatus() {
  return null;
}

/** Explicitly simulated readiness in the isolated wallet harness only. */
export function MarketHeartbeat() { return <TradingHeartbeat message={null} />; }
