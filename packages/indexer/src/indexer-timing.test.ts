import { afterEach, describe, expect, it, vi } from "vitest";
import { emitIndexerTiming } from "./indexer-timing.ts";

describe("emitIndexerTiming", () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it("logs structured market-listings-window events", () => {
    const info = vi.spyOn(console, "info").mockImplementation(() => {});
    emitIndexerTiming("market", "market-listings-window", 42_000, {
      address: "addr1w82au04…",
      cursorFrom: 2_000_001,
      cursorTo: 4_000_001,
      matchCount: 120,
      batches: 10,
    });
    expect(info).toHaveBeenCalledOnce();
    expect(info.mock.calls[0]![0]).toBe("[indexer-timing]");
    const event = JSON.parse(info.mock.calls[0]![1] as string);
    expect(event.pipeline).toBe("market");
    expect(event.step).toBe("market-listings-window");
    expect(event.durationMs).toBe(42_000);
    expect(event.detail).toMatchObject({ matchCount: 120, batches: 10 });
  });

  it("skips invalid durations", () => {
    const info = vi.spyOn(console, "info").mockImplementation(() => {});
    emitIndexerTiming("market", "market-listings-window", -1);
    emitIndexerTiming("market", "market-listings-window", Number.NaN);
    expect(info).not.toHaveBeenCalled();
  });
});
