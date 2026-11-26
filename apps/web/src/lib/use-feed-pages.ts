"use client";

import { useEffect, useMemo, useState, useSyncExternalStore } from "react";
import type { CursorPage } from "./feed-page";

/**
 * Windowed cursor page store for storefront feeds (archived NFT-449).
 *
 * Independent of any virtualizer. It keeps at most `windowPages` pages of items
 * in memory; evicted pages keep their cursor, item keys and measured height so
 * the list keeps a stable length and keys, and are refetched by cursor when a
 * visible range reaches them. Auto-loads obey a budget: one request in flight,
 * a minimum gap between loads, a checkpoint after N auto-loaded pages and an
 * item ceiling per visit.
 *
 * A virtualizer should use `count` rows, `getItem(i)` (undefined while the page
 * is evicted or loading), `getItemKey(i)`, `estimateItemSize(i)` for placeholders,
 * `reportPageHeight()` to record measurements and `setVisibleRange()` to drive
 * refetching of evicted pages.
 */

export type FeedEndReason = "exhausted" | "ceiling";
export type FeedErrorKind = "initial" | "append" | "refetch";

export type FeedLoadPage<T> = (cursor: string | undefined, signal: AbortSignal) => Promise<CursorPage<T>>;

export type FeedPageStoreOptions<T> = {
  queryKey: string;
  /**
   * What a saved position belongs to, when that is less than the whole key (default: `queryKey`). A feed whose
   * key carries the server's read still restores after that read changed, as the saved pages are refetched by cursor.
   */
  scope?: string;
  loadPage: FeedLoadPage<T>;
  getKey: (item: T) => string;
  label?: string;
  /** Pages of items kept in memory (default 20). */
  windowPages?: number;
  /** Auto-loaded pages before a checkpoint (default 5). The first page does not count. */
  pagesPerCheckpoint?: number;
  /** Minimum gap between auto-load request starts in ms (default 400). */
  minLoadIntervalMs?: number;
  /** Items after which the feed ends with a "refine with filters" state (default 10,000). */
  maxItems?: number;
  /** Placeholder row height for items whose page has no measurement (default 120). */
  estimatedItemHeight?: number;
  snapshot?: FeedSnapshot | null;
  /**
   * The first page, already in hand (the server's read). The store starts loaded with it, so the first rows
   * render on the server and the first request is skipped. A restorable snapshot wins over it.
   */
  initialPage?: CursorPage<unknown> | null;
};

export type FeedSnapshot = {
  version: 1;
  queryKey: string;
  pages: { cursor: string | null; keys: string[]; measuredHeight?: number }[];
  nextCursor: string | null;
  endReason: FeedEndReason | null;
  autoLoaded: number;
};

export type FeedPageMeta = {
  index: number;
  cursor: string | undefined;
  /** First item index of the page. */
  start: number;
  count: number;
  resident: boolean;
  measuredHeight: number | undefined;
};

type Page<T> = { cursor: string | undefined; keys: string[]; items: T[] | null };
export type FeedState<T> = {
  pages: Page<T>[];
  starts: number[];
  count: number;
  /** undefined until the first page arrives, null when exhausted. */
  nextCursor: string | null | undefined;
  loaded: boolean;
  loading: boolean;
  loadingMore: boolean;
  refetching: boolean;
  error: string;
  errorKind: FeedErrorKind | null;
  endReason: FeedEndReason | null;
  autoLoaded: number;
};

export const FEED_DEFAULTS = {
  windowPages: 20,
  pagesPerCheckpoint: 5,
  minLoadIntervalMs: 400,
  maxItems: 10_000,
  estimatedItemHeight: 120,
} as const;

function layout<T>(pages: Page<T>[]) {
  const starts: number[] = [];
  let count = 0;
  for (const page of pages) { starts.push(count); count += page.keys.length; }
  return { pages, starts, count };
}

function emptyState<T>(): FeedState<T> {
  return { ...layout<T>([]), nextCursor: undefined, loaded: false, loading: false, loadingMore: false, refetching: false, error: "", errorKind: null, endReason: null, autoLoaded: 0 };
}

