import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, cleanup, renderHook, waitFor } from "@testing-library/react";
import { StrictMode, type ReactNode } from "react";
import { createFeedPageStore, useFeedPages, type FeedPageStoreOptions } from "./use-feed-pages";
import type { CursorPage } from "./feed-page";

type Item = { id: string };
const getKey = (item: Item) => item.id;
const PAGE = 3;

/** Cursor "p<n>" holds items n*PAGE..n*PAGE+PAGE-1; the first page has no cursor. */
function feedOf(totalPages: number) {
  const page = (n: number): CursorPage<Item> => ({
    items: Array.from({ length: PAGE }, (_, i) => ({ id: `i${n * PAGE + i}` })),
    nextCursor: n + 1 >= totalPages ? null : `p${n + 1}`,
  });
  return vi.fn(async (cursor: string | undefined) => page(cursor === undefined ? 0 : Number(cursor.slice(1))));
}
const flush = () => act(async () => { await vi.advanceTimersByTimeAsync(0); });
const tick = (ms: number) => act(async () => { await vi.advanceTimersByTimeAsync(ms); });

function setup(over: Partial<FeedPageStoreOptions<Item>> & { pages?: number } = {}) {
  const loadPage = over.loadPage ?? feedOf(over.pages ?? 100);
  const store = createFeedPageStore<Item>({ queryKey: "all", getKey, loadPage, ...over });
  store.start();
  return { store, loadPage: loadPage as ReturnType<typeof feedOf> };
}
/** Loads pages through loadMore, advancing the clock past the load interval each time. */
async function autoLoad(store: ReturnType<typeof setup>["store"], pages: number) {
  for (let i = 0; i < pages; i++) { store.loadMore(); await tick(400); }
}

beforeEach(() => { vi.useFakeTimers(); });
afterEach(() => { cleanup(); vi.useRealTimers(); });

