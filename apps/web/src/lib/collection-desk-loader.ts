import { cache } from "react";
import { loadCollectionActivity, loadCollectionDesk } from "./catalog-loaders";
import type { ChainId } from "@aggro/types";

export const COLLECTION_PAGE_SIZE = 50;
export function collectionPageNumber(value: string | string[] | undefined): number {
  const raw = Array.isArray(value) ? value[0] : value;
  return raw && /^\d+$/.test(raw) ? Math.min(10_000, Math.max(1, Number(raw))) : 1;
}

/** One bounded cache entry serves the route and its metadata. */
export const loadCollectionPage = cache(async (policy: string, chain: ChainId, page: number) => {
  const [desk, events] = await Promise.all([
    loadCollectionDesk(policy, chain, { limit: COLLECTION_PAGE_SIZE, offset: (page - 1) * COLLECTION_PAGE_SIZE }),
    page === 1 ? loadCollectionActivity(policy, chain) : Promise.resolve([]),
  ]);
  return {
    ...desk,
    hasMore: desk.hasMore,
    listings: desk.listings,
    offers: desk.offers,
    events,
  };
});