export function createFeedPageStore<T>(options: FeedPageStoreOptions<T>) {
  const cfg: Record<keyof typeof FEED_DEFAULTS, number> = { ...FEED_DEFAULTS };
  for (const name of Object.keys(FEED_DEFAULTS) as (keyof typeof FEED_DEFAULTS)[]) {
    const value = options[name];
    if (value !== undefined && Number.isFinite(value) && value > 0) cfg[name] = value;
  }
  const label = options.label ?? "Activity";
  let loaders = { loadPage: options.loadPage, getKey: options.getKey };
  const heights = new Map<number, number>();
  const listeners = new Set<() => void>();
  let state = emptyState<T>();
  let generation = 0;
  let started = false;
  let controller: AbortController | null = null;
  let timer: ReturnType<typeof setTimeout> | null = null;
  let lastAppendStart = Number.NEGATIVE_INFINITY;
  let wantMore = false;
  let range: { start: number; end: number } | null = null;

  const set = (next: FeedState<T>) => { state = next; for (const listener of [...listeners]) listener(); };

  function pageOf(index: number, from = state) {
    if (index < 0 || index >= from.count) return -1;
    let lo = 0, hi = from.starts.length - 1;
    while (lo < hi) {
      const mid = (lo + hi + 1) >> 1;
      if (from.starts[mid] <= index) lo = mid; else hi = mid - 1;
    }
    return lo;
  }

  function anchorPage(pages: Page<T>[]) {
    if (!range) return pages.length - 1;
    const page = pageOf(Math.floor((range.start + range.end) / 2));
    return page < 0 ? pages.length - 1 : page;
  }

  /** Drops items of the resident pages farthest from the viewport until the window fits. */
  function evict(pages: Page<T>[], protect: number): Page<T>[] {
    let resident = pages.flatMap((page, index) => (page.items ? [index] : []));
    if (resident.length <= cfg.windowPages) return pages;
    const next = [...pages];
    const anchor = anchorPage(pages);
    resident = resident.filter(index => index !== protect).sort((a, b) => Math.abs(b - anchor) - Math.abs(a - anchor) || a - b);
    let excess = pages.filter(page => page.items).length - cfg.windowPages;
    for (const index of resident) {
      if (excess-- <= 0) break;
      next[index] = { ...next[index], items: null };
    }
    return next;
  }

  function endReasonFor(nextCursor: string | null, count: number): FeedEndReason | null {
    if (nextCursor === null) return "exhausted";
    return count >= cfg.maxItems ? "ceiling" : null;
  }

  const hasMore = () => state.loaded && state.nextCursor != null && !state.endReason;
  const atCheckpoint = () => hasMore() && state.autoLoaded >= cfg.pagesPerCheckpoint;

  function neededPage() {
    if (!range || !state.count) return -1;
    const first = pageOf(Math.max(0, range.start));
    const last = pageOf(Math.min(state.count - 1, range.end));
    if (first < 0 || last < 0) return -1;
    for (let index = first; index <= last; index++) if (!state.pages[index].items && state.pages[index].keys.length) return index;
    return -1;
  }

  type Kind = "initial" | "append" | "refetch";
  async function run(kind: Kind, cursor: string | undefined, pageIndex: number) {
    const mine = generation;
    const request = new AbortController();
    controller = request;
    if (kind === "append") lastAppendStart = Date.now();
    set({ ...state, error: "", errorKind: null, loading: kind === "initial", loadingMore: kind === "append", refetching: kind === "refetch" });
    const stale = () => request.signal.aborted || mine !== generation;
    try {
      const page = await Promise.resolve().then(() => loaders.loadPage(cursor, request.signal));
      if (stale()) return;
      // A non-advancing cursor would otherwise cause an endless scroll loop.
      if (kind !== "refetch" && page.nextCursor !== null && (page.nextCursor === cursor || state.pages.some(known => known.cursor === page.nextCursor))) {
        throw new Error("Feed cursor did not advance");
      }
      controller = null;
      apply(kind, pageIndex, cursor, page);
    } catch {
      if (stale()) return;
      controller = null;
      const message = kind === "append" ? `More ${label.toLowerCase()} could not be loaded.` : `${label} could not be loaded.`;
      set({ ...state, loading: false, loadingMore: false, refetching: false, error: message, errorKind: kind });
      return;
    }
    pump();
  }

  function apply(kind: Kind, pageIndex: number, cursor: string | undefined, page: CursorPage<T>) {
    const base = { ...state, loading: false, loadingMore: false, refetching: false, error: "", errorKind: null };
    const elsewhere = new Set<string>();
    state.pages.forEach((known, index) => { if (kind !== "refetch" || index !== pageIndex) for (const key of known.keys) elsewhere.add(key); });
    const items: T[] = [], keys: string[] = [];
    for (const item of page.items) {
      const key = loaders.getKey(item);
      if (!elsewhere.has(key)) { items.push(item); keys.push(key); elsewhere.add(key); }
    }
    if (kind === "refetch") {
      const pages = [...state.pages];
      pages[pageIndex] = { cursor, keys, items };
      set({ ...base, ...layout(evict(pages, pageIndex)) });
      return;
    }
    const pages = [...(kind === "initial" ? [] : state.pages), { cursor, keys, items }];
    const protectedIndex = pages.length - 1;
    const laid = layout(evict(pages, protectedIndex));
    set({
      ...base, ...laid, nextCursor: page.nextCursor, loaded: true,
      endReason: endReasonFor(page.nextCursor, laid.count),
      autoLoaded: kind === "append" ? state.autoLoaded + 1 : state.autoLoaded,
    });
  }

  function tryAppend(user: boolean) {
    if (!hasMore() || controller || state.error) { wantMore = false; return; }
    if (!user && atCheckpoint()) { wantMore = false; return; }
    if (!user) {
      const wait = lastAppendStart + cfg.minLoadIntervalMs - Date.now();
      if (wait > 0) {
        if (!timer) timer = setTimeout(() => { timer = null; pump(); }, wait);
        return;
      }
    }
    wantMore = false;
    void run("append", state.nextCursor as string, state.pages.length);
  }

  function pump() {
    if (!started || controller || state.error || !state.loaded) return;
    const needed = neededPage();
    if (needed >= 0) { void run("refetch", state.pages[needed].cursor, needed); return; }
    if (wantMore) tryAppend(false);
  }

  function applySnapshot(snapshot: FeedSnapshot) {
    heights.clear();
    const pages: Page<T>[] = snapshot.pages.map((page, index) => {
      if (page.measuredHeight !== undefined) heights.set(index, page.measuredHeight);
      return { cursor: page.cursor ?? undefined, keys: [...page.keys], items: null };
    });
    set({
      ...emptyState<T>(), ...layout(pages), nextCursor: snapshot.nextCursor, loaded: true,
      endReason: snapshot.endReason, autoLoaded: snapshot.autoLoaded,
    });
  }

  const valid = (snapshot: FeedSnapshot | null | undefined): snapshot is FeedSnapshot =>
    !!snapshot && snapshot.version === 1 && snapshot.queryKey === (options.scope ?? options.queryKey) && snapshot.pages.length > 0;
  if (valid(options.snapshot)) applySnapshot(options.snapshot);
  else if (options.initialPage) apply("initial", 0, undefined, options.initialPage as CursorPage<T>);

  return {
    queryKey: options.queryKey,
    config: cfg as Readonly<typeof cfg>,
    subscribe(listener: () => void) { listeners.add(listener); return () => { listeners.delete(listener); }; },
    getState: () => state,
    hasMore,
    atCheckpoint,

    /** Swaps the loader callbacks without restarting (callers may pass fresh closures each render). */
    setLoaders(next: { loadPage: FeedLoadPage<T>; getKey: (item: T) => string }) { loaders = next; },
    /** Begins loading; safe to call again after `destroy()` (Strict Mode effect replay). */
    start() {
      if (started) return;
      started = true;
      if (!state.loaded) void run("initial", undefined, 0); else pump();
    },
    /** Aborts the request in flight and ignores any late response. */
    destroy() {
      started = false;
      generation++;
      controller?.abort();
      controller = null;
      if (timer) { clearTimeout(timer); timer = null; }
      wantMore = false;
      if (state.loading || state.loadingMore || state.refetching) set({ ...state, loading: false, loadingMore: false, refetching: false });
    },
    /** Request the next page (an auto-load, subject to the load budget). */
    loadMore() { wantMore = true; pump(); },
    /** The "Load more" tap at a checkpoint: allows another `pagesPerCheckpoint` auto-loads. */
    resume() {
      if (!state.loaded || state.error) return;
      set({ ...state, autoLoaded: 0 });
      if (!started || controller) { wantMore = true; return; }
      if (hasMore()) tryAppend(true);
    },
    /** Retries the failed initial load, append or refetch. */
    retry() {
      if (controller || !state.error || !started) return;
      const kind = state.errorKind;
      if (kind === "initial") void run("initial", undefined, 0);
      else if (kind === "append") void run("append", state.nextCursor as string, state.pages.length);
      else { set({ ...state, error: "", errorKind: null }); pump(); }
    },
    /** Tells the store which item indexes are on screen so evicted pages there are refetched. */
    setVisibleRange(start: number, end: number) {
      if (range && range.start === start && range.end === end) return;
      range = { start, end };
      pump();
    },

    getItem(index: number): T | undefined {
      const page = pageOf(index);
      return page < 0 ? undefined : state.pages[page].items?.[index - state.starts[page]];
    },
    getItemKey(index: number): string | undefined {
      const page = pageOf(index);
      return page < 0 ? undefined : state.pages[page].keys[index - state.starts[page]];
    },
    getItemPage: (index: number) => pageOf(index),
    /** Row height to use before an item is measured: the page's measured average, else the default. */
    estimateItemSize(index: number) {
      const page = pageOf(index);
      const height = page < 0 ? undefined : heights.get(page);
      return height !== undefined && state.pages[page].keys.length ? height / state.pages[page].keys.length : cfg.estimatedItemHeight;
    },
    getPageMeta(index: number): FeedPageMeta | undefined {
      const page = state.pages[index];
      return page && { index, cursor: page.cursor, start: state.starts[index], count: page.keys.length, resident: !!page.items, measuredHeight: heights.get(index) };
    },
    /** Records a page's measured total height; kept across eviction and in snapshots. */
    reportPageHeight(index: number, height: number) {
      if (Number.isFinite(height) && height > 0 && index >= 0 && index < state.pages.length) heights.set(index, height);
    },

    snapshot(): FeedSnapshot | null {
      if (!state.loaded || !state.pages.length || state.nextCursor === undefined) return null;
      return {
        version: 1, queryKey: options.scope ?? options.queryKey,
        pages: state.pages.map((page, index) => {
          const measuredHeight = heights.get(index);
          return { cursor: page.cursor ?? null, keys: [...page.keys], ...(measuredHeight === undefined ? {} : { measuredHeight }) };
        }),
        nextCursor: state.nextCursor, endReason: state.endReason, autoLoaded: state.autoLoaded,
      };
    },
    /** Applies a snapshot for this query; every page starts evicted and is refetched on demand. */
    restore(snapshot: FeedSnapshot | null | undefined) {
      if (!valid(snapshot)) return false;
      generation++;
      controller?.abort();
      controller = null;
      applySnapshot(snapshot);
      if (started) pump();
      return true;
    },
  };
}

