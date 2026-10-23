import { Address, Assets, Data, ScriptHash } from "@evolution-sdk/evolution";
import { blake2b } from "@noble/hashes/blake2.js";
import type { MarketOrderManifest, MarketPaymentSelection, Payout } from "@aggro/types";
import type { ProtocolParameters } from "@evolution-sdk/evolution/sdk/provider/Provider";
import { authenticateDatum } from "./datum-witness.ts";
import { bytesToHex, hexToBytes } from "./hex.ts";
import { addressFromPlutus, parseJpgExpectedValue } from "./jpg-market.ts";
import { normalizeForeignOutput, type ForeignSettlement } from "./foreign-settlement.ts";
import { jpgValuePaymentKey, type JpgValueSource } from "./jpg-value-ask.ts";
import { assertMarketOrderManifest, canonicalMarketOrderId, marketOrderAssets, resolveMarketOrderPayments, splitMarketOrderPayment } from "./market-order-manifest.ts";
import { LEGACY_JPG_FEE_KEY, LEGACY_MARKET_HASHES } from "./legacy-market.ts";
import { legacyFeeReceipt, type LegacyFeeReceipt } from "./legacy-fee-authorization.ts";
import { addressFromPaymentStake } from "./scripts.ts";
export const LEGACY_JPG_VALUE_HASH = LEGACY_MARKET_HASHES["jpg-legacy-offers"];
export type LegacyJpgValueOrder = {
    source: JpgValueSource;
    manifest: MarketOrderManifest;
    labels: string[];
    kind: "ask" | "asset" | "collection";
    policyId: string;
    assetName: string;
    price: bigint;
    requestedAda: bigint;
    residual: bigint;
    priceAssets: Array<{
        unit: string;
        quantity: string;
    }>;
};
export type LegacyJpgValueSettlement = ForeignSettlement & {
    action: "buy" | "unlist" | "accept-offer" | "cancel-offer";
    order: LegacyJpgValueOrder;
    manifest: MarketOrderManifest;
    payments: ReturnType<typeof resolveMarketOrderPayments>;
    priceAssets: Array<{
        unit: string;
        quantity: string;
    }>;
    requestedAssets: Array<{
        unit: string;
        quantity: string;
    }>;
    actorAddress: string;
    requiredSigner: string;
    receipt?: LegacyFeeReceipt;
    minimumFunding: bigint;
    presentation: Payout[];
};
const fields = (data: Data.Data | undefined, index: bigint, n: number) => data instanceof Data.Constr && data.index === index && data.fields.length === n ? data.fields : null;
const rawAssets = (assets: Assets.Assets) => Assets.getUnits(assets).filter(u => u !== "lovelace").sort().map(unit => ({ unit, quantity: Assets.getByUnit(assets, unit).toString() }));
/** The original a55f V1 bytecode is independently tested. This parser shares
 * only ExpectedValue data arithmetic with9068, never its execution controls. */
