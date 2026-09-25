import type { ChainId, CollectionRecord, Venue } from "@aggro/types";

export type ActivityKind = "list" | "bid" | "sale";

export type ActivityEvent = {
  id: string;
  label: string;
  venue: Venue;
  chain?: ChainId;
  href?: string;
  ago: string;
  at: number;
  kind: ActivityKind;
  policyId?: string;
  image?: string;
  unit?: string;
};

export type SaleRangeDays = 1 | 7 | 30;

export type RankedCollection = {
  collection: CollectionRecord;
  salesCount: number;
  volumeLovelace: string;
};
