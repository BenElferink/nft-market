"use client";

import { defaultRangeExtractor, useWindowVirtualizer, type Range } from "@tanstack/react-virtual";
import { useCallback, useEffect, useId, useLayoutEffect, useRef, useState, type KeyboardEvent, type ReactNode } from "react";
import type { useFeedPages } from "@/lib/use-feed-pages";
import { clearFeedState, consumeHistoryTraversal, loadFeedState, saveFeedState, type FeedAnchor } from "@/lib/scroll-restore";

/**
 * Infinite list that scrolls with the page (archived NFT-451).
 *
 * Rows are virtualized against the window, so the list never owns a scroll box:
 * the wheel, End key and footer behave as on any other page. Pages come from
 * `useFeedPages`, whose budget (one request in flight, a minimum gap between
 * loads, a checkpoint every few pages) decides when more rows may load.
 */

type Feed<T> = ReturnType<typeof useFeedPages<T>>;

const COLUMNS = { grid: { min: 2, mid: 3, max: 4 }, list: { min: 1, mid: 1, max: 1 } } as const;
const ROW_ESTIMATE = { grid: 428, list: 96 } as const;
const OVERSCAN = 2;
const FOCUSABLE = 'a[href], button:not([disabled]), input:not([disabled]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])';

const useIsomorphicLayoutEffect = typeof window === "undefined" ? useEffect : useLayoutEffect;

function useColumnCount(variant: keyof typeof COLUMNS) {
  const { min, mid, max } = COLUMNS[variant];
  const [cols, setCols] = useState<number>(min);
  useIsomorphicLayoutEffect(() => {
    const update = () => {
      if (window.matchMedia("(min-width: 1024px)").matches) setCols(max);
      else if (window.matchMedia("(min-width: 640px)").matches) setCols(mid);
      else setCols(min);
    };
    update();
    window.addEventListener("resize", update);
    return () => window.removeEventListener("resize", update);
  }, [min, mid, max]);
  return cols;
}

/** The sticky header (--header-height, 4.25rem) plus the page's 0.75rem scroll padding. */
const HEADER_CLEARANCE = 80;
/** Rows of the first page in the server HTML and the first client pass (a plain grid; the window takes over once mounted). */
const FIRST_RENDER_ITEMS = { grid: 16, list: 12 } as const;
const PLAIN_GRID = { grid: "grid grid-cols-2 gap-3 sm:grid-cols-3 lg:grid-cols-4", list: "grid grid-cols-1 gap-3" } as const;

