"use client";

import { Tag } from "lucide-react";
import { useId, useState, type ReactNode } from "react";
import type { Listing, TxIntent } from "@aggro/types";
import { CHAIN_LABEL, VENUE_LABEL, chainCurrencySymbol } from "@aggro/types";
import { listIntent } from "@aggro/tx";
import { ListingDesk } from "@/components/listing-desk";
import { TxConfirmDrawer } from "@/components/tx-confirm-drawer";
import { StagedMigrationControl } from "@/components/staged-migration-control";
import { useWalletSession } from "@/components/wallet-session";
import { listingAccessForSession } from "@/lib/listing-access";
import { useListingSpent } from "@/lib/spent-listings";
import { parseAdaAmount } from "@/lib/sanitize";

function ListForm({ listing }: { listing: Listing }) {
  const [ada, setAda] = useState("");
  const [touched, setTouched] = useState(false);
  const amountHelpId = useId();
  const [pending, setPending] = useState<TxIntent | null>(null);
  const parsed = parseAdaAmount(ada);
  const amountError = touched && "error" in parsed ? parsed.error : null;
  const canPrice = "lovelace" in parsed;

  return (
    <div className="space-y-2" data-testid="asset-list">
      <p className="text-sm text-muted">This wallet holds the asset.</p>
      <label className="block text-xs text-muted">
        Price
        <span className="mt-1 flex items-center gap-2">
          <span>{chainCurrencySymbol(listing.chain)}</span>
          <input
            className="min-h-11 w-full rounded-xl border border-border bg-background px-3 py-2 text-sm text-foreground"
            value={ada}
            aria-label="List price"
            onChange={(event) => { setAda(event.target.value); setTouched(true); }}
            onBlur={() => setTouched(true)}
            aria-invalid={amountError ? true : undefined}
            aria-describedby={amountError || !touched ? amountHelpId : undefined}
            inputMode="decimal"
          />
        </span>
      </label>
      {amountError ? <p id={amountHelpId} role="alert" className="text-xs text-danger">{amountError}</p> : !touched ? <p id={amountHelpId} className="text-xs text-muted">Choose a list price to review pricing and fees.</p> : null}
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
        <Tag className="size-4 shrink-0" aria-hidden="true" />List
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
  const [stagedActive, setStagedActive] = useState(false);
  const access = listingAccessForSession(listing, session);
  const spent = useListingSpent(listing.id);
  let controls: ReactNode;
  if (spent) {
    controls = <p role="status" className="text-sm text-muted">Transaction submitted. Waiting for the market to update.</p>;
  } else if (access.canList && !stagedActive) {
    controls = <ListForm listing={listing} />;
  } else if (listed && (buy || unlist || migrate)) {
    controls = (
      <ListingDesk
        listing={listing}
        buy={buy}
        unlist={unlist}
        migrate={migrate}
        preferMigrate={preferMigrate}
      />
    );
  } else if (listed) {
    controls = (
      <p role="status" className="max-w-sm text-sm leading-relaxed text-muted" data-testid="asset-venue-unavailable">
        Listed on {VENUE_LABEL[listing.venue]}. {access.buyDisabledReason ?? (access.reason === "soon"
          ? `${CHAIN_LABEL[access.chain]} trading is coming soon.`
          : "Trading controls are currently unavailable. Refresh the listing to try again.")}
      </p>
    );
  } else {
    controls = (
      <p className="text-sm text-muted" data-testid="asset-unlisted">
        Unlisted. Open offers stay live for the current owner.
      </p>
    );
  }
  return (
    <div className="space-y-3">
      <StagedMigrationControl listing={listing} preferMigrate={preferMigrate} onActiveChange={setStagedActive} />
      {controls}
    </div>
  );
}
