"use client";

import type { Listing, TxIntent } from "@aggro/types";
import { ListingActions } from "@/components/listing-actions";

export function ListingDesk({
  listing,
  buy,
  unlist,
  migrate,
  preferMigrate = false,
}: {
  listing: Listing;
  buy?: TxIntent;
  unlist?: TxIntent;
  migrate?: TxIntent;
  preferMigrate?: boolean;
}) {
  return (
    <ListingActions
      listing={listing}
      buy={buy}
      unlist={unlist}
      migrate={migrate}
      preferMigrate={preferMigrate}
    />
  );
}