describe("feed page store", () => {
  it("loads the first page, appends by cursor and dedupes keys across pages", async () => {
    const loadPage = vi.fn()
      .mockResolvedValueOnce({ items: [{ id: "a" }, { id: "b" }], nextCursor: "c1" })
      .mockResolvedValueOnce({ items: [{ id: "b" }, { id: "c" }, { id: "c" }], nextCursor: null });
    const { store } = setup({ loadPage });
    await flush();
    expect(store.getState().count).toBe(2);
    store.loadMore();
    await flush();
    expect(loadPage.mock.calls.map(([cursor]) => cursor)).toEqual([undefined, "c1"]);
    expect([0, 1, 2].map(store.getItem)).toEqual([{ id: "a" }, { id: "b" }, { id: "c" }]);
    expect(store.getItemKey(2)).toBe("c");
    expect(store.getState().endReason).toBe("exhausted");
    store.loadMore();
    await flush();
    expect(loadPage).toHaveBeenCalledTimes(2);
  });

  it("keeps one request in flight and spaces auto-loads at least 400 ms apart", async () => {
    const { store, loadPage } = setup();
    await flush();
    store.loadMore();
    store.loadMore();
    await flush();
    // The first append is due 400 ms after the previous append start (none yet), so it starts now.
    expect(loadPage).toHaveBeenCalledTimes(2);
    store.loadMore();
    await tick(399);
    expect(loadPage).toHaveBeenCalledTimes(2);
    await tick(1);
    expect(loadPage).toHaveBeenCalledTimes(3);
    expect(loadPage.mock.calls[2][0]).toBe("p2");
  });

  it("never runs two requests at once", async () => {
    let active = 0, peak = 0;
    const loadPage = vi.fn(async (cursor: string | undefined) => {
      peak = Math.max(peak, ++active);
      await new Promise(resolve => setTimeout(resolve, 250));
      active--;
      const n = cursor === undefined ? 0 : Number(cursor.slice(1));
      return { items: [{ id: `i${n}` }], nextCursor: `p${n + 1}` };
    });
    const { store } = setup({ loadPage });
    await tick(250);
    for (let i = 0; i < 5; i++) { store.loadMore(); store.setVisibleRange(0, 0); await tick(100); }
    await tick(2000);
    expect(peak).toBe(1);
  });

  it("evicts pages beyond the window and refetches them by cursor when revisited", async () => {
    const { store, loadPage } = setup({ windowPages: 3, pagesPerCheckpoint: 50 });
    await flush();
    store.reportPageHeight(0, 300);
    await autoLoad(store, 4); // pages 0..4, window keeps 3
    const state = store.getState();
    expect(state.pages).toHaveLength(5);
    expect(state.pages.filter(page => page.items).length).toBe(3);
    expect(store.getPageMeta(0)).toMatchObject({ resident: false, cursor: undefined, count: PAGE, measuredHeight: 300 });
    expect(store.getPageMeta(4)?.resident).toBe(true);
    // Total count and keys stay stable for evicted rows; the item itself is gone.
    expect(state.count).toBe(5 * PAGE);
    expect(store.getItem(0)).toBeUndefined();
    expect(store.getItemKey(0)).toBe("i0");
    expect(store.estimateItemSize(0)).toBe(100);
    expect(store.estimateItemSize(PAGE * 4)).toBe(120);

    const calls = loadPage.mock.calls.length;
    store.setVisibleRange(0, 1);
    await flush();
    expect(loadPage.mock.calls.length).toBe(calls + 1);
    expect(loadPage.mock.calls.at(-1)![0]).toBeUndefined();
    expect(store.getItem(0)).toEqual({ id: "i0" });
    // The farthest page (the tail) was evicted to honour the window.
    expect(store.getState().pages.filter(page => page.items).length).toBe(3);
    expect(store.getPageMeta(4)?.resident).toBe(false);
    expect(store.getState().nextCursor).toBe("p5");
  });

  it("holds at most the window of items for a long feed", async () => {
    const { store } = setup({ windowPages: 20, pagesPerCheckpoint: 1000, maxItems: 100_000 });
    await flush();
    await autoLoad(store, 40);
    const resident = store.getState().pages.reduce((n, page) => n + (page.items?.length ?? 0), 0);
    expect(resident).toBeLessThanOrEqual(20 * PAGE);
    expect(store.getState().count).toBe(41 * PAGE);
  });

  it("stops at a checkpoint after N auto-loaded pages and resumes on a tap", async () => {
    const { store, loadPage } = setup({ pagesPerCheckpoint: 2 });
    await flush();
    await autoLoad(store, 5);
    expect(loadPage).toHaveBeenCalledTimes(3); // first page + 2 auto-loads
    expect(store.atCheckpoint()).toBe(true);
    store.resume();
    await flush();
    expect(loadPage).toHaveBeenCalledTimes(4);
    expect(store.atCheckpoint()).toBe(false);
    await autoLoad(store, 5);
    expect(loadPage).toHaveBeenCalledTimes(5); // the tap's load counted as the first of the next 2
    expect(store.atCheckpoint()).toBe(true);
  });

  it("defaults to a checkpoint after 5 auto-loaded pages", async () => {
    const { store, loadPage } = setup();
    await flush();
    await autoLoad(store, 9);
    expect(loadPage).toHaveBeenCalledTimes(6);
    expect(store.atCheckpoint()).toBe(true);
  });

  it("ends with a refine-with-filters state at the item ceiling", async () => {
    const { store, loadPage } = setup({ maxItems: 4 * PAGE, pagesPerCheckpoint: 50 });
    await flush();
    await autoLoad(store, 10);
    expect(loadPage).toHaveBeenCalledTimes(4);
    const state = store.getState();
    expect(state.count).toBe(4 * PAGE);
    expect(state.endReason).toBe("ceiling");
    expect(state.nextCursor).toBe("p4");
    expect(store.hasMore()).toBe(false);
    store.resume();
    await flush();
    expect(loadPage).toHaveBeenCalledTimes(4);
  });

  it("reports exhaustion, not the ceiling, when the last page lands on the limit", async () => {
    const { store } = setup({ pages: 2, maxItems: 2 * PAGE, pagesPerCheckpoint: 50 });
    await flush();
    await autoLoad(store, 3);
    expect(store.getState().endReason).toBe("exhausted");
  });

  it("aborts the request in flight on destroy and ignores its late response", async () => {
    let resolve!: (page: CursorPage<Item>) => void;
    const loadPage = vi.fn(() => new Promise<CursorPage<Item>>(done => { resolve = done; }));
    const { store } = setup({ loadPage });
    await flush();
    const signal = loadPage.mock.calls[0][1] as unknown as AbortSignal;
    store.destroy();
    expect(signal.aborted).toBe(true);
    resolve({ items: [{ id: "stale" }], nextCursor: null });
    await flush();
    expect(store.getState().count).toBe(0);
    expect(store.getState().loaded).toBe(false);
  });

  it("rejects a repeating cursor instead of looping", async () => {
    const loadPage = vi.fn()
      .mockResolvedValueOnce({ items: [{ id: "a" }], nextCursor: "same" })
      .mockResolvedValueOnce({ items: [{ id: "b" }], nextCursor: "same" });
    const { store } = setup({ loadPage });
    await flush();
    store.loadMore();
    await flush();
    expect(store.getState().errorKind).toBe("append");
    expect(store.getState().count).toBe(1);
  });

  it("keeps items on an append error and Retry loads the same cursor", async () => {
    const good = feedOf(10);
    let calls = 0;
    const loadPage = vi.fn(async (cursor: string | undefined, signal: AbortSignal) => {
      if (++calls === 2) throw new Error("offline");
      return good(cursor, signal);
    });
    const { store } = setup({ loadPage: loadPage as never });
    await flush();
    store.loadMore();
    await flush();
    let state = store.getState();
    expect(state.error).toBe("More activity could not be loaded.");
    expect(state.errorKind).toBe("append");
    expect(state.count).toBe(PAGE);
    store.loadMore(); // blocked while the error stands
    await tick(1000);
    expect(loadPage).toHaveBeenCalledTimes(2);
    store.retry();
    await flush();
    state = store.getState();
    expect(state.error).toBe("");
    expect(state.count).toBe(2 * PAGE);
    expect(loadPage.mock.calls.map(([cursor]) => cursor)).toEqual([undefined, "p1", "p1"]);
  });

  it("retries a failed initial load and a failed refetch", async () => {
    const good = feedOf(10);
    let first = true;
    const initial = vi.fn(async (cursor: string | undefined) => {
      if (first) { first = false; throw new Error("offline"); }
      return good(cursor);
    });
    const a = setup({ loadPage: initial });
    await flush();
    expect(a.store.getState().error).toBe("Activity could not be loaded.");
    a.store.retry();
    await flush();
    expect(a.store.getState().count).toBe(PAGE);

    const loadPage = vi.fn(good);
    const { store } = setup({ loadPage, windowPages: 1, pagesPerCheckpoint: 50 });
    await flush();
    await autoLoad(store, 1);
    loadPage.mockRejectedValueOnce(new Error("offline"));
    store.setVisibleRange(0, 0);
    await flush();
    expect(store.getState().errorKind).toBe("refetch");
    store.retry();
    await flush();
    expect(store.getItem(0)).toEqual({ id: "i0" });
    expect(store.getState().error).toBe("");
  });

  it("round-trips a snapshot: cursors, heights and keys survive, items refetch", async () => {
    const first = setup({ windowPages: 2, pagesPerCheckpoint: 50 });
    await flush();
    await autoLoad(first.store, 3);
    first.store.reportPageHeight(0, 330);
    first.store.reportPageHeight(2, 270);
    const snapshot = JSON.parse(JSON.stringify(first.store.snapshot()));
    expect(snapshot.pages.map((page: { cursor: string | null }) => page.cursor)).toEqual([null, "p1", "p2", "p3"]);
    expect(snapshot.nextCursor).toBe("p4");

    const loadPage = feedOf(100);
    const second = createFeedPageStore<Item>({ queryKey: "all", getKey, loadPage });
    expect(second.restore({ ...snapshot, queryKey: "other" })).toBe(false);
    expect(second.restore(snapshot)).toBe(true);
    second.start();
    await flush();
    expect(loadPage).not.toHaveBeenCalled(); // nothing visible yet, so nothing fetched
    expect(second.getState().count).toBe(4 * PAGE);
    expect(second.getItemKey(7)).toBe("i7");
    expect(second.getItem(7)).toBeUndefined();
    expect(second.getPageMeta(0)?.measuredHeight).toBe(330);
    expect(second.getPageMeta(2)?.measuredHeight).toBe(270);
    expect(second.snapshot()).toEqual(snapshot);

    second.setVisibleRange(7, 7);
    await flush();
    expect(loadPage.mock.calls).toEqual([["p2", expect.anything()]]);
    expect(second.getItem(7)).toEqual({ id: "i7" });
    second.loadMore();
    await flush();
    expect(loadPage.mock.calls.at(-1)![0]).toBe("p4");
  });

  it("restores at creation without a first-page request", async () => {
    const first = setup();
    await flush();
    const snapshot = first.store.snapshot()!;
    const loadPage = feedOf(100);
    const store = createFeedPageStore<Item>({ queryKey: "all", getKey, loadPage, snapshot });
    store.start();
    await flush();
    expect(loadPage).not.toHaveBeenCalled();
    expect(store.getState().loaded).toBe(true);
  });

  it("starts loaded on an initial page, with no first request, and continues from its cursor", async () => {
    const loadPage = feedOf(100);
    const store = createFeedPageStore<Item>({ queryKey: "all", getKey, loadPage, initialPage: { items: [{ id: "s0" }, { id: "s1" }], nextCursor: "p1" } });
    expect(store.getState().loaded).toBe(true);
    expect([0, 1].map(store.getItem)).toEqual([{ id: "s0" }, { id: "s1" }]);
    store.start();
    await flush();
    expect(loadPage).not.toHaveBeenCalled();
    store.loadMore();
    await flush();
    expect(loadPage.mock.calls.map(([cursor]) => cursor)).toEqual(["p1"]);
    expect(store.getState().count).toBe(2 + PAGE);
  });

  it("prefers a restorable snapshot to the initial page", async () => {
    const first = setup();
    await flush();
    const snapshot = first.store.snapshot()!;
    const store = createFeedPageStore<Item>({ queryKey: "all", getKey, loadPage: feedOf(100), snapshot, initialPage: { items: [{ id: "s0" }], nextCursor: null } });
    expect(store.getItemKey(0)).toBe("i0");
  });

  it("restores a snapshot into a store whose key differs only by the seed that started it", async () => {
    const first = createFeedPageStore<Item>({ queryKey: "list#read-1", scope: "list", getKey, loadPage: feedOf(100) });
    first.start();
    await flush();
    const snapshot = first.snapshot()!;
    expect(snapshot.queryKey).toBe("list");
    const later = createFeedPageStore<Item>({ queryKey: "list#read-2", scope: "list", getKey, loadPage: feedOf(100) });
    expect(later.restore(snapshot)).toBe(true);
    const other = createFeedPageStore<Item>({ queryKey: "other#read-1", scope: "other", getKey, loadPage: feedOf(100) });
    expect(other.restore(snapshot)).toBe(false);
  });

  it("does not snapshot before the first page", () => {
    const store = createFeedPageStore<Item>({ queryKey: "all", getKey, loadPage: feedOf(1) });
    expect(store.snapshot()).toBeNull();
  });
});

