import { marketOrderCan, type Listing, type Offer, type TxIntent } from "@aggro/types";
import { paymentKeyHashHex } from "./address.ts";
import { assertMarketOrderManifest } from "./market-order-manifest.ts";

export function isTokenRiotCompleteOffer(offer: Offer): boolean {
  return offer.venue === "tokenriot" && offer.marketProfile === "tokenriot-market" && offer.marketOrder?.profile === "tokenriot-market";
}

/** An Offering consumes its named original Swappable. Wallet holdings cannot
 * replace that peer, even when the focused unit is already in the wallet. */
export function tokenRiotCompleteOfferTarget(offer: Offer, target: Listing | undefined, walletAddress: string): Listing {
  if (!isTokenRiotCompleteOffer(offer) || !offer.marketOrder || !target?.marketOrder || !offer.targetListing || target.venue !== "tokenriot" || target.marketProfile !== "tokenriot-market" || !marketOrderCan({ ...target, recoveryOnly: false }, "acceptOffer") || target.recoveryOnly && !(target.priceLovelace === "0" && !target.nativePrice && !target.priceAssets?.length) || offer.recoveryOnly || target.utxo.txHash !== offer.targetListing.txHash || target.utxo.index !== offer.targetListing.index || target.marketOrder.source.ref.txHash !== target.utxo.txHash || target.marketOrder.source.ref.index !== target.utxo.index || target.marketOrder.source.address !== offer.marketOrder.source.address || paymentKeyHashHex(walletAddress) !== target.marketOrder.makerAuthority || paymentKeyHashHex(offer.offeror) === target.marketOrder.makerAuthority) {
    throw new Error("Select the exact original Token Riot source controlled by this wallet.");
  }
  assertMarketOrderManifest(target.marketOrder);
  assertMarketOrderManifest(offer.marketOrder);
  const requested = offer.marketOrder.obligations;
  if (requested.length !== 1 || requested[0]!.address !== offer.offeror || requested[0]!.wildcards?.length || requested[0]!.exact.lovelace !== target.marketOrder.source.value.lovelace || JSON.stringify([...(requested[0]!.exact.assets ?? [])].sort((a,b)=>a.unit.localeCompare(b.unit))) !== JSON.stringify([...(target.marketOrder.source.value.assets ?? [])].sort((a,b)=>a.unit.localeCompare(b.unit)))) {
    throw new Error("The complete original target Value differs from the offer obligations.");
  }
  return target;
}

/** Prepare authenticates the original programs, Values and configuration, then
 * replaces this draft with current minimum funding and exact confirmation. */
export function tokenRiotCompleteOfferIntent(offer: Offer, action: "accept-offer" | "cancel-offer", walletAddress: string, target?: Listing): TxIntent {
  if (!isTokenRiotCompleteOffer(offer) || !offer.marketOrder || !marketOrderCan(offer, action === "accept-offer" ? "acceptOffer" : "cancelOffer")) throw new Error("This Token Riot offer has no complete Value action.");
  assertMarketOrderManifest(offer.marketOrder);
  const source = offer.marketOrder.source;
  if (source.ref.txHash !== offer.utxo.txHash || source.ref.index !== offer.utxo.index || source.value.lovelace !== offer.amountLovelace) throw new Error("Token Riot offered escrow differs from its source.");
  if (action === "cancel-offer") {
    if (paymentKeyHashHex(walletAddress) !== offer.marketOrder.makerAuthority) throw new Error("Only the offer owner can recover its complete Value.");
    return { kind: action, venue: "tokenriot", chain: "cardano", aggroService: false, description: "Cancel the complete existing Token Riot offer", payouts: [{ address: offer.marketOrder.refundAddress, lovelace: source.value.lovelace, assets: source.value.assets, label: "Returned to you", side: "info" }], notes: ["All original ADA and native assets return to the authenticated offer owner.", "Network fees and current output funding remain separate. No Aggro service fee applies."], build: { action, offer } };
  }
  const listing = tokenRiotCompleteOfferTarget(offer, target, walletAddress);
  return { kind: action, venue: "tokenriot", chain: "cardano", aggroService: false, description: "Exchange the complete bound Token Riot source for this existing offer", payouts: [{ address: listing.marketOrder!.refundAddress, lovelace: source.value.lovelace, assets: source.value.assets, label: "Seller", side: "credit" }, { address: offer.offeror, lovelace: listing.marketOrder!.source.value.lovelace, assets: listing.marketOrder!.source.value.assets, label: "Complete target delivered to offeror", side: "debit" }], notes: ["Every original source quantity and its ADA are exchanged. The focused unit does not classify the other assets as NFTs.", "The current Token Riot configuration fee, network fee and output minimums are reviewed separately. No Aggro service fee applies."], build: { action, offer, listing, assetUnit: listing.asset.unit } };
}
