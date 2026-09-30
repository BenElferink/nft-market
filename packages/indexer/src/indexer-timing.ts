/** Structured timing events for Vercel runtime logs (`[indexer-timing]` prefix). */
export type IndexerTimingEvent = {
  at: string;
  pipeline: "chain" | "market";
  step: string;
  durationMs: number;
  detail?: Record<string, unknown>;
};

export function emitIndexerTiming(
  pipeline: "chain" | "market",
  step: string,
  durationMs: number,
  detail?: Record<string, unknown>,
): void {
  if (!Number.isFinite(durationMs) || durationMs < 0) return;
  const event: IndexerTimingEvent = {
    at: new Date().toISOString(),
    pipeline,
    step,
    durationMs: Math.round(durationMs),
    ...(detail ? { detail } : {}),
  };
  console.info("[indexer-timing]", JSON.stringify(event));
}
