import { act, cleanup, renderHook, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { useMarketSnapshot, type MarketSnapshot } from "./use-market-snapshot";

afterEach(cleanup);
const seed = (name: string, asOf = 1): MarketSnapshot<string> => ({
  items: [name],
  asOf,
});
describe("bounded market snapshot lifecycle", () => {
  it("uses server data without fetching, adopts replacement server props and fences a late refresh", async () => {
    let finish!: (value: MarketSnapshot<string>) => void;
    let signal!: AbortSignal;
    const load = vi.fn((input: AbortSignal) => {
      signal = input;
      return new Promise<MarketSnapshot<string>>((resolve) => {
        finish = resolve;
      });
    });
    const original = seed("Original");
    const view = renderHook(({ initial }) => useMarketSnapshot(load, initial), {
      initialProps: { initial: original },
    });
    expect(load).not.toHaveBeenCalled();
    act(() => view.result.current.reload());
    expect(view.result.current.loading).toBe(true);
    view.rerender({ initial: seed("Server replacement", 2) });
    expect(signal.aborted).toBe(true);
    expect(view.result.current.items).toEqual(["Server replacement"]);
    expect(view.result.current.asOf).toBe(2);
    expect(view.result.current.loading).toBe(false);
    await act(async () => {
      finish(seed("Stale refresh", 3));
    });
    expect(view.result.current.items).toEqual(["Server replacement"]);
    expect(load).toHaveBeenCalledOnce();
  });
  it("aborts superseded requests and only commits the latest response", async () => {
    const pending: {
      signal: AbortSignal;
      finish: (value: MarketSnapshot<string>) => void;
    }[] = [];
    const load = vi.fn(
      (signal: AbortSignal) =>
        new Promise<MarketSnapshot<string>>((finish) => {
          pending.push({ signal, finish });
        }),
    );
    const view = renderHook(() => useMarketSnapshot(load));
    act(() => view.result.current.reload());
    expect(pending[0].signal.aborted).toBe(true);
    await act(async () => {
      pending[1].finish(seed("Latest"));
    });
    await act(async () => {
      pending[0].finish(seed("Obsolete"));
    });
    expect(view.result.current.items).toEqual(["Latest"]);
    expect(view.result.current.loading).toBe(false);
  });
  it("retains data through a rejected refresh and can recover", async () => {
    const load = vi
      .fn()
      .mockRejectedValueOnce(new Error("offline"))
      .mockResolvedValueOnce(seed("Recovered"));
    const initial = seed("Cached");
    const view = renderHook(() => useMarketSnapshot(load, initial));
    act(() => view.result.current.reload());
    await waitFor(() => expect(view.result.current.error).toBe(true));
    expect(view.result.current.items).toEqual(["Cached"]);
    act(() => view.result.current.reload());
    await waitFor(() =>
      expect(view.result.current.items).toEqual(["Recovered"]),
    );
    expect(view.result.current.error).toBe(false);
  });
});
