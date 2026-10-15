import { afterEach, describe, expect, it, vi } from "vitest";
import { act, cleanup, renderHook, waitFor } from "@testing-library/react";
import { useInfiniteResults, type ResultPage } from "./use-infinite-results";

afterEach(cleanup);
const initialItems = [{ id: "first" }];
const getKey = (item: { id: string }) => item.id;
function deferred<T>() {
  let resolve!: (value: T) => void;
  let reject!: (error: Error) => void;
  const promise = new Promise<T>((ok, fail) => { resolve = ok; reject = fail; });
  return { promise, resolve, reject };
}

describe("infinite query results", () => {
  it("appends batches without duplicate keys and stops at exhaustion", async () => {
    const loadPage = vi.fn().mockResolvedValue({ items: [{ id: "first" }, { id: "next" }], hasMore: false });
    const { result } = renderHook(() => useInfiniteResults({ enabled: true, queryKey: "all", initialKey: "all", initialItems, initialHasMore: true, pageSize: 50, loadPage, getKey }));
    expect(loadPage).not.toHaveBeenCalled();
    act(() => { result.current.loadMore(); result.current.loadMore(); });
    await waitFor(() => expect(result.current.items).toEqual([{ id: "first" }, { id: "next" }]));
    expect(loadPage).toHaveBeenCalledTimes(1);
    expect(loadPage).toHaveBeenCalledWith(50, expect.any(AbortSignal));
    act(() => result.current.loadMore());
    expect(loadPage).toHaveBeenCalledTimes(1);
  });

  it("resets to the first batch for a new filter and ignores old responses", async () => {
    const old = deferred<ResultPage<{ id: string }>>();
    const latest = deferred<ResultPage<{ id: string }>>();
    const loadPage = vi.fn().mockImplementation(() => new Promise(() => {})).mockReturnValueOnce(old.promise).mockReturnValueOnce(latest.promise);
    const { result, rerender, unmount } = renderHook(({ queryKey }) => useInfiniteResults({ enabled: true, queryKey, initialKey: "all", initialItems, initialHasMore: true, pageSize: 50, loadPage, getKey }), { initialProps: { queryKey: "all" } });
    act(() => result.current.loadMore());
    const oldSignal = loadPage.mock.calls[0][1] as AbortSignal;
    rerender({ queryKey: "rare" });
    expect(result.current.items).toEqual([]);
    expect(result.current.loading).toBe(true);
    expect(oldSignal.aborted).toBe(true);
    expect(loadPage.mock.calls[1][0]).toBe(0);
    await act(async () => latest.resolve({ items: [{ id: "rare" }], hasMore: false }));
    await act(async () => old.resolve({ items: [{ id: "stale" }], hasMore: true }));
    expect(result.current.items).toEqual([{ id: "rare" }]);
    rerender({ queryKey: "all" });
    unmount();
    expect((loadPage.mock.calls.at(-1)![1] as AbortSignal).aborted).toBe(true);
  });

  it("keeps loaded rows on append failure and retries that offset", async () => {
    const loadPage = vi.fn().mockRejectedValueOnce(new Error("offline")).mockResolvedValueOnce({ items: [{ id: "next" }], hasMore: false });
    const { result } = renderHook(() => useInfiniteResults({ enabled: true, queryKey: "all", initialKey: "all", initialItems, initialHasMore: true, pageSize: 50, loadPage, getKey }));
    act(() => result.current.loadMore());
    await waitFor(() => expect(result.current.error).toMatch(/More results/));
    expect(result.current.items).toEqual(initialItems);
    act(() => result.current.retry());
    act(() => result.current.loadMore());
    await waitFor(() => expect(result.current.items).toHaveLength(2));
    expect(loadPage.mock.calls.map(([offset]) => offset)).toEqual([50, 50]);
  });

  it("retries a failed first batch without showing no-match data", async () => {
    const loadPage = vi.fn().mockRejectedValueOnce(new Error("offline")).mockResolvedValueOnce({ items: [{ id: "found" }], hasMore: false });
    const { result } = renderHook(() => useInfiniteResults({ enabled: true, queryKey: "query", initialKey: "all", initialItems, initialHasMore: true, pageSize: 50, loadPage, getKey }));
    await waitFor(() => expect(result.current.error).toBeTruthy());
    expect(result.current.items).toEqual([]);
    act(() => result.current.retry());
    await waitFor(() => expect(result.current.items).toEqual([{ id: "found" }]));
    expect(loadPage.mock.calls.map(([offset]) => offset)).toEqual([0, 0]);
  });

  it("invalidates accumulated results when a server refresh supplies a new seed", async () => {
    const loadPage = vi.fn().mockResolvedValue({ items: [{ id: "fresh" }], hasMore: false });
    const { result, rerender } = renderHook(({ seed }) => useInfiniteResults({ enabled: true, queryKey: "all", initialKey: "all", initialItems: seed, initialHasMore: false, pageSize: 50, loadPage, getKey }), { initialProps: { seed: initialItems } });
    rerender({ seed: [{ id: "fresh" }] });
    await waitFor(() => expect(result.current.items).toEqual([{ id: "fresh" }]));
    expect(loadPage.mock.calls.map(([offset]) => offset)).toEqual([0]);
  });
});
