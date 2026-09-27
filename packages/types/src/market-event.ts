import type { ChainId } from "./chains.ts";
import type { Venue } from "./venues.ts";

/** One observed market action. Not inferred from the live ask book. */
export type MarketEventKind =
  | "list"
  | "unlist"
  | "update-price"
  | "sale"
  | "bid"
  | "accept"
  | "reject"
  | "cancel";

export type MarketEvent = {
  id: string;
  kind: MarketEventKind;
  venue: Venue;
  chain?: ChainId;
  /** ISO-8601 block time. */
  at: string;
  policyId: string;
  unit?: string;
  name?: string;
  image?: string;
  amountLovelace?: string;
  previousAmountLovelace?: string;
  offerKind?: "asset" | "collection";
  txHash?: string;
  /** Ask UTxO id this list event belongs to. */
  listingId?: string;
  /** List events for these ask ids are continuations (price update or reject repost). */
  suppressListingIds?: string[];
};