describe("useFeedPages", () => {
  it("aborts the old scope's request when filters change and ignores its late page", async () => {
    vi.useRealTimers();
    const resolvers: ((page: CursorPage<Item>) => void)[] = [];
    const loadPage = vi.fn(() => new Promise<CursorPage<Item>>(done => { resolvers.push(done); }));
    const { result, rerender } = renderHook(({ queryKey }) => useFeedPages<Item>({ queryKey, loadPage, getKey }), { initialProps: { queryKey: "all" } });
    await waitFor(() => expect(loadPage).toHaveBeenCalledTimes(1));
    const oldSignal = loadPage.mock.calls[0][1] as unknown as AbortSignal;
    rerender({ queryKey: "aggro" });
    expect(oldSignal.aborted).toBe(true);
    expect(result.current.key).toBe("aggro");
    expect(result.current.count).toBe(0);
    await waitFor(() => expect(loadPage).toHaveBeenCalledTimes(2));
    await act(async () => resolvers[1]({ items: [{ id: "fresh" }], nextCursor: null }));
    await act(async () => resolvers[0]({ items: [{ id: "stale" }], nextCursor: null }));
    expect(result.current.count).toBe(1);
    expect(result.current.getItem(0)).toEqual({ id: "fresh" });
    expect(result.current.ended).toBe("exhausted");
  });

  it("renders the initial page on the first pass and reads again after leaving its key", async () => {
    vi.useRealTimers();
    const loadPage = feedOf(100);
    const initialPage = { items: [{ id: "s0" }, { id: "s1" }], nextCursor: "p1" };
    const { result, rerender } = renderHook(({ queryKey }) => useFeedPages<Item>({ queryKey, loadPage, getKey, initialPage }), { initialProps: { queryKey: "all" } });
    expect(result.current.loaded).toBe(true);
    expect(result.current.getItem(0)).toEqual({ id: "s0" });
    expect(loadPage).not.toHaveBeenCalled();
    rerender({ queryKey: "aggro" });
    expect(result.current.loaded).toBe(false);
    await waitFor(() => expect(result.current.getItem(0)).toEqual({ id: "i0" }));
    rerender({ queryKey: "all" });
    expect(result.current.loaded).toBe(false);
    await waitFor(() => expect(result.current.getItem(0)).toEqual({ id: "i0" }));
  });

  it("survives Strict Mode effect replay and aborts on unmount", async () => {
    vi.useRealTimers();
    const loadPage = vi.fn(() => new Promise<CursorPage<Item>>(() => {}));
    const { unmount } = renderHook(() => useFeedPages<Item>({ queryKey: "all", loadPage, getKey }), { wrapper: ({ children }: { children: ReactNode }) => <StrictMode>{children}</StrictMode> });
    await waitFor(() => expect(loadPage.mock.calls.length).toBeGreaterThanOrEqual(1));
    const signal = loadPage.mock.calls.at(-1)![1] as unknown as AbortSignal;
    expect(signal.aborted).toBe(false);
    unmount();
    expect(signal.aborted).toBe(true);
  });

  it("exposes checkpoint and ceiling flags", async () => {
    vi.useRealTimers();
    const loadPage = feedOf(100);
    const { result } = renderHook(() => useFeedPages<Item>({ queryKey: "all", loadPage, getKey, pagesPerCheckpoint: 1, minLoadIntervalMs: 1, maxItems: 3 * PAGE }));
    await waitFor(() => expect(result.current.loaded).toBe(true));
    act(() => result.current.loadMore());
    await waitFor(() => expect(result.current.atCheckpoint).toBe(true));
    expect(result.current.hasMore).toBe(false);
    act(() => result.current.resume());
    await waitFor(() => expect(result.current.refineWithFilters).toBe(true));
    expect(result.current.count).toBe(3 * PAGE);
  });
});
