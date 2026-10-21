"use client";

import { ShoppingBag, PackageMinus, ArrowRightLeft, Wallet } from "lucide-react";

import { useState } from "react";
import type { Listing, TxIntent } from "@aggro/types";
import { CHAIN_LABEL, isChainLive } from "@aggro/types";
import { chainConnectHint, listingAccessForSession, migrateHint } from "@/lib/listing-access";
import { AddToCart } from "@/lib/cart";
import { useWalletSession } from "@/components/wallet-session";
import { TxConfirmDrawer } from "@/components/tx-confirm-drawer";

type ListingAction = "buy" | "unlist" | "migrate";

export function ListingActions({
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
  const session = useWalletSession();
  const [action, setAction] = useState<ListingAction | null>(null);
  const access = listingAccessForSession(listing, session);
  const connect = () => {
    if (!isChainLive(access.chain)) return;
    session.openConnect({ chain: access.chain });
  };
  const intent =
    action === "unlist" ? unlist : action === "migrate" ? migrate : buy;
  const confirmLabel =
    action === "unlist" ? "Confirm unlist" : action === "migrate" ? "Confirm migrate" : "Confirm buy";

  const drawer = (
    <TxConfirmDrawer
      open={action !== null && intent !== undefined}
      onClose={() => setAction(null)}
      intent={intent ?? null}
      confirmLabel={confirmLabel}
    />
  );

  if (access.reason === "soon" || !isChainLive(access.chain)) {
    return (
      <div className="space-y-2" data-testid="listing-actions">
        <button type="button" className="btn-primary px-5 py-2.5 text-sm" disabled>
          {CHAIN_LABEL[access.chain]} soon
        </button>
        <p className="text-xs text-muted">{chainConnectHint(access.chain)}</p>
      </div>
    );
  }

  if (access.reason === "wrong-chain") {
    return (
      <div className="space-y-2" data-testid="listing-actions">
        <button type="button" className="btn-primary px-5 py-2.5 text-sm" onClick={connect}>
          <Wallet className="size-4 shrink-0" aria-hidden="true" />Connect {CHAIN_LABEL[access.chain]} wallet
        </button>
        <p className="text-xs text-muted">{chainConnectHint(access.chain)}</p>
      </div>
    );
  }

  if (access.isSeller) {
    return (
      <div className="flex flex-wrap gap-2" data-testid="listing-actions">
        {access.canUnlist && unlist ? (
          <button type="button" className="btn-primary px-5 py-2.5 text-sm" onClick={() => setAction("unlist")}>
            <PackageMinus className="size-4 shrink-0" aria-hidden="true" />Unlist
          </button>
        ) : null}
        {access.canMigrate && migrate ? (
          <button
            type="button"
            className={preferMigrate ? "btn-primary px-4 py-2 text-sm" : "btn-ghost px-4 py-2 text-sm"}
            onClick={() => setAction("migrate")}
            title={migrateHint(listing.venue)}
          >
            <ArrowRightLeft className="size-4 shrink-0" aria-hidden="true" />Migrate to Aggro
          </button>
        ) : null}
        {drawer}
      </div>
    );
  }

  return (
    <div className="flex flex-wrap gap-2" data-testid="listing-actions">
      <button
        type="button"
        className="btn-primary px-5 py-2.5 text-sm"
        onClick={() => setAction("buy")}
        disabled={!access.canBuy || !buy}
        title={access.buyDisabledReason}
      >
        <ShoppingBag className="size-4 shrink-0" aria-hidden="true" />Buy
      </button>
      <AddToCart listing={listing} size="desk" disabled={!access.canCart || !buy} />
      {drawer}
    </div>
  );
}
