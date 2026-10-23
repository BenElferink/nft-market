"use client";

import { useState } from "react";
import type { Listing, Offer, TxIntent } from "@aggro/types";
import { marketOrderCan } from "@aggro/types";
import { formatAda, isTokenRiotCompleteOffer, tokenRiotCompleteOfferIntent, tokenRiotCompleteOfferTarget } from "@aggro/tx";
import { controlsPayment, sessionIdentity } from "@/lib/cardano-address";
import { connectedNetworkError } from "@/lib/listing-access";
import { walletSessionKey } from "@/lib/wallet-session-key";
import { useMarketOrderWallet } from "@/lib/use-market-order-wallet";
import { isAggroFeeReceiptUnit } from "@/lib/fee-receipts";
import { NativeAssets } from "./native-assets";
import { TxConfirmDrawer } from "./tx-confirm-drawer";
import { useWalletSession } from "./wallet-session";
import { useTradingUnavailable } from "./trading-status";

export function TokenRiotCompleteOfferActions({ offer, target }: { offer: Offer; target?: Listing }) {
  const session = useWalletSession();
  const scope = JSON.stringify([walletSessionKey(session), offer, target]);
  return <ScopedTokenRiotOfferActions key={scope} offer={offer} target={target} />;
}

function ScopedTokenRiotOfferActions({ offer, target }: { offer: Offer; target?: Listing }) {
  const session = useWalletSession(), networkError = connectedNetworkError(session), tradingError = useTradingUnavailable();
  const balances = useMarketOrderWallet(JSON.stringify([offer, target]));
  const [review, setReview] = useState<{ intent: TxIntent; balanceScope: string } | null>(null);
  const [error, setError] = useState<string | null>(null);
  const owner = controlsPayment(sessionIdentity(session), offer.offeror);
  const connected = session.isConnected && session.connectedChain === "cardano" && Boolean(session.address) && !networkError;
  let targetError: string | undefined;
  if (!owner && session.address) {
    try { tokenRiotCompleteOfferTarget(offer, target, session.address); }
    catch (cause) { targetError = cause instanceof Error ? cause.message : "The original source is unavailable."; }
  }
  const forbidden = !owner && (offer.marketOrder?.source.value.assets?.some(a => isAggroFeeReceiptUnit(a.unit)) || target?.marketOrder?.source.value.assets?.some(a => isAggroFeeReceiptUnit(a.unit)));
  const funded = balances.value !== null && BigInt(balances.value.lovelace) > 0n && !balances.busy;
  const ready = connected && funded && !tradingError;
  const canAccept = ready && !owner && !targetError && !forbidden && marketOrderCan(offer, "acceptOffer");
  const canCancel = ready && owner && marketOrderCan(offer, "cancelOffer");
  const confirm = (action: "accept-offer" | "cancel-offer") => {
    if (!session.address || !(action === "accept-offer" ? canAccept : canCancel)) return;
    try { setError(null); setReview({ intent: tokenRiotCompleteOfferIntent(offer, action, session.address, target), balanceScope: balances.scope }); }
    catch (cause) { setError(cause instanceof Error ? cause.message : "The complete offer review is unavailable."); }
  };
  const refresh = async () => { setReview(null); setError(null); await balances.refresh(); };
  if (!isTokenRiotCompleteOffer(offer) || !offer.marketOrder) return null;
  const intent = review?.balanceScope === balances.scope ? review.intent : null;
  return <div className="min-w-0 basis-full space-y-3" data-testid="tokenriot-complete-offer-actions">
    <p className="text-xs font-medium">Complete bound offer · {formatAda(offer.amountLovelace, "cardano")} ADA proceeds</p>
    <NativeAssets assets={offer.marketOrder.source.value.assets ?? []} label="Complete native offer proceeds" />
    <ol className="min-w-0 space-y-2" aria-label="Complete bound target obligations">
      {offer.marketOrder.obligations.map(row => <li key={row.payoutIndex} className="min-w-0 space-y-1 rounded-md border border-border p-3">
        <p className="break-all text-xs">Recipient {row.payoutIndex + 1}: {row.address}</p>
        <NativeAssets assets={row.exact.assets ?? []} label={`Complete source assets for recipient ${row.payoutIndex + 1}`} />
        <p className="text-xs tabular">{formatAda(row.exact.lovelace, "cardano")} ADA accompanies the original source.</p>
      </li>)}
    </ol>
    <p className="text-xs text-muted">The exact original listed source is required. Every raw quantity is exchanged, including its ADA. Current venue fees, network fees and output funding are reviewed separately. No Aggro service fee applies.</p>
    <div className="flex flex-wrap items-center gap-2">
      {connected ? <button type="button" className="btn-ghost px-3 py-2 text-xs" disabled={balances.busy} aria-busy={balances.busy} onClick={() => void refresh()}>{balances.busy ? "Refreshing wallet quantities…" : "Refresh wallet quantities"}</button> : <button type="button" className="btn-ghost px-3 py-2 text-xs" onClick={() => session.openConnect({ chain: "cardano" })}>Connect Cardano wallet</button>}
      {owner ? <button type="button" className="btn-down px-3 py-2 text-xs" disabled={!canCancel} onClick={() => confirm("cancel-offer")}>Cancel complete offer</button> : <button type="button" className="btn-up px-3 py-2 text-xs" disabled={!canAccept} onClick={() => confirm("accept-offer")}>Review complete bound offer</button>}
    </div>
    <p aria-live="polite" className="break-words text-xs text-muted">{networkError ?? tradingError ?? error ?? balances.error ?? (forbidden ? "Fee authorization receipts cannot be traded in this complete source." : targetError ?? (!balances.value ? "Refresh ordinary wallet funding before reviewing this offer." : owner ? "Cancellation returns every original ADA and native quantity." : "Review the two complete original Values before signing."))}</p>
    <TxConfirmDrawer open={intent !== null} intent={intent} onClose={() => setReview(null)} confirmLabel={intent?.kind === "cancel-offer" ? "Confirm cancel" : "Confirm complete bound offer"} />
  </div>;
}
