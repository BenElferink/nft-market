"use client";

import { useCallback, useRef } from "react";
import { useFeedPages } from "./use-feed-pages";
import type { CursorPage } from "./use-cursor-results";
import { DESK_PAGE_SIZE } from "./desk-page";

/** The desk API pages by offset; the feed pages by an opaque cursor, so the offset travels as the cursor. */
export function offsetFromCursor(cursor: string | undefined): number {
  const offset = Number(cursor);
  return Number.isSafeInteger(offset) && offset > 0 ? offset : 0;
}

/**
 * A collection desk list (assets or offers) on the window feed (NFT-457).
 *
 * `infinite` lists read pages from the desk by offset-as-cursor; the first page reuses the server's
 * `seed` once when the filters are still the defaults. Lists without `infinite` are fully local and
 * arrive as a single page, so one rendering path serves both.
 */
export function useDeskFeed<T>({ infinite, queryKey, seedKey, seed, seedHasMore, local, fetchPage, select, getKey, label, estimatedItemHeight }: {
  infinite: boolean;
  queryKey: string;
  /** The query key the server seed answers. */
  seedKey: string;
  seed: T[];
  seedHasMore: boolean;
  /** The complete list, for lists that are not paged. */
  local: T[];
  fetchPage: (offset: number, limit: number, signal: AbortSignal) => Promise<{ items: T[]; hasMore: boolean }>;
  /** Drops rows that must not show; the cursor still advances over them. */
  select?: (items: T[]) => T[];
  getKey: (item: T) => string;
  label: string;
  estimatedItemHeight?: number;
}) {
  const edge = (item: T | undefined) => (item === undefined ? "" : getKey(item));
  // A new server read (for example after a desk Retry) is a new seed and starts a new feed.
  const seedSig = `${seed.length}:${edge(seed[0])}:${edge(seed[seed.length - 1])}:${seedHasMore}`;
  const feedKey = infinite ? `${queryKey}#${seedSig}` : `local:${queryKey}:${local.length}:${edge(local[0])}:${edge(local[local.length - 1])}`;
  // Each seed answers one first read; coming back to the default filters needs a fresh read.
  const seededFor = useRef<string | null>(null);
  const loadPage = useCallback(async (cursor: string | undefined, signal: AbortSignal): Promise<CursorPage<T>> => {
    if (!infinite) return { items: local, nextCursor: null };
    const offset = offsetFromCursor(cursor);
    const fresh = seededFor.current !== seedSig;
    seededFor.current = seedSig;
    const page = fresh && offset === 0 && queryKey === seedKey ? { items: seed, hasMore: seedHasMore } : await fetchPage(offset, DESK_PAGE_SIZE, signal);
    // The cursor counts the rows the desk returned, including any `select` drops them.
    return { items: select ? select(page.items) : page.items, nextCursor: page.hasMore && page.items.length > 0 ? String(offset + page.items.length) : null };
  }, [infinite, local, fetchPage, select, seedSig, seed, seedHasMore, queryKey, seedKey]);
  return useFeedPages({ queryKey: feedKey, loadPage, getKey, label, estimatedItemHeight });
}
