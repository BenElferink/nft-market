import type { ChainId, Venue } from "@aggro/types";

export const ACTIVITY_PAGE_SIZE = 48;

/** The homepage activity feed's key for a chain and venue; the server seeds the one it read. */
export const activityQueryKey = (chain: ChainId | undefined, venue: Venue | undefined) => `${chain || "all"}:${venue || "all"}`;
