"use client";
import { useMemo, useState } from "react";
import type { MarketPaymentSelection as Selection, Offer, TxIntent } from "@aggro/types";
import { marketOrderCan } from "@aggro/types";
import { formatAda, isValueOffer, marketOrderFundingStatus, valueOfferIntent, valueOfferSellerAmount } from "@aggro/tx";
import { controlsPayment, sessionIdentity } from "@/lib/cardano-address";
import { connectedNetworkError } from "@/lib/listing-access";
import { walletSessionKey } from "@/lib/wallet-session-key";
import { useMarketOrderWallet } from "@/lib/use-market-order-wallet";
import { isAggroFeeReceiptUnit } from "@/lib/fee-receipts";
import { MarketPaymentSelection } from "./market-payment-selection";
import { NativeAssets } from "./native-assets";
import { TxConfirmDrawer } from "./tx-confirm-drawer";
import { useWalletSession } from "./wallet-session";
import { useTradingUnavailable } from "./trading-status";
import { VenueBadge } from "./venue-badge";
/** Source and provider generations scope both selection and open review. */
export function ValueOfferActions({ offer }: {
    offer: Offer;
}) {
    const session = useWalletSession();
    const scope = JSON.stringify([walletSessionKey(session), offer.utxo, offer.marketOrder, offer.amountLovelace, offer.offeror]);
    return <ScopedValueOfferActions key={scope} offer={offer}/>;
}
function ScopedValueOfferActions({ offer }: {
    offer: Offer;
}) {
    const session = useWalletSession(), networkError = connectedNetworkError(session), tradingError = useTradingUnavailable(), order = offer.marketOrder;
    const balances = useMarketOrderWallet(JSON.stringify([offer.utxo, offer.marketOrder, offer.amountLovelace, offer.offeror]));
    const { value, busy } = balances;
    const [selections, setSelections] = useState<Selection[]>([]), [intent, setIntent] = useState<TxIntent | null>(null), [reviewError, setError] = useState<string | null>(null);
    const error = reviewError ?? balances.error;
    const terms = useMemo(() => {
        try {
            return { proceeds: valueOfferSellerAmount(offer) };
        }
        catch (cause) {
            return { error: cause instanceof Error ? cause.message : "Current offer terms are unavailable." };
        }
    }, [offer]);
    const held = useMemo(() => new Set((value?.assets ?? []).filter(a => !isAggroFeeReceiptUnit(a.unit)).map(a => a.unit)), [value]);
    const owner = controlsPayment(sessionIdentity(session), offer.offeror), connected = session.isConnected && session.connectedChain === "cardano" && !!session.address && !networkError;
    const funding = order && value ? marketOrderFundingStatus(order, selections, value) : { ready: false, error: "Refresh wallet quantities to check every requested asset." };
    const forbidden = order?.obligations.some(p => p.exact.assets?.some(a => isAggroFeeReceiptUnit(a.unit)));
    const canAccept = isValueOffer(offer) && marketOrderCan(offer, "acceptOffer") && connected && !owner && funding.ready && !forbidden && !busy && !tradingError;
    const canCancel = isValueOffer(offer) && marketOrderCan(offer, "cancelOffer") && connected && owner && value !== null && BigInt(value.lovelace) > 0n && !busy && !tradingError;
    const refresh = async () => { setSelections([]); setIntent(null); setError(null); await balances.refresh(); };
    const review = (action: "accept-offer" | "cancel-offer") => {
        if (!session.address || (action === "accept-offer" ? !canAccept : !canCancel))
            return;
        try {
            setError(null);
            setIntent(valueOfferIntent(offer, action, session.address, action === "accept-offer" ? selections : [], session.addresses));
        }
        catch (cause) {
            setError(cause instanceof Error ? cause.message : "Offer review is unavailable.");
        }
    };
    if (!order || !isValueOffer(offer))
        return null;
    if (terms.error || terms.proceeds === undefined)
        return <p role="alert" className="break-words text-xs text-muted">{terms.error ?? "Current offer terms are unavailable."}</p>;
    return <div className="min-w-0 basis-full space-y-3" data-testid="value-offer-actions">
    <p className="text-xs font-medium">Complete offer · {formatAda(terms.proceeds, "cardano")} ADA proceeds</p>
    <ol aria-label="Complete ordered offer obligations" className="min-w-0 space-y-2">
      {order.obligations.map(p => <li key={p.payoutIndex} className="min-w-0 space-y-1 rounded-md border border-border p-3">
        <p className="break-all text-xs">Recipient {p.payoutIndex + 1}: {p.address}</p>
        <NativeAssets assets={p.exact.assets ?? []} label={`Exact assets for recipient ${p.payoutIndex + 1}`}/>
        {BigInt(p.exact.lovelace) > 0n ? <p className="text-xs tabular">{formatAda(p.exact.lovelace, "cardano")} ADA paid from the offer escrow</p> : null}
        {(p.wildcards ?? []).map(w => <p key={w.policyId} className="break-all text-xs">Plus {w.quantity} raw units you choose under policy {w.policyId}</p>)}
      </li>)}
    </ol>
    {!owner && value ? <MarketPaymentSelection order={order} held={held} value={selections} onChange={next => { setSelections(next); setIntent(null); }}/> : null}
    <p className="text-xs text-muted">Every requested quantity is delivered. No Aggro service fee applies; network fees and output funding are reviewed separately.</p>
    <div className="flex flex-wrap items-center gap-2">
      {connected ? <button type="button" className="btn-ghost px-3 py-2 text-xs" onClick={() => void refresh()} disabled={busy} aria-busy={busy}>{busy ? "Refreshing wallet quantities…" : "Refresh wallet quantities"}</button> : <button type="button" className="btn-ghost px-3 py-2 text-xs" onClick={() => session.openConnect({ chain: "cardano" })}>Connect Cardano wallet</button>}
      {!owner ? <button type="button" className="btn-up px-3 py-2 text-xs" disabled={!canAccept} onClick={() => review("accept-offer")}>Review complete offer</button> : <button type="button" className="btn-down px-3 py-2 text-xs" disabled={!canCancel} onClick={() => review("cancel-offer")}>Cancel complete offer</button>}
      <VenueBadge venue={offer.venue} chain={offer.chain}/>
    </div>
    <p aria-live="polite" className="break-words text-xs text-muted">{networkError ?? tradingError ?? error ?? (forbidden ? "Fee authorization receipts cannot fulfill this offer." : !value ? "Refresh wallet quantities before reviewing this offer." : !owner && !funding.ready ? funding.error : owner ? "Cancellation returns the complete original ADA escrow." : "This wallet holds all requested raw quantities. Review current recipients and output funding before signing.")}</p>
    <TxConfirmDrawer open={intent !== null} intent={intent} onClose={() => setIntent(null)} confirmLabel={intent?.kind === "cancel-offer" ? "Confirm cancel" : "Confirm complete offer"}/>
  </div>;
}
