import { Address, Assets, Data, ScriptHash } from "@evolution-sdk/evolution";
import { blake2b } from "@noble/hashes/blake2.js";
import type { MarketOrderManifest, MarketPaymentSelection, Payout } from "@aggro/types";
import type { ProtocolParameters } from "@evolution-sdk/evolution/sdk/provider/Provider";
import { authenticateDatum } from "./datum-witness.ts";
import { bytesToHex, hexToBytes } from "./hex.ts";
import { addressFromPlutus, JPG_FEE_ADDRESS, JPG_V2_HASH, parseJpgExpectedValue } from "./jpg-market.ts";
import { normalizeForeignOutput, type ForeignSettlement } from "./foreign-settlement.ts";
import { jpgValuePaymentKey, type JpgValueSource } from "./jpg-value-ask.ts";
import { assertMarketOrderManifest, canonicalMarketOrderId, marketOrderAssets, resolveMarketOrderPayments, splitMarketOrderPayment } from "./market-order-manifest.ts";
import { addressFromPaymentStake } from "./scripts.ts";
export type JpgValueOffer = {
    source: JpgValueSource;
    manifest: MarketOrderManifest;
    labels: string[];
    kind: "asset" | "collection";
    policyId: string;
    assetName?: string;
    price: bigint;
    seller: bigint;
};
export type JpgValueOfferSettlement = ForeignSettlement & {
    order: JpgValueOffer;
    manifest: MarketOrderManifest;
    action: "accept-offer" | "cancel-offer";
    payments: ReturnType<typeof resolveMarketOrderPayments>;
    requestedAssets: Array<{
        unit: string;
        quantity: string;
    }>;
    requiredSigner: string;
    takerAddress: string;
    minimumFunding: bigint;
    presentation: Payout[];
};
const fields = (d: Data.Data | undefined, i: bigint, n: number) => d instanceof Data.Constr && d.index === i && d.fields.length === n ? d.fields : null;
const assets = (value: Assets.Assets) => Assets.getUnits(value).filter(u => u !== "lovelace").sort().map(unit => ({ unit, quantity: Assets.getByUnit(value, unit).toString() }));
export function parseJpgValueOffer(source: JpgValueSource): JpgValueOffer {
    const address = Address.fromBech32(source.sourceAddress);
    if (source.network !== "mainnet" || address.networkId !== 1 || address.paymentCredential._tag !== "ScriptHash" || ScriptHash.toHex(address.paymentCredential) !== JPG_V2_HASH || source.referenceScript || source.inputAssets.length !== 0)
        throw new Error("JPG existing offer requires its exact ADA-only mainnet source.");
    const digest = bytesToHex(blake2b(hexToBytes(source.datumCbor), { dkLen: 32 }));
    if (source.datumType !== "inline" && source.datumType !== "hash")
        throw new Error("JPG offer requires its original datum form.");
    const raw = authenticateDatum(source.datumCbor, source.datumHash ?? (source.datumType === "inline" ? digest : "")).data;
    const datum = fields(raw, 0n, 2), owner = datum?.[0] instanceof Uint8Array ? bytesToHex(datum[0]) : "", rows = datum?.[1];
    if (owner.length !== 56 || !Array.isArray(rows) || rows.length < 1 || rows.length > 80)
        throw new Error("Invalid JPG Value offer datum.");
    const manifest: MarketOrderManifest = { version: 1, orderId: canonicalMarketOrderId("jpg-v2-swap", source.sourceRef), network: "mainnet", profile: "jpg-v2-swap", source: { ref: { ...source.sourceRef }, address: source.sourceAddress, datumHash: digest, value: { lovelace: source.inputLovelace.toString() } }, makerAuthority: owner, refundAddress: "", offered: [], obligations: [] };
    const labels: string[] = [];
    let ada = 0n, focus: Pick<JpgValueOffer, "kind" | "policyId" | "assetName"> | undefined;
    for (const [index, row] of rows.entries()) {
        const payout = fields(row, 0n, 2), recipient = payout ? addressFromPlutus(payout[0]!, "mainnet") : null, expected = payout ? parseJpgExpectedValue(payout[1]!, 256n * 0xffffffffffffffffn) : null;
        if (!recipient || !expected)
            throw new Error("Invalid JPG offer recipient or ExpectedValue obligation.");
        if (!manifest.refundAddress && jpgValuePaymentKey(recipient) === owner)
            manifest.refundAddress = recipient;
        const exact = [...expected.tokens].sort(([a], [b]) => a.localeCompare(b)).map(([unit, quantity]) => ({ unit, quantity: quantity.toString() })), wildcards = [...expected.wildcards].sort(([a], [b]) => a.localeCompare(b)).map(([policyId, quantity]) => ({ policyId, quantity: quantity.toString() }));
        if (!focus) {
            if (exact.length)
                focus = { kind: "asset", policyId: exact[0]!.unit.slice(0, 56), assetName: exact[0]!.unit.slice(56) };
            else if (wildcards.length)
                focus = { kind: "collection", policyId: wildcards[0]!.policyId };
        }
        manifest.obligations.push({ payoutIndex: index, address: recipient, exact: { lovelace: expected.lovelace.toString(), ...(exact.length ? { assets: exact } : {}) }, ...(wildcards.length ? { wildcards } : {}) });
        labels.push(recipient === JPG_FEE_ADDRESS ? "Venue fee" : "Offer recipient");
        ada += expected.lovelace;
    }
    if (!focus || source.inputLovelace <= ada)
        throw new Error("JPG offer requires native targets and positive residual ADA proceeds.");
    if (!manifest.refundAddress)
        manifest.refundAddress = addressFromPaymentStake(owner, null, "mainnet");
    assertMarketOrderManifest(manifest);
    return { source, manifest, labels, ...focus, price: source.inputLovelace, seller: source.inputLovelace - ada };
}
export function planJpgValueOffer(source: JpgValueSource, action: "accept-offer" | "cancel-offer", takerAddress: string, protocol: ProtocolParameters, selections: readonly MarketPaymentSelection[] = [], walletAddresses: readonly string[] = []): JpgValueOfferSettlement {
    const order = parseJpgValueOffer(source), requiredSigner = jpgValuePaymentKey(takerAddress), cancel = action === "cancel-offer";
    if (!requiredSigner || (cancel ? requiredSigner !== order.manifest.makerAuthority : requiredSigner === order.manifest.makerAuthority) || cancel && selections.length)
        throw new Error("JPG offer actor or cancellation selection differs.");
    const walletKeys = new Set([takerAddress, ...walletAddresses].map(jpgValuePaymentKey).filter((key): key is string => key !== null));
    if (!cancel && walletKeys.has(order.manifest.makerAuthority))
        throw new Error("JPG offer maker conflicts with connected taker authority.");
    const manifest: MarketOrderManifest = { ...order.manifest };
    const presentation: Payout[] = [], outputs = [], requested = new Map<string, bigint>();
    let payments: ReturnType<typeof resolveMarketOrderPayments> = [], minimumFunding = 0n, nftDeposit = 0n, venueFee = 0n;
    if (cancel) {
        manifest.refundAddress = takerAddress;
        manifest.sourceAllocations = [{ role: "maker", address: takerAddress, value: { lovelace: source.inputLovelace.toString() } }];
        const returned = normalizeForeignOutput({ address: takerAddress, assets: Assets.fromLovelace(source.inputLovelace), label: "Returned to you" }, protocol);
        minimumFunding = Assets.lovelaceOf(returned.assets) - source.inputLovelace;
        outputs.push(returned);
        presentation.push({ address: takerAddress, lovelace: Assets.lovelaceOf(returned.assets).toString(), label: "Returned to you", side: "info" });
    }
    else {
        if (manifest.obligations.some(p => walletKeys.has(jpgValuePaymentKey(p.address) ?? "") && ((p.exact.assets?.length ?? 0) > 0 || (p.wildcards?.length ?? 0) > 0)))
            throw new Error("JPG native offer recipient aliases the connected taker.");
        payments = resolveMarketOrderPayments(manifest, selections);
        manifest.sourceAllocations = payments.filter(p => BigInt(p.value.lovelace) > 0n).map(p => ({ role: "protocol", address: p.address, value: { lovelace: p.value.lovelace } }));
        manifest.sourceAllocations.push({ role: "taker", address: takerAddress, value: { lovelace: order.seller.toString() } });
        for (const [index, payment] of payments.entries()) {
            for (const a of payment.value.assets ?? [])
                requested.set(a.unit, (requested.get(a.unit) ?? 0n) + BigInt(a.quantity));
            for (const chunk of splitMarketOrderPayment(payment)) {
                const output = normalizeForeignOutput({ address: chunk.address, assets: marketOrderAssets(chunk.value), label: order.labels[index]! }, protocol);
                outputs.push(output);
                minimumFunding += Assets.lovelaceOf(output.assets) - BigInt(chunk.value.lovelace);
                if (chunk.value.assets?.length)
                    nftDeposit += Assets.lovelaceOf(output.assets);
            }
            if (order.labels[index] === "Venue fee")
                venueFee += BigInt(payment.value.lovelace);
            presentation.push({ address: payment.address, lovelace: payment.value.lovelace, label: order.labels[index]!, side: walletKeys.has(jpgValuePaymentKey(payment.address) ?? "") ? "credit" : "info" });
            if (payment.value.assets?.length)
                presentation.push({ address: payment.address, lovelace: "0", assets: payment.value.assets, label: "Requested assets delivered", side: "debit" });
        }
        if (outputs.length + 1 > 256)
            throw new Error("JPG offer payments exceed the transaction output bound.");
        const received = normalizeForeignOutput({ address: takerAddress, assets: Assets.fromLovelace(order.seller), label: "Seller" }, protocol);
        outputs.push(received);
        minimumFunding += Assets.lovelaceOf(received.assets) - order.seller;
        presentation.push({ address: takerAddress, lovelace: order.seller.toString(), label: "Seller", side: "credit" }, { address: order.manifest.refundAddress, lovelace: nftDeposit.toString(), label: "ADA with requested assets", side: "info" });
    }
    if (minimumFunding > 0n)
        presentation.push({ address: takerAddress, lovelace: minimumFunding.toString(), label: "Additional output funding", side: "debit" });
    assertMarketOrderManifest(manifest);
    const requestedAssets = [...requested].sort(([a], [b]) => a.localeCompare(b)).map(([unit, quantity]) => ({ unit, quantity: quantity.toString() })), deposit = cancel ? Assets.lovelaceOf(outputs[0]!.assets) : 0n;
    return { order, manifest, action, payments, requestedAssets, requiredSigner, takerAddress, minimumFunding, presentation, outputs, price: order.price, seller: cancel ? 0n : order.seller, royalty: 0n, venueFee, deposit, nftDeposit, terms: { payouts: outputs.map(o => ({ address: o.address, lovelace: Assets.lovelaceOf(o.assets).toString(), ...(assets(o.assets).length ? { assets: assets(o.assets) } : {}), label: o.label })), sellerLovelace: cancel ? "0" : order.seller.toString(), royaltyLovelace: "0", venueFeeLovelace: venueFee.toString(), depositLovelace: deposit.toString(), escrowLovelace: source.inputLovelace.toString(), nftDepositLovelace: nftDeposit.toString() } };
}
