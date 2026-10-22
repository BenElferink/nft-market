"use client";

import { ShoppingBag, PackageMinus, ArrowRightLeft, Wallet } from "lucide-react";

import { useId, useState } from "react";
import type { Listing, TxIntent } from "@aggro/types";
import { CHAIN_LABEL, displayAssetName, isChainLive } from "@aggro/types";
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
  const paymentId = useId();
  const [action, setAction] = useState<ListingAction | null>(null);
  const [paymentUnit, setPaymentUnit] = useState("");
  const access = listingAccessForSession(listing, session);
  const connect = () => {
    if (!isChainLive(access.chain)) return;
    session.openConnect({ chain: access.chain });
  };
  const wildcard = listing.nativePrice?.anyToken === true;
  const paymentOptions = wildcard ? [...session.heldUnits].filter(unit => /^[a-f0-9]{56}(?:[a-f0-9]{2}){0,32}$/.test(unit) && unit.slice(0, 56) === listing.nativePrice!.policyId).sort() : [];
  const selectedPaymentUnit = paymentOptions.includes(paymentUnit) ? paymentUnit : "";
  const selectedBuy = wildcard && buy?.build?.action === "buy" ? selectedPaymentUnit ? { ...buy, build: { ...buy.build, selectedPaymentUnit } } : undefined : buy;
  const intent =
    action === "unlist" ? unlist : action === "migrate" ? migrate : selectedBuy;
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
            <PackageMinus className="size-4 shrink-0" aria-hidden="true" />{listing.recoveryOnly ? "Recover assets" : "Unlist"}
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
      {wildcard ? <div className="min-w-0 basis-full space-y-1">
        <label className="block text-xs font-medium" htmlFor={paymentId}>Payment token</label>
        <select id={paymentId} className="w-full min-w-0 rounded-md border border-border bg-background p-2 text-sm" value={selectedPaymentUnit} onChange={event => setPaymentUnit(event.target.value)} disabled={!paymentOptions.length}>
          <option value="">Choose a token under the required policy</option>
          {paymentOptions.map(unit => <option key={unit} value={unit}>{displayAssetName(unit.slice(56), "Empty asset name")} · {unit.slice(56) || "empty"}</option>)}
        </select>
        <p className="break-words text-xs text-muted">{session.address ? paymentOptions.length ? "The exact raw quantity and token identity will appear in the transaction review." : "This wallet has no payment token under the required policy." : "Connect a wallet to choose its payment token."}</p>
        {!session.address ? <button type="button" className="btn-ghost px-3 py-2 text-sm" onClick={connect}>Connect wallet</button> : null}
      </div> : null}
      <button
        type="button"
        className="btn-primary px-5 py-2.5 text-sm"
        onClick={() => setAction("buy")}
        disabled={!access.canBuy || !selectedBuy}
        title={access.buyDisabledReason}
      >
        <ShoppingBag className="size-4 shrink-0" aria-hidden="true" />Buy
      </button>
      <AddToCart listing={listing} size="desk" disabled={!access.canCart || !buy} />
      {drawer}
    </div>
  );
}
