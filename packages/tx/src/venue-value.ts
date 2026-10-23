import { addressFromPaymentStake } from "./scripts.ts";
import { Address, Assets, Data, ScriptHash } from "@evolution-sdk/evolution";
import type { MarketOrderManifest, Payout } from "@aggro/types";
import type { ProtocolParameters } from "@evolution-sdk/evolution/sdk/provider/Provider";
import { blake2b } from "@noble/hashes/blake2.js";
import { authenticateDatum } from "./datum-witness.ts";
import { bytesToHex, hexToBytes } from "./hex.ts";
import { jabEconomicPlan, jabAddressToBech32, jabOrderAddressMatches, jabRedeemer, parseJabInstantBuyDatum, parseJabOfferDatum, JAB_INSTANT_BUY_HASH, JAB_OFFER_HASH, type JabInstantBuyDatum, type JabOfferDatum } from "./jab-market.ts";
import { WAYUP_HASH, parseWayupDatum, wayupCancellationAuthority, wayupPayments, wayupPayoutTag, wayupRedeemer, type WayupDatum } from "./wayup-market.ts";
import { assertMarketOrderManifest, canonicalMarketOrderId, marketOrderAssets } from "./market-order-manifest.ts";
import { normalizeForeignOutput, type ForeignOutput, type ForeignSettlement } from "./foreign-settlement.ts";
import { jpgValuePaymentKey, type JpgValueSource } from "./jpg-value-ask.ts";
export type VenueValueOrder = {
    source: JpgValueSource;
    manifest: MarketOrderManifest;
    kind: "ask" | "asset" | "collection";
    jabBuy?: JabInstantBuyDatum;
    jabOffer?: JabOfferDatum;
    wayup?: WayupDatum;
    payments: Array<{
        address: string;
        lovelace: bigint;
        datum?: Data.Data;
        label: string;
        fee?: bigint;
        royalty?: bigint;
    }>;
    price: bigint;
    seller: bigint;
    royalty: bigint;
    venueFee: bigint;
};
export type VenueValueAction = "buy" | "unlist" | "accept-offer" | "cancel-offer";
export type VenueValueSettlement = ForeignSettlement & {
    order: VenueValueOrder;
    manifest: MarketOrderManifest;
    action: VenueValueAction;
    requiredSigner: string;
    allOutputs: ForeignOutput[];
    minimumFunding: bigint;
    funding: bigint;
    presentation: Payout[];
    redeemer: Data.Data;
};
const maximum = 0xffffffffffffffffn;
const copyAssets = (rows: readonly {
    unit: string;
    quantity: string;
}[]) => rows.map(a => ({ ...a })).sort((a, b) => a.unit.localeCompare(b.unit));
const rows = (v: Assets.Assets) => Assets.getUnits(v).filter(u => u !== "lovelace").sort().map(unit => ({ unit, quantity: Assets.getByUnit(v, unit).toString() }));
export function parseVenueValue(source: JpgValueSource): VenueValueOrder {
    const a = Address.fromBech32(source.sourceAddress), hash = a.paymentCredential._tag === "ScriptHash" ? ScriptHash.toHex(a.paymentCredential) : "", profile = hash === JAB_INSTANT_BUY_HASH ? "jab-instant-buy" : hash === JAB_OFFER_HASH ? "jab-offer" : hash === WAYUP_HASH ? "wayup-ask" : "";
    if (source.network !== "mainnet" || a.networkId !== 1 || !profile || source.referenceScript || source.inputAssets.length === 0)
        throw new Error("Complete venue Value requires its exact mainnet source.");
    const digest = bytesToHex(blake2b(hexToBytes(source.datumCbor), { dkLen: 32 })), raw = authenticateDatum(source.datumCbor, source.datumType === "hash" ? source.datumHash ?? "" : source.datumHash ?? digest).data;
    const manifest: MarketOrderManifest = { version: 1, orderId: canonicalMarketOrderId(profile, source.sourceRef), network: "mainnet", profile, source: { ref: { ...source.sourceRef }, address: source.sourceAddress, datumHash: digest, value: { lovelace: source.inputLovelace.toString(), assets: copyAssets(source.inputAssets) } }, makerAuthority: "", refundAddress: "", offered: [], obligations: [] };
    const order: VenueValueOrder = { source, manifest, kind: "ask", payments: [], price: 0n, seller: 0n, royalty: 0n, venueFee: 0n };
    if (profile === "jab-instant-buy" || profile === "jab-offer") {
        const buy = profile === "jab-instant-buy", d = buy ? parseJabInstantBuyDatum(raw) : parseJabOfferDatum(raw);
        if (!d || !jabOrderAddressMatches(source.sourceAddress, buy ? "buy" : "offer"))
            throw new Error("Invalid exact JOB datum/deployment.");
        const owner = "seller" in d ? d.seller : d.offeror, base = jabEconomicPlan({ ...d, seller: owner });
        manifest.makerAuthority = owner.payment.hash;
        manifest.refundAddress = jabAddressToBech32(owner);
        if ("seller" in d) {
            order.jabBuy = d;
            manifest.offered = copyAssets(source.inputAssets);
            order.seller = base.sellerNet;
            order.payments.push({ address: manifest.refundAddress, lovelace: order.seller, label: "Seller" });
            order.price = order.seller + base.treasuryLovelace;
        }
        else {
            if (source.inputLovelace < d.price)
                throw new Error("JOB offer is underfunded.");
            order.jabOffer = d;
            order.kind = d.wanted.kind;
            order.seller = d.price - base.treasuryLovelace;
            order.price = d.price;
            if (order.seller <= 0n)
                throw new Error("JOB fees consume offer price.");
            manifest.obligations.push({ payoutIndex: 0, address: manifest.refundAddress, exact: { lovelace: "0", ...(d.wanted.kind === "asset" ? { assets: [{ unit: d.wanted.policyId + d.wanted.assetName, quantity: "1" }] } : {}) }, ...(d.wanted.kind === "collection" ? { wildcards: [{ policyId: d.wanted.policyId, quantity: "1" }] } : {}) });
        }
        order.royalty = base.royaltyLovelace;
        order.venueFee = base.treasuryLovelace - base.royaltyLovelace;
        for (const p of base.provisions)
            order.payments.push({ address: p.address, lovelace: p.lovelace, datum: Data.fromCBORHex(p.datumCbor), fee: p.venueFeeLovelace, royalty: p.royaltyLovelace, label: p.royaltyLovelace > 0n ? p.venueFeeLovelace > 0n ? "Venue fee and royalties" : "Collection royalties" : "Venue fee" });
    }
    else {
        const d = parseWayupDatum(raw);
        if (!d)
            throw new Error("Invalid exact Wayup datum.");
        order.wayup = d;
        manifest.makerAuthority = d.owner;
        manifest.offered = copyAssets(source.inputAssets);
        const seller = d.payouts.find(p => wayupCancellationAuthority(d, p.address));
        manifest.refundAddress = seller?.address ?? addressFromPaymentStake(d.owner,null,"mainnet");
        order.payments = wayupPayments(d).map((p, i) => ({ ...p, ...(i === 0 ? { datum: wayupPayoutTag(source.sourceRef) } : {}) }));
        order.price = order.payments.reduce((n, p) => n + p.lovelace, 0n);
        order.seller = order.payments.filter(p => p.label === "Seller").reduce((n, p) => n + p.lovelace, 0n);
        order.royalty = order.payments.filter(p => p.label === "Collection royalties").reduce((n, p) => n + p.lovelace, 0n);
        order.venueFee = order.payments[0]!.lovelace;
    }
    for (const p of order.payments)
        if (p.lovelace > 0n)
            manifest.obligations.push({ payoutIndex: manifest.obligations.length, address: p.address, exact: { lovelace: p.lovelace.toString() } });
    if (order.price > maximum)
        throw new Error("Venue economic price overflow.");
    assertMarketOrderManifest(manifest);
    return order;
}
function venuePaymentView(p: VenueValueOrder["payments"][number], side: "debit" | "info"): Payout[] {
    if (p.fee !== undefined && p.royalty !== undefined)
        return [...(p.fee > 0n ? [{ address: p.address, lovelace: p.fee.toString(), label: "Venue fee", side }] : []), ...(p.royalty > 0n ? [{ address: p.address, lovelace: p.royalty.toString(), label: "Collection royalties", side }] : [])];
    return [{ address: p.address, lovelace: p.lovelace.toString(), label: p.label, side }];
}
export function planVenueValue(source: JpgValueSource, action: VenueValueAction, wallet: string, protocol: ProtocolParameters, selectedUnit = ""): VenueValueSettlement {
    const order = parseVenueValue(source), manifest: MarketOrderManifest = structuredClone(order.manifest), key = jpgValuePaymentKey(wallet);
    if (!key)
        throw new Error("Venue actor requires its ordinary mainnet wallet.");
    let signer = key, refund = source.inputLovelace;
    const raw: ForeignOutput[] = [], view: Payout[] = [];
    const add = (address: string, lovelace: bigint, assets: readonly {
        unit: string;
        quantity: string;
    }[], label: string, datum?: Data.Data) => raw.push({ address, assets: marketOrderAssets({ lovelace: lovelace.toString(), assets: copyAssets(assets) }), label, ...(datum !== undefined ? { datum } : {}) });
    const cancel = action === "unlist" || action === "cancel-offer";
    if (cancel) {
        if ((order.wayup ? !wayupCancellationAuthority(order.wayup, wallet) : key !== manifest.makerAuthority) || action === "unlist" && order.kind !== "ask" || action === "cancel-offer" && order.kind === "ask")
            throw new Error("Wallet cannot cancel this exact Value source.");
        signer = manifest.makerAuthority;
        manifest.refundAddress = wallet;
        manifest.offered = [];
        manifest.sourceAllocations = [{ role: "maker", address: wallet, value: structuredClone(manifest.source.value) }];
        add(wallet, source.inputLovelace, source.inputAssets, "Returned to you");
    }
    else if (action === "buy" && order.kind === "ask") {
        if (key === manifest.makerAuthority || order.wayup && wayupCancellationAuthority(order.wayup, wallet))
            throw new Error("Maker cannot buy its own source.");
        for (const p of order.payments) {
            add(p.address, p.lovelace + (order.jabBuy && p.label === "Seller" ? source.inputLovelace : 0n), [], p.label, p.datum);
            view.push(...venuePaymentView(p, "debit"));
        }
        if (order.wayup)
            add(manifest.refundAddress, source.inputLovelace, [], "Source escrow returned to owner");
        add(wallet, 2000000n, manifest.offered, "Assets delivered to you");
        manifest.sourceAllocations = [{ role: "taker", address: wallet, value: { lovelace: "0", assets: copyAssets(manifest.offered) } }, { role: "maker", address: manifest.refundAddress, value: { lovelace: source.inputLovelace.toString() } }];
    }
    else if (action === "accept-offer" && order.jabOffer) {
        const d = order.jabOffer;
        if (key === manifest.makerAuthority || !/^[a-f0-9]{56}(?:[a-f0-9]{2}){0,32}$/.test(selectedUnit) || selectedUnit.slice(0, 56) !== d.wanted.policyId || d.wanted.kind === "asset" && selectedUnit.slice(56) !== d.wanted.assetName)
            throw new Error("Actor or selected JOB target differs.");
        add(wallet, order.seller, [], "Seller");
        view.push({ address: wallet, lovelace: order.seller.toString(), label: "Seller", side: "credit" });
        manifest.sourceAllocations = [{ role: "taker", address: wallet, value: { lovelace: order.seller.toString() } }];
        for (const p of order.payments) {
            add(p.address, p.lovelace, [], p.label, p.datum);
            view.push(...venuePaymentView(p, "info"));
            manifest.sourceAllocations.push({ role: "protocol", address: p.address, value: { lovelace: p.lovelace.toString() } });
        }
        refund = source.inputLovelace - order.price;
        add(manifest.refundAddress, refund, [{ unit: selectedUnit, quantity: "1" }], "ADA with the offeror's NFT");
        add(manifest.refundAddress, 0n, source.inputAssets, "Native escrow returned to maker");
        manifest.sourceAllocations.push({ role: "maker", address: manifest.refundAddress, value: { lovelace: refund.toString(), assets: copyAssets(source.inputAssets) } });
        view.push({ address: manifest.refundAddress, lovelace: "0", assets: [{ unit: selectedUnit, quantity: "1" }], label: "Asset delivered to offeror", side: "debit" }, { address: manifest.refundAddress, lovelace: refund.toString(), label: "Source escrow returned to owner", side: "info" }, { address: manifest.refundAddress, lovelace: "0", assets: copyAssets(source.inputAssets), label: "Native escrow returned to maker", side: "info" });
    }
    else
        throw new Error("Venue action differs from its source kind.");
    assertMarketOrderManifest(manifest);
    const allOutputs = raw.map(p => normalizeForeignOutput(p, protocol));
    const delivery = action === "buy" ? allOutputs.at(-1) : undefined, nftDeposit = delivery ? Assets.lovelaceOf(delivery.assets) : action === "accept-offer" ? Assets.lovelaceOf(allOutputs.at(-2)!.assets) : 0n;
    const minimumFunding = allOutputs.reduce((n, p, i) => n + (action === "buy" && i === allOutputs.length - 1 ? 0n : Assets.lovelaceOf(p.assets) - Assets.lovelaceOf(raw[i]!.assets)), 0n), funding = allOutputs.reduce((n, p) => n + Assets.lovelaceOf(p.assets), 0n) - source.inputLovelace;
    if (cancel) {
        view.push({ address: wallet, lovelace: Assets.lovelaceOf(allOutputs[0]!.assets).toString(), assets: copyAssets(source.inputAssets), label: "Returned to you", side: "info" });
    }
    if (action === "accept-offer")
        view.splice(view.length - 1, 0, { address: manifest.refundAddress, lovelace: nftDeposit.toString(), label: "ADA with the offeror's NFT", side: "info" });
    if (action === "buy")
        view.push({ address: manifest.refundAddress, lovelace: source.inputLovelace.toString(), label: "Source escrow returned to owner", side: "info" });
    if (minimumFunding > 0n)
        view.push({ address: wallet, lovelace: minimumFunding.toString(), label: "Additional output funding", side: "debit" });
    if (action === "buy")
        view.push({ address: wallet, lovelace: nftDeposit.toString(), label: "ADA with received assets", side: "debit" }, { address: wallet, lovelace: "0", assets: copyAssets(manifest.offered), label: "Assets delivered to you", side: "credit" });
    const payouts = allOutputs.map(p => ({ address: p.address, lovelace: Assets.lovelaceOf(p.assets).toString(), ...(rows(p.assets).length ? { assets: rows(p.assets) } : {}), label: p.label }));
    return { order, manifest, action, requiredSigner: signer, allOutputs, outputs: delivery ? allOutputs.slice(0, -1) : allOutputs, ...(delivery ? { nftOutput: delivery } : {}), price: cancel ? order.price : order.price, seller: cancel ? 0n : order.seller, royalty: cancel ? 0n : order.royalty, venueFee: cancel ? 0n : order.venueFee, deposit: refund, nftDeposit, funding, minimumFunding, presentation: view, redeemer: order.wayup ? cancel ? wayupRedeemer.cancel() : wayupRedeemer.buy(0) : cancel ? jabRedeemer.cancel() : jabRedeemer.accept(), terms: { payouts, sellerLovelace: cancel ? "0" : order.seller.toString(), royaltyLovelace: cancel ? "0" : order.royalty.toString(), venueFeeLovelace: cancel ? "0" : order.venueFee.toString(), depositLovelace: refund.toString(), escrowLovelace: source.inputLovelace.toString(), nftDepositLovelace: nftDeposit.toString() } };
}
