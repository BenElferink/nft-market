"use client";

import { useCallback, useMemo, useRef } from "react";
import { useFeedPages } from "./use-feed-pages";
import type { CursorPage } from "./feed-page";
import { DESK_PAGE_SIZE } from "./desk-page";

/** The desk API pages by offset; the feed pages by an opaque cursor, so the offset travels as the cursor. */
export function offsetFromCursor(cursor: string | undefined): number {
  const offset = Number(cursor);
  return Number.isSafeInteger(offset) && offset > 0 ? offset : 0;
}

/** A short stable digest of a long signature (FNV-1a), so a feed key stays small however long the list is. */
export function feedSignature(text: string): string {
  let hash = 0x811c9dc5;
  for (let index = 0; index < text.length; index++) hash = Math.imul(hash ^ text.charCodeAt(index), 0x01000193) >>> 0;
  return `${text.length.toString(36)}-${hash.toString(36)}`;
}

/** Resolves a row to the latest copy of it by key: a refreshed list under an unchanged feed key must not leave stale rows on screen. */
export function latestByKey<T>(rows: readonly T[], getKey: (item: T) => string): (item: T) => T {
  const latest = new Map(rows.map(row => [getKey(row), row] as const));
  return item => latest.get(getKey(item)) ?? item;
}

/**
 * A desk list (assets, offers, collections, a wallet's holdings or favorites) on the window feed (archived NFT-457, archived NFT-456).
 *
 * `infinite` lists read pages from the desk by offset-as-cursor; the first page reuses the server's
 * `seed` once when the filters are still the defaults. Lists without `infinite` are fully local and
 * arrive as a single page, so one rendering path serves both.
 */
export function useDeskFeed<T>({ infinite, queryKey, seedKey, seed, seedHasMore, local, localSignature, fetchPage, select, getKey, label, estimatedItemHeight }: {
  infinite: boolean;
  queryKey: string;
  /** The query key the server seed answers. */
  seedKey: string;
  seed: T[];
  seedHasMore: boolean;
  /** The complete list, for lists that are not paged. */
  local: T[];
  /** Identifies the content of `local` when its two ends do not (a list that changes in the middle). */
  localSignature?: string;
  /** Required for `infinite` lists. */
  fetchPage?: (offset: number, limit: number, signal: AbortSignal) => Promise<{ items: T[]; hasMore: boolean }>;
  /** Drops rows that must not show; the cursor still advances over them. */
  select?: (items: T[]) => T[];
  getKey: (item: T) => string;
  label: string;
  estimatedItemHeight?: number;
}) {
  const edge = (item: T | undefined) => (item === undefined ? "" : getKey(item));
  // A new server read (for example after a desk Retry) is a new seed and starts a new feed.
  const seedSig = `${seed.length}:${edge(seed[0])}:${edge(seed[seed.length - 1])}:${seedHasMore}`;
  // Only the default list is answered by the seed, so only it restarts with a new server read; a filtered list
  // keeps its key (and its restorable position) when the server's first page changes.
  const feedKey = infinite ? (queryKey === seedKey ? `${queryKey}#${seedSig}` : queryKey) : `local:${queryKey}:${local.length}:${localSignature === undefined ? `${edge(local[0])}:${edge(local[local.length - 1])}` : feedSignature(localSignature)}`;
  // Each seed answers one first read; coming back to the default filters needs a fresh read.
  // A feed that mounted on the server's page has used it already.
  const seededFor = useRef<string | null>(infinite && queryKey === seedKey && seed.length > 0 ? seedSig : null);
  const loadPage = useCallback(async (cursor: string | undefined, signal: AbortSignal): Promise<CursorPage<T>> => {
    if (!infinite || !fetchPage) return { items: local, nextCursor: null };
    const offset = offsetFromCursor(cursor);
    const fresh = seededFor.current !== seedSig;
    seededFor.current = seedSig;
    const page = fresh && offset === 0 && queryKey === seedKey ? { items: seed, hasMore: seedHasMore } : await fetchPage(offset, DESK_PAGE_SIZE, signal);
    // The cursor counts the rows the desk returned, including any `select` drops them.
    return { items: select ? select(page.items) : page.items, nextCursor: page.hasMore && page.items.length > 0 ? String(offset + page.items.length) : null };
  }, [infinite, local, fetchPage, select, seedSig, seed, seedHasMore, queryKey, seedKey]);
  // The rows already in hand render on the server and on the first client pass: the server's page for the
  // default filters, or the whole local list. Anything else reads its first page on mount.
  const initialPage = useMemo<CursorPage<T> | null>(() => {
    if (!infinite) return local.length > 0 ? { items: local, nextCursor: null } : null;
    if (queryKey !== seedKey) return null;
    const items = select ? select(seed) : seed;
    return seed.length > 0 ? { items, nextCursor: seedHasMore ? String(seed.length) : null } : null;
  // eslint-disable-next-line react-hooks/exhaustive-deps -- only the first render's page is used (see useFeedPages)
  }, []);
  // A saved position belongs to the query, not to the server read that seeded it.
  return useFeedPages({ queryKey: feedKey, scope: infinite ? queryKey : feedKey, loadPage, getKey, label, estimatedItemHeight, initialPage });
}
