"use client";

import { ShoppingBag, PackageMinus, Wallet } from "lucide-react";

import { useId, useState } from "react";
import type { Listing, TxIntent, MarketPaymentSelection as PaymentSelection } from "@aggro/types";
import { CHAIN_LABEL, displayAssetName, isChainLive } from "@aggro/types";
import { marketOrderFundingStatus } from "@aggro/tx";
import { useMarketOrderWallet } from "@/lib/use-market-order-wallet";
import { walletSessionKey } from "@/lib/wallet-session-key";
import { chainConnectHint, connectedNetworkError, listingAccessForSession } from "@/lib/listing-access";
import { AddToCart } from "@/lib/cart";
import { useWalletSession } from "@/components/wallet-session";
import { TxConfirmDrawer } from "@/components/tx-confirm-drawer";
import { CnftValueActions,isCnftValueOrder } from "./cnft-value-actions";
import { CnftAuctionActions } from "./cnft-auction-actions";
import { BundleMigrationControl } from "./bundle-migration-control";
import { MarketPaymentSelection, marketPaymentSelectionReady } from "./market-payment-selection";

type ListingAction = "buy" | "unlist" | "migrate";

type ListingActionProps = {
  listing: Listing;
  buy?: TxIntent;
  unlist?: TxIntent;
  migrate?: TxIntent;
  preferMigrate?: boolean;
};

export function ListingActions(props: ListingActionProps) {
  const session = useWalletSession();
  const scope = JSON.stringify([
    walletSessionKey(session), props.listing, props.buy, props.unlist, props.migrate,
  ]);
  return <ScopedListingActions key={scope} {...props} />;
}


function ScopedListingActions({
  listing,
  buy,
  unlist,
  migrate,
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
  const [paymentUnit, setPaymentUnit] = useState({ scope: "", unit: "" });
  const [paymentRows, setPaymentRows] = useState<{ scope: string; rows: PaymentSelection[] }>({ scope: "", rows: [] });
  const balances = useMarketOrderWallet(JSON.stringify([listing.utxo, listing.marketOrder, listing.nativePrice, listing.priceAssets]));
  const ordinaryUnits = new Set(balances.value?.assets.map(a => a.unit) ?? []);
  const access = listingAccessForSession(listing, session);
  const connect = () => {
    if (!isChainLive(access.chain)) return;
    session.openConnect({ chain: access.chain });
  };
  const wildcard = listing.nativePrice?.anyToken === true && !listing.marketOrder?.obligations.some(p => p.wildcards?.length);
  const paymentOptions = wildcard ? [...ordinaryUnits].filter(unit => /^[a-f0-9]{56}(?:[a-f0-9]{2}){0,32}$/.test(unit) && unit.slice(0, 56) === listing.nativePrice!.policyId).sort() : [];
  const selectedPaymentUnit = paymentUnit.scope === balances.scope && paymentOptions.includes(paymentUnit.unit) && BigInt(balances.value?.assets.find(a => a.unit === paymentUnit.unit)?.quantity ?? "0") >= BigInt(listing.nativePrice?.quantity ?? "0") ? paymentUnit.unit : "";
  const marketWildcard = listing.marketOrder?.obligations.some(p => p.wildcards?.length);
  const selections = paymentRows.scope === balances.scope ? paymentRows.rows : [];
  const tokenRiotChoiceReady = listing.marketProfile !== "tokenriot-market" || !marketWildcard || selections.length === 1 && selections[0]!.assets.length === 1;
  const choicesReady = tokenRiotChoiceReady && (!marketWildcard || listing.marketOrder && balances.value && marketPaymentSelectionReady(listing.marketOrder, selections, ordinaryUnits) && marketOrderFundingStatus(listing.marketOrder, selections, balances.value).ready);
  const selectedBuy = marketWildcard && buy?.build?.action === "buy" ? choicesReady ? { ...buy, build: { ...buy.build, selectedPayments: selections } } : undefined : wildcard && buy?.build?.action === "buy" ? selectedPaymentUnit ? { ...buy, build: { ...buy.build, selectedPaymentUnit } } : undefined : buy;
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

  if (isCnftValueOrder(listing)) return <CnftValueActions order={listing}/>;
  if (listing.marketProfile === "cnft-v3-auction" && listing.auction) return <CnftAuctionActions key={JSON.stringify([listing.id,listing.marketOrder?.source,walletSessionKey(session)])} listing={listing} />;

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
        {access.canMigrate && migrate ? <BundleMigrationControl listing={listing}/> : null}
        {drawer}
      </div>
    );
  }

  return (
    <div className="flex flex-wrap gap-2" data-testid="listing-actions">
      {marketWildcard && listing.marketOrder && balances.value ? <MarketPaymentSelection order={listing.marketOrder} held={ordinaryUnits} value={selections} onChange={rows => { setAction(null); setPaymentRows({ scope: balances.scope, rows }); }} /> : null}
      {(marketWildcard || wildcard) && session.address ? <div className="min-w-0 basis-full space-y-1"><button type="button" className="btn-ghost px-3 py-2 text-xs" disabled={balances.busy || Boolean(connectedNetworkError(session))} aria-busy={balances.busy} onClick={() => { setAction(null); void balances.refresh(); }}>{balances.busy ? "Refreshing wallet quantities…" : "Refresh wallet quantities"}</button><p aria-live="polite" className="break-words text-xs text-muted">{balances.error ?? (!balances.value ? "Refresh ordinary wallet quantities before choosing payment assets." : !tokenRiotChoiceReady ? "Token Riot requires one asset name for the entire requested policy quantity." : !(marketWildcard ? choicesReady : selectedPaymentUnit) ? "Choose every wildcard quantity. The wallet must fund all named and wildcard quantities together." : "The wallet holds every requested raw quantity.")}</p></div> : null}
      {marketWildcard && !session.address ? <button type="button" className="btn-ghost px-3 py-2 text-sm" onClick={connect}>Connect wallet to choose payment assets</button> : null}
      {wildcard ? <div className="min-w-0 basis-full space-y-1">
        <label className="block text-xs font-medium" htmlFor={paymentId}>Payment token</label>
        <select id={paymentId} className="w-full min-w-0 rounded-md border border-border bg-background p-2 text-sm" value={selectedPaymentUnit} onChange={event => { setAction(null); setPaymentUnit({ scope: balances.scope, unit: event.target.value }); }} disabled={!paymentOptions.length}>
          <option value="">Choose a token under the required policy</option>
          {paymentOptions.map(unit => <option key={unit} value={unit}>{displayAssetName(unit.slice(56), "Empty asset name")} · {unit.slice(56) || "empty"}</option>)}
        </select>
        <p className="break-words text-xs text-muted">{session.address ? !balances.value ? "Refresh wallet quantities to inspect tokens under the required policy." : paymentOptions.length ? "The exact raw quantity and token identity will appear in the transaction review." : "This wallet has no payment token under the required policy." : "Connect a wallet to choose its payment token."}</p>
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