export type FeedPageStore<T> = ReturnType<typeof createFeedPageStore<T>>;

/** React binding: one store per filter scope; changing `queryKey` aborts the old one. */
export function useFeedPages<T>({ queryKey, scope, loadPage, getKey, label, windowPages, pagesPerCheckpoint, minLoadIntervalMs, maxItems, estimatedItemHeight, snapshot, initialPage }: FeedPageStoreOptions<T>) {
  const [first] = useState({ loadPage, getKey, snapshot, initialPage, initialKey: queryKey });
  // The first page answers the key the feed mounted with, once: a feed that moves to another scope and
  // comes back reads again rather than showing a page that has aged.
  const [left, setLeft] = useState(false);
  if (!left && queryKey !== first.initialKey) setLeft(true);
  const seeded = left ? null : first.initialPage;
  const store = useMemo(() => createFeedPageStore<T>({
    queryKey, scope, label, windowPages, pagesPerCheckpoint, minLoadIntervalMs, maxItems, estimatedItemHeight,
    loadPage: first.loadPage, getKey: first.getKey, snapshot: first.snapshot, initialPage: seeded,
  }), [queryKey, scope, label, windowPages, pagesPerCheckpoint, minLoadIntervalMs, maxItems, estimatedItemHeight, first, seeded]);
  useEffect(() => { store.setLoaders({ loadPage, getKey }); }, [store, loadPage, getKey]);
  useEffect(() => { store.start(); return () => store.destroy(); }, [store]);
  const state = useSyncExternalStore(store.subscribe, store.getState, store.getState);
  const hasMore = store.hasMore();
  const checkpoint = store.atCheckpoint();
  return {
    store,
    key: store.queryKey,
    count: state.count,
    pageCount: state.pages.length,
    residentPages: state.pages.filter(page => page.items).length,
    loaded: state.loaded,
    loading: state.loading || (!state.loaded && !state.error),
    loadingMore: state.loadingMore,
    refetching: state.refetching,
    error: state.error,
    errorKind: state.errorKind,
    hasMore: hasMore && !checkpoint,
    atCheckpoint: checkpoint,
    ended: state.endReason,
    refineWithFilters: state.endReason === "ceiling",
    getItem: store.getItem,
    getItemKey: store.getItemKey,
    getItemPage: store.getItemPage,
    estimateItemSize: store.estimateItemSize,
    getPageMeta: store.getPageMeta,
    reportPageHeight: store.reportPageHeight,
    setVisibleRange: store.setVisibleRange,
    loadMore: store.loadMore,
    resume: store.resume,
    retry: store.retry,
    snapshot: store.snapshot,
    restore: store.restore,
  };
}