export function parseLegacyJpgValue(source: JpgValueSource): LegacyJpgValueOrder {
    const address = Address.fromBech32(source.sourceAddress);
    if (source.network !== "mainnet" || address.networkId !== 1 || address.paymentCredential._tag !== "ScriptHash" || ScriptHash.toHex(address.paymentCredential) !== LEGACY_JPG_VALUE_HASH || source.datumType !== "hash" || source.referenceScript)
        throw new Error("Legacy JPG Value requires its exact original a55f hash-datum source.");
    const digest = bytesToHex(blake2b(hexToBytes(source.datumCbor), { dkLen: 32 })), raw = authenticateDatum(source.datumCbor, source.datumHash ?? "").data, datum = fields(raw, 0n, 2), owner = datum?.[0] instanceof Uint8Array ? bytesToHex(datum[0]) : "", rows = datum?.[1];
    if (owner.length !== 56 || !Array.isArray(rows) || rows.length < 1 || rows.length > 80)
        throw new Error("Legacy JPG Value requires bounded positive payout rows.");
    const manifest: MarketOrderManifest = { version: 1, orderId: canonicalMarketOrderId("jpg-legacy-offers", source.sourceRef), network: "mainnet", profile: "jpg-legacy-offers", source: { ref: { ...source.sourceRef }, address: source.sourceAddress, datumHash: digest, value: { lovelace: source.inputLovelace.toString(), ...(source.inputAssets.length ? { assets: source.inputAssets.map(a => ({ ...a })).sort((a, b) => a.unit.localeCompare(b.unit)) } : {}) } }, makerAuthority: owner, refundAddress: addressFromPaymentStake(owner, null, "mainnet"), offered: source.inputAssets.map(a => ({ ...a })).sort((a, b) => a.unit.localeCompare(b.unit)), obligations: [] };
    let ownerPayout = false, requestedAda = 0n, focus: {
        kind: "asset" | "collection";
        policyId: string;
        assetName: string;
    } | undefined;
    const labels: string[] = [], prices = new Map<string, bigint>();
    for (const [index, row] of rows.entries()) {
        const payout = fields(row, 0n, 2), recipient = payout ? addressFromPlutus(payout[0]!, "mainnet") : null, expected = payout ? parseJpgExpectedValue(payout[1]!, 256n * 0xffffffffffffffffn) : null;
        if (!recipient || !expected)
            throw new Error("Invalid original legacy JPG address or ExpectedValue.");
        const key = jpgValuePaymentKey(recipient);
        let label = key === LEGACY_JPG_FEE_KEY ? "Venue fee" : key === owner ? "Seller" : "Collection royalties";
        if (key === owner && !ownerPayout) {
            manifest.refundAddress = recipient;
            ownerPayout = true;
        }
        const assets = [...expected.tokens].sort(([a], [b]) => a.localeCompare(b)).map(([unit, quantity]) => ({ unit, quantity: quantity.toString() })), wildcards = [...expected.wildcards].sort(([a], [b]) => a.localeCompare(b)).map(([policyId, quantity]) => ({ policyId, quantity: quantity.toString() }));
        const policies = [...new Set([...assets.map(a => a.unit.slice(0, 56)), ...wildcards.map(w => w.policyId)])].sort();
        for (const policyId of policies) {
            const wildcard = wildcards.find(w => w.policyId === policyId), exact = assets.find(a => a.unit.startsWith(policyId));
            if (!focus) {
                if (wildcard)
                    focus = { kind: "collection", policyId, assetName: "" };
                else if (exact)
                    focus = { kind: "asset", policyId, assetName: exact.unit.slice(56) };
            }
        }
        for (const a of assets)
            prices.set(a.unit, (prices.get(a.unit) ?? 0n) + BigInt(a.quantity));
        if (!source.inputAssets.length && (assets.length || wildcards.length))
            label = "Offer recipient";
        manifest.obligations.push({ payoutIndex: index, address: recipient, exact: { lovelace: expected.lovelace.toString(), ...(assets.length ? { assets } : {}) }, ...(wildcards.length ? { wildcards } : {}) });
        labels.push(label);
        requestedAda += expected.lovelace;
    }
    assertMarketOrderManifest(manifest);
    const priceAssets = [...prices].sort(([a], [b]) => a.localeCompare(b)).map(([unit, quantity]) => ({ unit, quantity: quantity.toString() }));
    if (source.inputAssets.length) {
        const unit = manifest.offered[0]!.unit;
        return { source, manifest, labels, kind: "ask", policyId: unit.slice(0, 56), assetName: unit.slice(56), price: requestedAda, requestedAda, residual: 0n, priceAssets };
    }
    if (!focus || source.inputLovelace <= requestedAda)
        throw new Error("Legacy JPG offer requires native targets and positive ADA proceeds.");
    return { source, manifest, labels, ...focus, price: source.inputLovelace, requestedAda, residual: source.inputLovelace - requestedAda, priceAssets };
}
export function planLegacyJpgValue(source: JpgValueSource, action: LegacyJpgValueSettlement["action"], actorAddress: string, protocol: ProtocolParameters, selections: readonly MarketPaymentSelection[] = [], authorizationKey?: string): LegacyJpgValueSettlement {
    const order = parseLegacyJpgValue(source), actor = jpgValuePaymentKey(actorAddress), cancel = action === "unlist" || action === "cancel-offer";
    if (!actor || (cancel ? actor !== order.manifest.makerAuthority : actor === order.manifest.makerAuthority) || action === "buy" && order.kind !== "ask" || action === "accept-offer" && order.kind === "ask" || cancel && selections.length)
        throw new Error("Legacy JPG actor/action does not match its source-derived role.");
    if (action === "buy" && (!authorizationKey || actor === authorizationKey))
        throw new Error("Legacy JPG buy requires its pinned native fee authority.");
    const manifest: MarketOrderManifest = { ...order.manifest }, outputs = [], presentation: Payout[] = [], requested = new Map<string, bigint>();
    let minimumFunding = 0n, nftDeposit = 0n, deposit = 0n, seller = 0n, royalty = 0n, venueFee = 0n, nftOutput: LegacyJpgValueSettlement["nftOutput"], receipt: LegacyFeeReceipt | undefined, payments: ReturnType<typeof resolveMarketOrderPayments> = [];
    if (cancel) {
        const returned = normalizeForeignOutput({ address: manifest.refundAddress, assets: marketOrderAssets(manifest.source.value), label: "Returned to you" }, protocol);
        outputs.push(returned);
        deposit = Assets.lovelaceOf(returned.assets);
        minimumFunding = deposit - source.inputLovelace;
        presentation.push({ address: manifest.refundAddress, lovelace: deposit.toString(), assets: manifest.offered, label: "Returned to you", side: "info" });
        if (action === "unlist")
            presentation.push({ address: "", lovelace: order.price.toString(), label: "Ask", side: "info" });
    }
    else {
        payments = resolveMarketOrderPayments(manifest, selections);
        if (action === "buy")
            manifest.sourceAllocations = [{ role: "taker", address: actorAddress, value: { lovelace: "0", assets: manifest.offered.map(a => ({ ...a })) } }, { role: "maker", address: manifest.refundAddress, value: { lovelace: source.inputLovelace.toString() } }];
        else
            manifest.sourceAllocations = [...payments.filter(p => BigInt(p.value.lovelace) > 0n).map(p => ({ role: "protocol" as const, address: p.address, value: { lovelace: p.value.lovelace } })), { role: "taker", address: actorAddress, value: { lovelace: order.residual.toString() } }];
        assertMarketOrderManifest(manifest);
        for (const [index, payment] of payments.entries()) {
            const key = jpgValuePaymentKey(payment.address), label = order.labels[index]!;
            if (key === actor || authorizationKey && key === authorizationKey)
                throw new Error("Legacy JPG payout aliases actor or private authority.");
            for (const a of payment.value.assets ?? [])
                requested.set(a.unit, (requested.get(a.unit) ?? 0n) + BigInt(a.quantity));
            for (const chunk of splitMarketOrderPayment(payment)) {
                const out = normalizeForeignOutput({ address: chunk.address, assets: marketOrderAssets(chunk.value), label }, protocol);
                outputs.push(out);
                minimumFunding += Assets.lovelaceOf(out.assets) - BigInt(chunk.value.lovelace);
                if (action === "accept-offer" && chunk.value.assets?.length)
                    nftDeposit += Assets.lovelaceOf(out.assets);
            }
            if (outputs.length + 3 > 256)
                throw new Error("Legacy JPG exceeds its physical output capacity.");
            const amount = BigInt(payment.value.lovelace);
            if (label === "Seller")
                seller += amount;
            if (label === "Collection royalties")
                royalty += amount;
            if (label === "Venue fee")
                venueFee += amount;
            presentation.push({ address: payment.address, lovelace: payment.value.lovelace, label, side: action === "buy" ? "debit" : "info" });
            if (payment.value.assets?.length)
                presentation.push({ address: payment.address, lovelace: "0", assets: payment.value.assets, label: action === "accept-offer" ? "Requested assets delivered" : label, side: "debit" });
        }
        if (action === "buy") {
            const refund = normalizeForeignOutput({ address: manifest.refundAddress, assets: Assets.fromLovelace(source.inputLovelace), label: "Source escrow returned to owner" }, protocol);
            outputs.push(refund);
            deposit = Assets.lovelaceOf(refund.assets);
            minimumFunding += deposit - source.inputLovelace;
            receipt = legacyFeeReceipt(authorizationKey!, source.sourceRef);
            nftOutput = normalizeForeignOutput({ address: actorAddress, assets: marketOrderAssets({ lovelace: "2000000", assets: [...manifest.offered, { unit: receipt.unit, quantity: "1" }].sort((a, b) => a.unit.localeCompare(b.unit)) }), label: "Assets delivered to you" }, protocol);
            nftDeposit = Assets.lovelaceOf(nftOutput.assets);
            presentation.push({ address: manifest.refundAddress, lovelace: deposit.toString(), label: "Source escrow returned to owner", side: "info" });
        }
        else {
            const proceeds = normalizeForeignOutput({ address: actorAddress, assets: Assets.fromLovelace(order.residual), label: "Seller" }, protocol);
            outputs.push(proceeds);
            minimumFunding += Assets.lovelaceOf(proceeds.assets) - order.residual;
            seller = order.residual;
            presentation.push({ address: actorAddress, lovelace: order.residual.toString(), label: "Seller", side: "credit" }, { address: manifest.refundAddress, lovelace: nftDeposit.toString(), label: "ADA with requested assets", side: "info" });
        }
    }
    if (minimumFunding > 0n)
        presentation.push({ address: actorAddress, lovelace: minimumFunding.toString(), label: "Additional output funding", side: "debit" });
    if (action === "buy")
        presentation.push({ address: actorAddress, lovelace: nftDeposit.toString(), label: "ADA with received assets", side: "debit" }, { address: actorAddress, lovelace: "0", assets: manifest.offered, label: "Assets delivered to you", side: "credit" });
    if (presentation.length > 79)
        throw new Error("Legacy JPG exceeds its bounded confirmation capacity.");
    const requestedAssets = [...requested].sort(([a], [b]) => a.localeCompare(b)).map(([unit, quantity]) => ({ unit, quantity: quantity.toString() })), priceAssets = action === "buy" ? requestedAssets : [];
    return { action, order, manifest, payments, priceAssets, requestedAssets, actorAddress, requiredSigner: actor, receipt, minimumFunding, presentation, outputs, nftOutput, price: order.price, seller, royalty, venueFee, deposit, nftDeposit, terms: { payouts: cancel ? [] : outputs.map(p => ({ address: p.address, lovelace: Assets.lovelaceOf(p.assets).toString(), ...(rawAssets(p.assets).length ? { assets: rawAssets(p.assets) } : {}), label: p.label })), sellerLovelace: seller.toString(), royaltyLovelace: royalty.toString(), venueFeeLovelace: venueFee.toString(), depositLovelace: deposit.toString(), escrowLovelace: source.inputLovelace.toString(), nftDepositLovelace: nftDeposit.toString() } };
}
