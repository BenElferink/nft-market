import { marketOrderCan, type MarketPaymentSelection, type Offer, type Payout, type TxIntent } from "@aggro/types";
import { jpgValuePaymentKey } from "./jpg-value-ask.ts";
import { assertMarketOrderManifest, resolveMarketOrderPayments } from "./market-order-manifest.ts";
export function isValueOffer(offer: Offer): boolean {
    return offer.venue === "jpg-v2" && offer.marketProfile === "jpg-v2-swap" && offer.marketOrder?.profile === "jpg-v2-swap" && offer.marketOrder.offered.length === 0 && (offer.marketOrder.source.value.assets?.length ?? 0) === 0;
}
/** Public amountLovelace keeps the established complete escrow convention. */
export function valueOfferSellerAmount(offer: Offer): string {
    if (!isValueOffer(offer) || !offer.marketOrder || offer.amountLovelace !== offer.marketOrder.source.value.lovelace)
        throw new Error("Offer escrow differs from its complete source.");
    assertMarketOrderManifest(offer.marketOrder);
    const residual = BigInt(offer.marketOrder.source.value.lovelace) - offer.marketOrder.obligations.reduce((sum, p) => sum + BigInt(p.exact.lovelace), 0n);
    if (residual <= 0n)
        throw new Error("Offer has no residual ADA proceeds.");
    return residual.toString();
}
/** The normal Prepare endpoint authenticates every original obligation and
 * computes current minimums before this draft can reach its signing review. */
export function valueOfferIntent(offer: Offer, action: "accept-offer" | "cancel-offer", walletAddress: string, selections: readonly MarketPaymentSelection[] = [], walletAddresses: readonly string[] = []): TxIntent {
    if (!isValueOffer(offer) || !offer.marketOrder || !marketOrderCan(offer, action === "accept-offer" ? "acceptOffer" : "cancelOffer"))
        throw new Error("This existing offer has no complete Value action.");
    const proceeds = valueOfferSellerAmount(offer);
    if (action === "cancel-offer") {
        if (selections.length)
            throw new Error("Cancellation does not select requested assets.");
        return { kind: action, chain: offer.chain, venue: offer.venue, aggroService: false, description: "Cancel the complete existing offer", payouts: [{ address: walletAddress, lovelace: offer.marketOrder.source.value.lovelace, label: "Returned to you", side: "info" }], notes: ["All original offer ADA returns to the authenticated owner.", "No Aggro service fee applies. Network fees and any current output funding remain separate."], build: { action, offer } };
    }
    const payments = resolveMarketOrderPayments(offer.marketOrder, selections), rows: Payout[] = [];
    const keys = new Set([walletAddress, ...walletAddresses].map(jpgValuePaymentKey).filter((key): key is string => key !== null));
    if (keys.has(offer.marketOrder.makerAuthority)) throw new Error("The maker cannot accept their own JPG offer.");
    for (const p of payments) {
        const connected = keys.has(jpgValuePaymentKey(p.address) ?? "");
        if (connected && p.value.assets?.length) throw new Error("Requested native assets must leave the connected wallet.");
        rows.push({ address: p.address, lovelace: p.value.lovelace, label: "Offer recipient", side: connected ? "credit" : "info" });
        if (p.value.assets?.length)
            rows.push({ address: p.address, lovelace: "0", assets: p.value.assets, label: "Requested assets delivered", side: "debit" });
    }
    rows.push({ address: walletAddress, lovelace: proceeds, label: "Seller", side: "credit" });
    return { kind: action, chain: offer.chain, venue: offer.venue, aggroService: false, description: "Deliver every requested asset for the existing offer's ADA proceeds", payouts: rows, notes: ["Every exact and selected wildcard raw quantity is delivered to its original recipient.", "No Aggro service fee applies. Network fees and current output minimums are calculated separately."], build: { action, offer, selectedPayments: structuredClone([...selections]) } };
}
