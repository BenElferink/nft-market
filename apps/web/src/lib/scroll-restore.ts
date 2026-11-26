import type { FeedSnapshot } from "./use-feed-pages";

/**
 * Back/Forward restoration for window feeds (archived NFT-451).
 *
 * A feed saves its page-store snapshot (cursors, item keys, measured heights)
 * and the window scroll offset to sessionStorage under a key made of the route
 * and its filters. The saved state is applied only when the page is reached by
 * history traversal and is cleared on any other (new) navigation.
 */

const PREFIX = "aggro:feed:";
const VERSION = 1;
/** A mount this soon after a popstate belongs to that history traversal. */
const TRAVERSAL_WINDOW_MS = 4000;

/** The first item in view when the state was saved: its key, the column count and its top relative to the viewport. */
export type FeedAnchor = { key: string; cols: number; offset: number };
export type SavedFeed = { version: 1; key: string; scrollY: number; anchor?: FeedAnchor; /** Row height used for rows that were never measured. */ rowEstimate?: number; snapshot: FeedSnapshot; savedAt: number };

let traversedAt = Number.NEGATIVE_INFINITY;
let checkedInitialLoad = false;
if (typeof window !== "undefined") {
  // In the capture phase: the router handles popstate first and may render (and mount the feed) inside its
  // own listener, before any bubbling listener added later has run.
  window.addEventListener("popstate", () => { traversedAt = Date.now(); }, true);
}

function storage(): Storage | null {
  try { return typeof window === "undefined" ? null : window.sessionStorage; } catch { return null; }
}

/**
 * True when the feed mounted because the user went Back/Forward: a client-side popstate shortly
 * before, or a document load of type back_forward / reload. The window is not consumed, because the
 * router may mount a page more than once (loading boundary, then page) for one traversal.
 */
export function consumeHistoryTraversal(): boolean {
  if (typeof window === "undefined") return false;
  if (Date.now() - traversedAt < TRAVERSAL_WINDOW_MS) return true;
  if (checkedInitialLoad) return false;
  checkedInitialLoad = true;
  const entry = performance.getEntriesByType?.("navigation")?.[0] as PerformanceNavigationTiming | undefined;
  const traversal = entry?.type === "back_forward" || entry?.type === "reload";
  if (traversal) traversedAt = Date.now();
  return traversal;
}

export function feedRestoreKey(pathname: string, filters: Record<string, string | undefined>): string {
  const query = Object.keys(filters).sort().filter(name => filters[name]).map(name => `${name}=${filters[name]}`).join("&");
  return `${pathname}?${query}`;
}

export function saveFeedState(key: string, snapshot: FeedSnapshot | null, scrollY: number, extra: { anchor?: FeedAnchor; rowEstimate?: number } = {}) {
  const store = storage();
  if (!store || !snapshot) return;
  const value: SavedFeed = { version: VERSION, key, scrollY: Math.max(0, Math.round(scrollY)), ...(extra.anchor ? { anchor: extra.anchor } : {}), ...(extra.rowEstimate ? { rowEstimate: extra.rowEstimate } : {}), snapshot, savedAt: Date.now() };
  try { store.setItem(PREFIX + key, JSON.stringify(value)); } catch { /* quota or private mode: restoration is best effort */ }
}

export function loadFeedState(key: string): SavedFeed | null {
  const store = storage();
  if (!store) return null;
  try {
    const raw = store.getItem(PREFIX + key);
    if (!raw) return null;
    const value = JSON.parse(raw) as SavedFeed;
    if (value.version !== VERSION || value.key !== key || !Number.isFinite(value.scrollY) || value.snapshot?.queryKey === undefined) return null;
    return value;
  } catch { return null; }
}

export function clearFeedState(key: string) {
  try { storage()?.removeItem(PREFIX + key); } catch { /* ignore */ }
}

/** Test hook: forget traversal bookkeeping. */
export function resetScrollRestoreForTests() {
  traversedAt = Number.NEGATIVE_INFINITY;
  checkedInitialLoad = false;
}
