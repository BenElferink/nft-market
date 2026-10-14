"use client";

import { useState } from "react";
import type { Listing, TxIntent } from "@aggro/types";
import { chainCurrencySymbol } from "@aggro/types";
import { listIntent } from "@aggro/tx";
import { ListingDesk } from "@/components/listing-desk";
import { TxConfirmDrawer } from "@/components/tx-confirm-drawer";
import { useWalletSession } from "@/components/wallet-session";
import { listingAccessForSession } from "@/lib/listing-access";
import { useListingSpent } from "@/lib/spent-listings";
import { parseAdaAmount } from "@/lib/sanitize";

function ListForm({ listing }: { listing: Listing }) {
  const [ada, setAda] = useState("");
  const [pending, setPending] = useState<TxIntent | null>(null);
  const parsed = parseAdaAmount(ada);
  const canPrice = "lovelace" in parsed;

  return (
    <div className="space-y-2" data-testid="asset-list">
      <p className="text-sm text-muted">This wallet holds the asset.</p>
      <label className="block text-xs text-muted">
        Price
        <span className="mt-1 flex items-center gap-2">
          <span>{chainCurrencySymbol(listing.chain)}</span>
          <input
            className="w-full rounded-xl border border-border bg-background/50 px-3 py-2 text-sm text-foreground"
            value={ada}
            aria-label="List price"
            onChange={(event) => setAda(event.target.value)}
            inputMode="decimal"
          />
        </span>
      </label>
      {"error" in parsed ? <p className="text-xs text-danger">{parsed.error}</p> : null}
      <button
        type="button"
        className="btn-primary px-5 py-2.5 text-sm"
        disabled={!canPrice}
        onClick={() => {
          if (!canPrice) return;
          setPending(
            listIntent([
              {
                name: listing.name,
                priceLovelace: parsed.lovelace.toString(),
                quantity: listing.asset.quantity,
                chain: listing.chain,
                unit: listing.asset.unit,
              },
            ]),
          );
        }}
      >
        List
      </button>
      <TxConfirmDrawer
        open={pending !== null}
        onClose={() => setPending(null)}
        intent={pending}
        confirmLabel="Confirm list"
      />
    </div>
  );
}

export function AssetMarketControls({
  listing,
  listed,
  buy,
  unlist,
  migrate,
  preferMigrate = false,
}: {
  listing: Listing;
  listed: boolean;
  buy?: TxIntent;
  unlist?: TxIntent;
  migrate?: TxIntent;
  preferMigrate?: boolean;
}) {
  const session = useWalletSession();
  const access = listingAccessForSession(listing, session);
  const spent = useListingSpent(listing.id);
  if (spent) return <p role="status" className="text-sm text-muted">Transaction submitted. Waiting for the market to update.</p>;
  if (access.canList) return <ListForm listing={listing} />;
  if (listed && buy && unlist) {
    return (
      <ListingDesk
        listing={listing}
        buy={buy}
        unlist={unlist}
        migrate={migrate}
        preferMigrate={preferMigrate}
      />
    );
  }
  return (
    <p className="text-sm text-muted" data-testid="asset-unlisted">
      Unlisted. Open offers stay live for the current owner.
    </p>
  );
}
