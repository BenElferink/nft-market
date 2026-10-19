import { afterEach, describe, expect, it, vi } from "vitest";
import { act, cleanup, renderHook, waitFor } from "@testing-library/react";
import { StrictMode, type ReactNode } from "react";
import { useCursorResults, type CursorPage } from "./use-cursor-results";

afterEach(cleanup);
type Item = { id: string };
const getKey = (item: Item) => item.id;
function deferred<T>() {
  let resolve!: (value: T) => void;
  let reject!: (reason: Error) => void;
  const promise = new Promise<T>((ok, fail) => { resolve = ok; reject = fail; });
  return { promise, resolve, reject };
}

describe("cursor activity results", () => {
  it("loads initial results, deduplicates appends and makes one request at a time", async () => {
    const more = deferred<CursorPage<Item>>();
    const loadPage = vi.fn().mockResolvedValueOnce({ items: [{ id: "a" }], nextCursor: "next" }).mockReturnValueOnce(more.promise);
    const { result } = renderHook(() => useCursorResults({ queryKey: "all", loadPage, getKey }));
    await waitFor(() => expect(result.current.items).toEqual([{ id: "a" }]));
    act(() => { result.current.loadMore(); result.current.loadMore(); });
    await waitFor(() => expect(loadPage).toHaveBeenCalledTimes(2));
    expect(loadPage.mock.calls[1][0]).toBe("next");
    await act(async () => more.resolve({ items: [{ id: "a" }, { id: "b" }, { id: "b" }], nextCursor: null }));
    expect(result.current.items).toEqual([{ id: "a" }, { id: "b" }]);
    expect(result.current.hasMore).toBe(false);
    act(() => result.current.loadMore());
    expect(loadPage).toHaveBeenCalledTimes(2);
  });

  it("cancels a previous filter request and ignores its late response", async () => {
    const old = deferred<CursorPage<Item>>();
    const latest = deferred<CursorPage<Item>>();
    const loadPage = vi.fn().mockReturnValueOnce(old.promise).mockReturnValueOnce(latest.promise);
    const { result, rerender, unmount } = renderHook(({ queryKey }) => useCursorResults({ queryKey, loadPage, getKey }), { initialProps: { queryKey: "all" } });
    await waitFor(() => expect(loadPage).toHaveBeenCalledTimes(1));
    const oldSignal = loadPage.mock.calls[0][1] as AbortSignal;
    rerender({ queryKey: "aggro" });
    expect(result.current.items).toEqual([]);
    expect(result.current.loading).toBe(true);
    expect(oldSignal.aborted).toBe(true);
    await waitFor(() => expect(loadPage).toHaveBeenCalledTimes(2));
    await act(async () => latest.resolve({ items: [{ id: "fresh" }], nextCursor: null }));
    await act(async () => old.resolve({ items: [{ id: "stale" }], nextCursor: "old" }));
    expect(result.current.items).toEqual([{ id: "fresh" }]);
    unmount();
  });

  it("retries initial failures and preserves cards and cursor on append failures", async () => {
    const loadPage = vi.fn().mockRejectedValueOnce(new Error("offline"))
      .mockResolvedValueOnce({ items: [{ id: "a" }], nextCursor: "page2" })
      .mockRejectedValueOnce(new Error("offline"))
      .mockResolvedValueOnce({ items: [{ id: "b" }], nextCursor: null });
    const { result } = renderHook(() => useCursorResults({ queryKey: "all", loadPage, getKey }));
    await waitFor(() => expect(result.current.error).toBe("Activity could not be loaded."));
    act(() => result.current.retry());
    await waitFor(() => expect(result.current.items).toEqual([{ id: "a" }]));
    act(() => result.current.loadMore());
    await waitFor(() => expect(result.current.error).toBe("More activity could not be loaded."));
    expect(result.current.items).toEqual([{ id: "a" }]);
    act(() => result.current.retry());
    await waitFor(() => expect(result.current.items).toEqual([{ id: "a" }, { id: "b" }]));
    expect(loadPage.mock.calls.map(([cursor]) => cursor)).toEqual([undefined, undefined, "page2", "page2"]);
  });

  it("rejects a repeating cursor instead of looping requests", async () => {
    const loadPage = vi.fn().mockResolvedValueOnce({ items: [{ id: "a" }], nextCursor: "same" }).mockResolvedValueOnce({ items: [], nextCursor: "same" });
    const { result } = renderHook(() => useCursorResults({ queryKey: "all", loadPage, getKey }));
    await waitFor(() => expect(result.current.loaded).toBe(true));
    act(() => result.current.loadMore());
    await waitFor(() => expect(result.current.error).toBe("More activity could not be loaded."));
    expect(result.current.items).toEqual([{ id: "a" }]);
    act(() => result.current.loadMore());
    expect(loadPage).toHaveBeenCalledTimes(2);
  });

  it("ignores queued load callbacks from an older filter generation", async () => {
    const loadPage = vi.fn().mockResolvedValue({ items: [{ id: "a" }], nextCursor: "more" });
    const { result, rerender } = renderHook(({ queryKey }) => useCursorResults({ queryKey, loadPage, getKey }), { initialProps: { queryKey: "old" } });
    await waitFor(() => expect(result.current.loaded).toBe(true));
    const staleLoadMore = result.current.loadMore;
    rerender({ queryKey: "new" });
    await waitFor(() => expect(result.current.loaded).toBe(true));
    await act(async () => {});
    const calls = loadPage.mock.calls.length;
    act(() => staleLoadMore());
    expect(loadPage).toHaveBeenCalledTimes(calls);
    expect(result.current.loading).toBe(false);
    expect(result.current.key).toBe("new");
  });

  it("ignores a saved retry from an initial failure in an older scope", async () => {
    const loadPage = vi.fn().mockRejectedValueOnce(new Error("offline")).mockResolvedValue({ items: [{ id: "new" }], nextCursor: null });
    const { result, rerender } = renderHook(({ queryKey }) => useCursorResults({ queryKey, loadPage, getKey }), { initialProps: { queryKey: "old" } });
    await waitFor(() => expect(result.current.error).toBeTruthy());
    const staleRetry = result.current.retry;
    rerender({ queryKey: "new" });
    await waitFor(() => expect(result.current.loaded).toBe(true));
    await act(async () => {});
    act(() => staleRetry());
    expect(loadPage).toHaveBeenCalledTimes(2);
    expect(result.current.items).toEqual([{ id: "new" }]);
    expect(result.current.loading).toBe(false);
    expect(result.current.key).toBe("new");
  });

  it("recovers from Strict Mode effect replay and aborts on unmount", async () => {
    const waiting = deferred<CursorPage<Item>>();
    const loadPage = vi.fn().mockReturnValue(waiting.promise);
    const { result, unmount } = renderHook(() => useCursorResults({ queryKey: "all", loadPage, getKey }), { wrapper: ({ children }: { children: ReactNode }) => <StrictMode>{children}</StrictMode> });
    await waitFor(() => expect(loadPage).toHaveBeenCalled());
    await act(async () => waiting.resolve({ items: [], nextCursor: "more" }));
    expect(result.current.loaded).toBe(true);
    await act(async () => {});
    loadPage.mockImplementation(() => new Promise(() => {}));
    act(() => result.current.loadMore());
    await waitFor(() => expect(loadPage.mock.calls.at(-1)![0]).toBe("more"));
    const pendingSignal = loadPage.mock.calls.at(-1)![1] as AbortSignal;
    unmount();
    expect(pendingSignal.aborted).toBe(true);
  });
});
