import { cache } from "react";
import { loadCollectionActivity, loadCollectionDesk } from "./catalog-loaders";
import type { ChainId } from "@aggro/types";

export const COLLECTION_PAGE_SIZE = 50;

/** One bounded cache entry serves the route and its metadata. */
export const loadCollectionPage = cache(async (policy: string, chain: ChainId) => {
  const [desk, events] = await Promise.all([
    loadCollectionDesk(policy, chain, { view: "all", sort: "price", dir: "asc", limit: COLLECTION_PAGE_SIZE }),
    loadCollectionActivity(policy, chain),
  ]);
  return {
    ...desk,
    hasMore: desk.hasMore,
    listings: desk.listings,
    offers: desk.offers,
    events,
  };
});