export function WindowFeed<T>({
  feed, renderItem, variant = "grid", label, noun = "activity", restoreKey, empty,
  estimateRowHeight = ROW_ESTIMATE[variant], testId = "window-feed", loadMoreTestId = "window-feed-load-more",
}: {
  feed: Feed<T>;
  renderItem: (item: T, index: number) => ReactNode;
  variant?: keyof typeof COLUMNS;
  /** Accessible name of the feed. */
  label: string;
  /** Lower-case plural used in status copy, e.g. "activity". */
  noun?: string;
  /** Route and filters; the saved scroll state is stored under it. */
  restoreKey: string;
  empty?: ReactNode;
  estimateRowHeight?: number;
  testId?: string;
  loadMoreTestId?: string;
}) {
  const endId = useId();
  const cols = useColumnCount(variant);
  const listRef = useRef<HTMLDivElement>(null);
  const feedRef = useRef(feed);
  useIsomorphicLayoutEffect(() => { feedRef.current = feed; });
  const rows = Math.ceil(feed.count / cols);
  const showList = feed.count > 0;
  // The server and the first client pass render the first rows as a plain, CSS-responsive grid: neither knows
  // the scroll offset or the viewport, so a virtual window could not match. The window takes over before paint.
  const [live, setLive] = useState(false);
  useIsomorphicLayoutEffect(() => { setLive(true); }, []);

  // The list's distance from the document top moves whenever content above it resizes.
  const [margin, setMargin] = useState(0);
  useIsomorphicLayoutEffect(() => {
    const list = listRef.current;
    if (!list) return;
    const measure = () => setMargin(previous => {
      const next = Math.round(list.getBoundingClientRect().top + window.scrollY);
      return next === previous ? previous : next;
    });
    measure();
    if (typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(measure);
    observer.observe(document.body);
    return () => observer.disconnect();
  }, [showList, live]);

  const rowHeights = useRef(new Map<number, number>());
  const layoutRef = useRef<{ rows: { index: number; start: number; size: number }[]; cols: number }>({ rows: [], cols });
  const seed = useRef<number | null>(null);
  const [seeded, setSeeded] = useState(0);
  const [focusedRow, setFocusedRow] = useState<number | null>(null);

  const rowKey = (row: number) => `${cols}:${feed.getItemKey(row * cols) ?? `row-${row}`}`;
  // Real height of every row measured so far. The virtualizer stores a height only when it differs from the one it
  // already holds, so a row exactly as tall as the estimate stays unstored; once the estimate changes (a page
  // average, a new seed) its slot would change while the row did not, and rows would overlap or leave gaps with
  // no resize to correct them. A measured row is therefore its own estimate.
  const measuredRows = useRef(new Map<string, number>());
  const estimateRow = (row: number) => {
    const known = measuredRows.current.get(rowKey(row));
    if (known !== undefined) return known;
    const meta = feed.getPageMeta(feed.getItemPage(row * cols));
    if (meta?.measuredHeight && meta.count) return Math.max(48, (meta.measuredHeight / meta.count) * cols);
    return seed.current ?? estimateRowHeight;
  };

  const virtualizer = useWindowVirtualizer({
    count: rows,
    overscan: OVERSCAN,
    scrollMargin: margin,
    scrollPaddingStart: HEADER_CLEARANCE,
    estimateSize: estimateRow,
    getItemKey: rowKey,
    initialRect: { width: 1280, height: 800 },
    rangeExtractor: (range: Range) => {
      const base = defaultRangeExtractor(range);
      if (focusedRow === null || focusedRow >= rows || base.includes(focusedRow)) return base;
      return [...base, focusedRow].sort((a, b) => a - b);
    },
    measureElement: (element, entry) => {
      const box = entry?.borderBoxSize?.[0]?.blockSize ?? element.getBoundingClientRect().height;
      const height = Math.round(box);
      const index = Number(element.getAttribute("data-index"));
      // A hidden or detached row measures zero: keep what is known about it.
      if (height <= 0) return estimateRow(index);
      if (element.getAttribute("data-resident") === "1") {
        measuredRows.current.set(rowKey(index), height);
        rowHeights.current.set(index, height);
        if (seed.current === null) { seed.current = height; seededAtCols.current = cols; setSeeded(version => version + 1); }
      }
      return height;
    },
  });

  // A row measured at another column count says nothing about this one: the estimate is taken again.
  // (Rows rendered by the server are measured at the narrowest layout before the real one is known.)
  // Only an estimate taken from a measured row can go stale this way; one restored from a saved layout is kept.
  const seededAtCols = useRef<number | null>(null);
  useIsomorphicLayoutEffect(() => {
    if (seededAtCols.current === null || seededAtCols.current === cols) return;
    seededAtCols.current = null;
    seed.current = null;
  }, [cols]);

  // Re-measure once the first real row seeds the estimate, and after a column change.
  useIsomorphicLayoutEffect(() => {
    rowHeights.current.clear();
    virtualizer.measure();
    // measure() empties the size cache but leaves the measured rows as they were until the next read, and
    // measureElement skips its own read while the page is scrolling. A row that has not changed since would then
    // look unchanged, never be stored again, and fall back to its estimate for good (a resize observer reports
    // only a change), so rows overlap or leave gaps. Reading the items rebuilds them from the estimate first, and
    // each mounted row's height is then stored against it directly.
    virtualizer.getVirtualItems();
    for (const node of listRef.current?.querySelectorAll<HTMLElement>("[data-index]") ?? []) {
      virtualizer.measureElement(node);
      virtualizer.resizeItem(Number(node.getAttribute("data-index")), virtualizer.options.measureElement(node, undefined, virtualizer));
    }
  }, [cols, seeded, feed.key, virtualizer]);

  const virtualRows = virtualizer.getVirtualItems();
  const firstRow = virtualRows[0]?.index ?? -1;
  const lastRow = virtualRows.at(-1)?.index ?? -1;
  const lastVisible = virtualRows.reduce((last, row) => (row.start < (typeof window === "undefined" ? 0 : window.scrollY + window.innerHeight) ? row.index : last), -1);

  useIsomorphicLayoutEffect(() => { layoutRef.current = { rows: virtualRows, cols }; });

  // Drive page loading: refetch evicted pages in view, and ask for more near the end.
  useEffect(() => {
    if (!live || firstRow < 0) return;
    const current = feedRef.current;
    current.setVisibleRange(firstRow * cols, Math.min(current.count - 1, (lastRow + 1) * cols - 1));
    if (lastVisible >= rows - 2 || lastRow >= rows - 1) current.loadMore();
  }, [live, firstRow, lastRow, lastVisible, rows, cols, feed.count, feed.loadingMore, feed.refetching, feed.error]);

  // ---- Back/Forward restoration -------------------------------------------------
  // `count` is how many items the restored list holds: a feed that starts on the server's page is already
  // loaded when the saved list replaces it, so the position waits for the full length (in items, which
  // do not depend on the column count).
  const pendingScroll = useRef<{ y: number; anchor?: FeedAnchor; count: number } | null>(null);
  // Bumped when a position is waiting, so the scroll effect looks again even if nothing it reads has changed.
  const [pendingTick, setPendingTick] = useState(0);
  const attempted = useRef(new Set<string>());
  // The anchor last read from the mounted rows, or the restored one until the reader has scrolled.
  const lastAnchor = useRef<FeedAnchor | undefined>(undefined);
  // Until this mount has decided what to restore, the saved state is not its to overwrite: a page the router
  // mounts and replaces at once (a loading boundary, then the page) must leave it for the one that stays.
  const settled = useRef(false);
  const lastScrollY = useRef(0);
  useIsomorphicLayoutEffect(() => {
    // Tried once per key: a wallet that settles after mount changes the chain filter, and with it the
    // key, while the traversal window is still open, so the new key gets its own attempt.
    // A list that settles after mount (a wallet's holdings) gets a new feed key; each pair is tried once.
    const attempt = `${restoreKey}\u0000${feedRef.current.key}`;
    if (attempted.current.has(attempt)) return;
    const apply = (traversal: boolean) => {
      attempted.current.add(attempt);
      settled.current = true;
      const saved = traversal ? loadFeedState(restoreKey) : null;
      if (!traversal) clearFeedState(restoreKey);
      if (!saved) return;
      // Set before restoring: the restored list can render, and run the scroll effect, inside `restore`.
      pendingScroll.current = { y: saved.scrollY, anchor: saved.anchor, count: saved.snapshot.pages.reduce((total, page) => total + page.keys.length, 0) };
      if (!feedRef.current.restore(saved.snapshot)) { pendingScroll.current = null; return; }
      // Rows above the anchor are estimates: reuse the estimate the saved layout used.
      if (saved.rowEstimate) seed.current = saved.rowEstimate;
      lastScrollY.current = saved.scrollY;
      lastAnchor.current = saved.anchor;
      setPendingTick(tick => tick + 1);
    };
    if (consumeHistoryTraversal()) { apply(true); return; }
    // The router can mount the page inside its own popstate handler, before anything that listens after it
    // has heard of the traversal. Once the event has been delivered the answer is settled.
    const settle = setTimeout(() => apply(consumeHistoryTraversal()), 0);
    return () => clearTimeout(settle);
  }, [restoreKey, feed.key]);
  // The feed positions the page itself; the browser's own restoration would compete with it.
  useEffect(() => {
    if ("scrollRestoration" in history) history.scrollRestoration = "manual";
    return () => { if ("scrollRestoration" in history) history.scrollRestoration = "auto"; };
  }, []);
  useIsomorphicLayoutEffect(() => {
    const target = pendingScroll.current;
    if (!live || target === null || rows === 0 || feed.count < target.count) return;
    pendingScroll.current = null;
    let y = target.y;
    // Row heights above the anchor are estimates until visited, so align the item that was in view
    // rather than trusting the absolute offset.
    const { anchor } = target;
    const list = listRef.current;
    if (anchor && anchor.cols === cols && list) {
      let index = -1;
      for (let i = 0; i < feed.count; i++) if (feed.getItemKey(i) === anchor.key) { index = i; break; }
      const row = virtualizer.measurementsCache[Math.floor(index / cols)];
      if (index >= 0 && row) {
        const listTop = list.getBoundingClientRect().top + window.scrollY;
        y = Math.max(0, listTop + (row.start - virtualizer.options.scrollMargin) - anchor.offset);
      }
    }
    window.scrollTo(0, y);
  }, [live, rows, margin, feed.count, cols, pendingTick]);

  const flushHeights = useCallback(() => {
    const current = feedRef.current;
    for (let page = 0; page < current.pageCount; page++) {
      const meta = current.getPageMeta(page);
      if (!meta || meta.count === 0 || meta.start % cols !== 0) continue;
      const first = meta.start / cols;
      const last = Math.floor((meta.start + meta.count - 1) / cols);
      // A row that was never mounted is laid out at the page's recorded average, else the row estimate, so
      // a page the reader passed through quickly still comes back with the height it had.
      const fallback = meta.measuredHeight ? (meta.measuredHeight / meta.count) * cols : seed.current ?? estimateRowHeight;
      let total = 0, measured = 0;
      for (let row = first; row <= last; row++) {
        const height = rowHeights.current.get(row);
        if (height !== undefined) measured++;
        total += height ?? fallback;
      }
      if (measured > 0) current.reportPageHeight(page, Math.round(total));
    }
  }, [cols, estimateRowHeight]);
  useEffect(() => {
    let timer: ReturnType<typeof setTimeout> | undefined;
    // The anchor is read from the mounted rows, which describe the page only where the window is: when the
    // router has already scrolled to the top by the time the feed unmounts, the last anchor read stands.
    const persist = (y: number) => {
      if (!settled.current) return;
      flushHeights();
      if (Math.abs(window.scrollY - y) <= 2) {
        const { rows: mountedRows, cols: savedCols } = layoutRef.current;
        const visible = mountedRows.find(row => row.start + row.size > y + HEADER_CLEARANCE);
        const key = visible ? feedRef.current.getItemKey(visible.index * savedCols) : undefined;
        lastAnchor.current = visible && key ? { key, cols: savedCols, offset: visible.start - y } : undefined;
      }
      saveFeedState(restoreKey, feedRef.current.snapshot(), y, { anchor: lastAnchor.current, rowEstimate: seed.current ?? undefined });
    };
    const onScroll = () => {
      clearTimeout(timer);
      timer = setTimeout(() => { lastScrollY.current = window.scrollY; persist(lastScrollY.current); }, 150);
    };
    const onHide = () => persist(window.scrollY);
    window.addEventListener("scroll", onScroll, { passive: true });
    window.addEventListener("pagehide", onHide);
    return () => {
      clearTimeout(timer);
      window.removeEventListener("scroll", onScroll);
      window.removeEventListener("pagehide", onHide);
      persist(lastScrollY.current);
    };
  }, [restoreKey, flushHeights]);

  // ---- Keyboard: Tab walks into rows that are not mounted yet ----------------------
  const [pendingFocus, setPendingFocus] = useState<{ row: number; edge: "first" | "last" } | null>(null);
  useEffect(() => {
    if (!pendingFocus) return;
    const row = listRef.current?.querySelector<HTMLElement>(`[data-index="${pendingFocus.row}"]`);
    const targets = row ? Array.from(row.querySelectorAll<HTMLElement>(FOCUSABLE)) : [];
    if (targets.length) {
      targets[pendingFocus.edge === "first" ? 0 : targets.length - 1].focus();
      setPendingFocus(null);
      return;
    }
    const timer = setTimeout(() => setPendingFocus(null), 3000);
    return () => clearTimeout(timer);
  }, [pendingFocus, firstRow, lastRow, feed.residentPages]);

  function onKeyDown(event: KeyboardEvent<HTMLDivElement>) {
    if (event.key !== "Tab" || event.altKey || event.ctrlKey || event.metaKey) return;
    const target = event.target as HTMLElement;
    const row = target.closest<HTMLElement>("[data-index]");
    if (!row) return;
    const index = Number(row.getAttribute("data-index"));
    const targets = Array.from(row.querySelectorAll<HTMLElement>(FOCUSABLE));
    const forward = !event.shiftKey;
    const edge = forward ? targets.at(-1) : targets[0];
    const neighbour = forward ? index + 1 : index - 1;
    if (target !== edge || neighbour < 0 || neighbour >= rows) return;
    if (listRef.current?.querySelector(`[data-index="${neighbour}"]`)) return;
    event.preventDefault();
    virtualizer.scrollToIndex(neighbour, { align: forward ? "end" : "start" });
    setPendingFocus({ row: neighbour, edge: forward ? "first" : "last" });
  }

  const cells = (row: number) => Array.from({ length: Math.min(cols, feed.count - row * cols) }, (_, i) => row * cols + i);
  const placeholder = <div aria-hidden="true" className="h-full min-h-40 animate-pulse rounded-2xl bg-muted/20 motion-reduce:animate-none" />;
  const skeletonCard = <div className="aspect-[3/4] animate-pulse rounded-2xl bg-muted/20 motion-reduce:animate-none" />;
  const gridCols = { gridTemplateColumns: `repeat(${cols}, minmax(0, 1fr))` };
  const mounted = !live ? 0 : virtualRows.reduce((total, row) => total + cells(row.index).filter(i => feed.getItem(i) !== undefined).length, 0);
  const empties = feed.loaded && feed.count === 0 && !feed.error;

  return <div data-testid={testId} data-total={feed.count} data-mounted={mounted} data-resident-pages={feed.residentPages} data-page-count={feed.pageCount}>
    {showList ? <a href={`#${endId}`} className="skip-link" onClick={event => {
      event.preventDefault();
      const end = document.getElementById(endId);
      end?.focus();
      end?.scrollIntoView({ block: "start" });
    }}>Skip past list</a> : null}
    {!feed.loaded && feed.loading ? <div role="status" aria-label={`Loading ${noun}`} className={variant === "grid" ? "grid grid-cols-2 gap-3 sm:grid-cols-3 lg:grid-cols-4" : "space-y-3"}>
      {Array.from({ length: variant === "grid" ? 12 : 6 }, (_, index) => <div key={index}>{skeletonCard}</div>)}
      <span className="sr-only">Loading {noun}…</span>
    </div> : null}
    {showList ? <div
      ref={listRef}
      role="feed"
      aria-label={label}
      aria-busy={feed.loadingMore || feed.refetching}
      data-testid={`${testId}-list`}
      className="relative w-full [overflow-anchor:none]"
      style={live ? { height: virtualizer.getTotalSize() } : undefined}
      onKeyDown={onKeyDown}
      onFocusCapture={event => {
        const row = (event.target as HTMLElement).closest("[data-index]");
        setFocusedRow(row ? Number(row.getAttribute("data-index")) : null);
      }}
      onBlurCapture={event => {
        if (!listRef.current?.contains(event.relatedTarget as Node | null)) setFocusedRow(null);
      }}
    >
      {!live ? <div className={PLAIN_GRID[variant]}>
        {Array.from({ length: Math.min(feed.count, FIRST_RENDER_ITEMS[variant]) }, (_, i) => {
          const item = feed.getItem(i);
          return <div key={feed.getItemKey(i) ?? i} role={item === undefined ? undefined : "article"} aria-posinset={item === undefined ? undefined : i + 1} aria-setsize={item === undefined ? undefined : -1} className="min-w-0">
            {item === undefined ? placeholder : renderItem(item, i)}
          </div>;
        })}
      </div> : virtualRows.map(row => {
        const indexes = cells(row.index);
        const resident = indexes.every(i => feed.getItem(i) !== undefined);
        return <div
          key={row.key}
          data-index={row.index}
          data-resident={resident ? "1" : "0"}
          ref={virtualizer.measureElement}
          className="absolute top-0 left-0 grid w-full gap-3 pb-3"
          style={{ ...gridCols, transform: `translateY(${row.start - margin}px)`, ...(resident ? {} : { height: row.size }) }}
        >
          {indexes.map(i => {
            const item = feed.getItem(i);
            return <div key={feed.getItemKey(i) ?? i} role={item === undefined ? undefined : "article"} aria-posinset={item === undefined ? undefined : i + 1} aria-setsize={item === undefined ? undefined : -1} className="min-w-0">
              {item === undefined ? placeholder : renderItem(item, i)}
            </div>;
          })}
        </div>;
      })}
    </div> : null}
    {feed.loadingMore ? <div role="status" aria-label={`Loading more ${noun}`} className="mt-3 grid gap-3" style={gridCols}>
      {Array.from({ length: cols }, (_, index) => <div key={index}>{skeletonCard}</div>)}
    </div> : null}
    {empties ? (empty ?? <p className="text-sm text-muted">No {noun} to show.</p>) : null}
    <div id={endId} tabIndex={-1} className="mt-4 space-y-3 outline-none">
      {feed.error ? <div role="alert" className="flex flex-wrap items-center gap-3 text-sm text-danger"><p>{feed.error}</p><button type="button" className="btn-ghost px-3 py-2" onClick={feed.retry}>Retry</button></div> : null}
      {feed.loaded && feed.atCheckpoint && !feed.error ? <div className="flex flex-col items-center gap-2">
        <button type="button" data-testid={loadMoreTestId} className="btn-ghost px-4 py-2" disabled={feed.loadingMore} onClick={feed.resume}>{feed.loadingMore ? `Loading ${noun}…` : `Load more ${noun}`}</button>
      </div> : null}
      {feed.loaded && feed.ended === "exhausted" && feed.count > 0 ? <p role="status" className="text-center text-xs text-muted">You’ve reached the end of recorded {noun}.</p> : null}
      {feed.refineWithFilters ? <p role="status" className="text-center text-xs text-muted">Showing the latest {feed.count.toLocaleString("en-US")} {noun}. Narrow the filters to see others.</p> : null}
    </div>
  </div>;
}
