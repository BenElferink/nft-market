export type { ActivityEvent, RankedCollection } from "@aggro/api";

/** Latest-mint image reference with the catalogue unit that serves it. */
export type LatestMint = { image: string; unit?: string };
export type { MarketEventKind as ActivityKind } from "@aggro/types";
export type SaleRangeDays = 1 | 7 | 30;
