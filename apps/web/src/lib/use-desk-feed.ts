"use client";

import { useCallback, useMemo, useRef } from "react";
import { useFeedPages } from "./use-feed-pages";
import type { CursorPage } from "./feed-page";
import { DESK_PAGE_SIZE } from "./desk-page";

/** Offset-paged lists (collections, offers) carry the offset as the feed's opaque cursor. */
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
 * `infinite` lists read later pages either by the desk's keyset cursor (`fetchCursorPage`, the asset grid, #267)
 * or by offset-as-cursor (`fetchPage`); the first page reuses the server's `seed` once when the filters are
 * still the defaults. Lists without `infinite` are fully local and arrive as a single page, so one rendering
 * path serves both.
 */
export function useDeskFeed<T>({ infinite, queryKey, seedKey, seed, seedHasMore, seedNextCursor, local, localSignature, fetchPage, fetchCursorPage, select, getKey, label, estimatedItemHeight }: {
  infinite: boolean;
  queryKey: string;
  /** The query key the server seed answers. */
  seedKey: string;
  seed: T[];
  seedHasMore: boolean;
  /** The server page's cursor, for lists read with `fetchCursorPage`; without one the seed's length is the next offset. */
  seedNextCursor?: string | null;
  /** The complete list, for lists that are not paged. */
  local: T[];
  /** Identifies the content of `local` when its two ends do not (a list that changes in the middle). */
  localSignature?: string;
  /** An `infinite` list reads by offset with this, or by the server's opaque cursor with `fetchCursorPage`. */
  fetchPage?: (offset: number, limit: number, signal: AbortSignal) => Promise<{ items: T[]; hasMore: boolean }>;
  /** Reads the page after `cursor` (the first page for undefined); `nextCursor` is null at the end. */
  fetchCursorPage?: (cursor: string | undefined, limit: number, signal: AbortSignal) => Promise<CursorPage<T>>;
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
  const cursorPaged = fetchCursorPage !== undefined;
  // A server page without a cursor (a desk API that pages by offset) continues at its length.
  const seedCursor = !seedHasMore ? null : seedNextCursor ?? String(seed.length);
  const loadPage = useCallback(async (cursor: string | undefined, signal: AbortSignal): Promise<CursorPage<T>> => {
    if (!infinite || (!fetchPage && !fetchCursorPage)) return { items: local, nextCursor: null };
    const fresh = seededFor.current !== seedSig;
    seededFor.current = seedSig;
    if (fetchCursorPage) {
      // The server's cursor already accounts for any rows `select` drops.
      const page = fresh && cursor === undefined && queryKey === seedKey ? { items: seed, nextCursor: seedCursor } : await fetchCursorPage(cursor, DESK_PAGE_SIZE, signal);
      return { items: select ? select(page.items) : page.items, nextCursor: page.items.length > 0 ? page.nextCursor : null };
    }
    const offset = offsetFromCursor(cursor);
    const page = fresh && offset === 0 && queryKey === seedKey ? { items: seed, hasMore: seedHasMore } : await fetchPage!(offset, DESK_PAGE_SIZE, signal);
    // The cursor counts the rows the desk returned, including any `select` drops them.
    return { items: select ? select(page.items) : page.items, nextCursor: page.hasMore && page.items.length > 0 ? String(offset + page.items.length) : null };
  }, [infinite, local, fetchPage, fetchCursorPage, select, seedSig, seed, seedHasMore, seedCursor, queryKey, seedKey]);
  // The rows already in hand render on the server and on the first client pass: the server's page for the
  // default filters, or the whole local list. Anything else reads its first page on mount.
  const initialPage = useMemo<CursorPage<T> | null>(() => {
    if (!infinite) return local.length > 0 ? { items: local, nextCursor: null } : null;
    if (queryKey !== seedKey) return null;
    const items = select ? select(seed) : seed;
    const nextCursor = cursorPaged ? seedCursor : seedHasMore ? String(seed.length) : null;
    return seed.length > 0 ? { items, nextCursor } : null;
  // eslint-disable-next-line react-hooks/exhaustive-deps -- only the first render's page is used (see useFeedPages)
  }, []);
  // A saved position belongs to the query, not to the server read that seeded it.
  return useFeedPages({ queryKey: feedKey, scope: infinite ? queryKey : feedKey, loadPage, getKey, label, estimatedItemHeight, initialPage });
}
