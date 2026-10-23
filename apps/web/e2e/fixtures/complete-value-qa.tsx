"use client";
// Synthetic read-only presentation fixtures, never protocol acceptance evidence.
import { useState } from "react";
import type { Listing, MarketOrderManifest, Offer, TxIntent } from "@aggro/types";
import { VENUE_ADDRESSES } from "@aggro/types";
import { buyIntent, cancelOfferIntent } from "@aggro/tx";
import { addressFromPaymentStake } from "@aggro/tx/scripts";
import { cardanoHexToBech32 } from "@aggro/tx/address";
import { ListingActions } from "@/components/listing-actions";
import { ListingNativeConsideration } from "@/components/native-assets";
import { CnftValueActions } from "@/components/cnft-value-actions";
import { CnftEscrowBatchActions } from "@/components/cnft-escrow-batch-actions";
import { TokenRiotCompleteOfferActions } from "@/components/tokenriot-complete-offer-actions";
import { OfferRowActions } from "@/components/offer-row-actions";
import { NativeAssets } from "@/components/native-assets";
import { TxConfirmDrawer } from "@/components/tx-confirm-drawer";
import pair from "./complete-value-orders.json";
import jpgPair from "./jpg-paired-value-orders.json";
import jpgBatch from "./jpg-batch-orders.json";
import { AddToCart, CartLink } from "@/lib/cart";
import { JpgBatchCancelActions } from "@/components/jpg-batch-cancel-actions";
const owner = addressFromPaymentStake("11".repeat(28), "22".repeat(28), "mainnet");
const actor = addressFromPaymentStake("33".repeat(28), "44".repeat(28), "mainnet");
const policy = "ee".repeat(28), focused = "aa".repeat(28) + "4142";
const offered = [{ unit: focused, quantity: "1" }, { unit: policy, quantity: "7" }, { unit: policy + "4142", quantity: "9007199254740993" }];
function manifest(profile: string, address: string, hash: string): MarketOrderManifest {
    const ref = { txHash: hash.repeat(32), index: 0 };
    return { version: 1, orderId: profile + ":" + ref.txHash + "#0", network: "mainnet", profile, source: { ref, address, datumHash: "66".repeat(32), value: { lovelace: "3000000", assets: offered } }, makerAuthority: "11".repeat(28), refundAddress: owner, offered, obligations: [{ payoutIndex: 0, address: owner, exact: { lovelace: "50000000" } }] };
}
const basketManifest = manifest("jpg-v3-ask", VENUE_ADDRESSES["jpg-v3"], "31");
const basket: Listing = { id: basketManifest.orderId, venue: "jpg-v3", chain: "cardano", utxo: basketManifest.source.ref, asset: { unit: focused, policyId: focused.slice(0, 56), assetName: focused.slice(56), quantity: "1" }, collectionPolicyId: focused.slice(0, 56), name: "Complete raw basket", image: "", seller: owner, marketOwnerKey: "11".repeat(28), marketProfile: "jpg-v3-ask", marketAddress: basketManifest.source.address, marketOrder: basketManifest, priceLovelace: "50000000" };
const cnftManifest = manifest("cnft-v3-direct", "addr1w89s3lfv7gkugker5llecq6x3k2vjvfnvp4692laeqe6w6s93vj3j", "32");
cnftManifest.obligations = [{ payoutIndex: 0, address: owner, exact: { lovelace: "3000000", assets: [{ unit: policy, quantity: "500" }, { unit: policy + "4142", quantity: "17" }] } }];
const cnft: Listing = { ...basket, id: cnftManifest.orderId, name: "Selectable CNFT source", venue: "cnftio", utxo: cnftManifest.source.ref, marketProfile: "cnft-v3-direct", marketAddress: cnftManifest.source.address, marketOrder: cnftManifest, priceLovelace: "3000000", priceAssets: cnftManifest.obligations[0]!.exact.assets };
const escrowHash = "8ea445f8c91b71a539d276d4fa6002ca2df1d9edac3ceff987d8c7b4", bid = "4fabd1a31118d759505cd12102df5d0eef962afa29fa10706a31b408" + escrowHash;
const escrowAddress = cardanoHexToBech32("71" + escrowHash)!;
const escrows: Offer[] = [0, 1].map(index => {
    const ref = { txHash: "34".repeat(32), index }, sourceAssets = [{ unit: bid, quantity: "1" }, { unit: policy, quantity: "7" }];
    const m: MarketOrderManifest = { version: 1, orderId: "cnft-v3-escrow:" + ref.txHash + "#" + index, network: "mainnet", profile: "cnft-v3-escrow", source: { ref, address: escrowAddress, datumHash: "35".repeat(32), value: { lovelace: "3000000", assets: sourceAssets } }, makerAuthority: "33".repeat(28), refundAddress: actor, offered: [], obligations: [], sourceAllocations: [{ role: "maker", address: actor, value: { lovelace: "3000000", assets: [{ unit: policy, quantity: "7" }] } }, { role: "burn", value: { lovelace: "0", assets: [{ unit: bid, quantity: "1" }] } }] };
    return { id: m.orderId, chain: "cardano", venue: "cnftio", utxo: ref, kind: "asset", policyId: focused.slice(0, 56), assetName: focused.slice(56), amountLovelace: "100000000", offeror: actor, marketProfile: "cnft-v3-escrow", marketAddress: escrowAddress, marketOrder: m };
});
const exchangeOwner = addressFromPaymentStake("11".repeat(28), null, "mainnet"), exchangeHash = "438a0728b3fa87565f2afd0d97e3eba82471d98da138cdffb5fe9121";
const exchangeAddress = cardanoHexToBech32("71" + exchangeHash)!;
const activity = "9902279d9e834859a5fca5b9a334d070aa1ae686be2f49407aae5ea9" + "4143544956495459";
const exchange: Offer = { id: "qa-activity-redemption", chain: "cardano", venue: "cnftio", utxo: { txHash: "57".repeat(32), index: 0 }, kind: "asset", policyId: "6cfbfedd8c8ea23d264f5ae3ef039217100c210bb66de8711f21c903", assetName: "434e4654", amountLovelace: "2000000", offeror: exchangeOwner, marketProfile: "cnft-v3-exchanger", marketAddress: exchangeAddress };
function ExchangerQA() { const [intent, setIntent] = useState<TxIntent | null>(null); return <section className="min-w-0 space-y-3" data-testid="qa-cnft-exchanger"><h2>Existing CNFT Activity escrow redemption</h2><p className="text-xs">Original Activity escrow. Current counter and burn terms must be available before signing.</p><NativeAssets assets={[{ unit: activity, quantity: "3" }, { unit: policy, quantity: "5" }]} label="Original Activity escrow assets"/><OfferRowActions chain="cardano" venue="cnftio" offer={exchange} onCancel={() => setIntent(cancelOfferIntent(exchange))}/><TxConfirmDrawer open={intent !== null} intent={intent} onClose={() => setIntent(null)} confirmLabel="Confirm Activity redemption"/></section>; }
export default function CompleteValueQA() { return <main className="mx-auto min-w-0 max-w-3xl space-y-6 p-3 sm:p-6"><h1 className="text-xl font-semibold">Private complete Value presentation QA</h1><section className="min-w-0 space-y-3" data-testid="qa-complete-basket"><h2>One complete basket price</h2><ListingNativeConsideration listing={basket}/><ListingActions listing={basket} buy={buyIntent([basket])}/></section><section className="min-w-0 space-y-3" data-testid="qa-cnft-value"><h2>Exact CNFT receive quantities</h2><CnftValueActions order={cnft}/></section><section className="min-w-0" data-testid="qa-cnft-escrows"><CnftEscrowBatchActions offers={escrows}/></section><section className="min-w-0 space-y-3" data-testid="qa-tokenriot-complete"><h2>Existing Token Riot complete bound offer</h2><TokenRiotCompleteOfferActions offer={pair.offer as Offer} target={pair.listing as Listing}/></section><section className="min-w-0 space-y-3" data-testid="qa-jpg-paired-value"><h2>Existing JPG offer with a listed source</h2><OfferRowActions venue="jpg-v2" chain="cardano" offer={jpgPair.offer as Offer} target={jpgPair.listing as Listing}/></section><section className="min-w-0 space-y-3" data-testid="qa-jpg-batch-cart"><h2>Two complete JPG sources in one review</h2>{(jpgBatch.listings as Listing[]).map(l=><div key={l.id} className="flex min-w-0 flex-wrap items-center gap-2"><span className="break-all text-xs">{l.name}</span><AddToCart listing={l}/></div>)}<CartLink/></section><section data-testid="qa-jpg-batch-cancel" className="min-w-0"><JpgBatchCancelActions listings={jpgBatch.listings as Listing[]}/></section><ExchangerQA /></main>; }
