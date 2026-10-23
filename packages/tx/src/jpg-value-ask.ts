import { Address, Assets, Data, DatumHash, KeyHash, ScriptHash, TransactionHash, type UTxO } from "@evolution-sdk/evolution";
import type { Listing, Payout } from "@aggro/types";
import type { ProtocolParameters } from "@evolution-sdk/evolution/sdk/provider/Provider";
import { authenticateDatum, type AuthenticatedDatum } from "./datum-witness.ts";
import { decodeDatumCbor } from "./datum-codec.ts";
import { bytesToHex } from "./hex.ts";
import { addressFromPlutus, JPG_FEE_ADDRESS, JPG_V2_HASH, type JpgDatum } from "./jpg-market.ts";
import { normalizeForeignOutput, type ForeignSettlement } from "./foreign-settlement.ts";
import type { NetworkId } from "./network.ts";
import { rawInlineDatum } from "./public-provider.ts";
export type JpgValueAsset = {
    unit: string;
    quantity: string;
};
export type JpgValueSource = {
    network: NetworkId;
    sourceAddress: string;
    sourceRef: {
        txHash: string;
        index: number;
    };
    datumType: "hash" | "inline";
    datumCbor: string;
    datumHash?: string;
    inputLovelace: bigint;
    inputAssets: readonly JpgValueAsset[];
    referenceScript?: unknown;
};
export type JpgValuePayout = {
    address: string;
    lovelace: bigint;
    assets: JpgValueAsset[];
    label: string;
};
export type JpgValueAsk = {
    source: JpgValueSource;
    owner: string;
    refundAddress: string;
    unit: string;
    price: bigint;
    priceAssets: JpgValueAsset[];
    nativePrice?: NonNullable<Listing["nativePrice"]>;
    payouts: JpgValuePayout[];
};
export type JpgValueSettlement = ForeignSettlement & {
    ask: JpgValueAsk;
    buyerAddress: string;
    requiredSigner: string;
    minimumFunding: bigint;
    funding: bigint;
};
const maximum = 0xffffffffffffffffn;
const unitPattern = /^[a-f0-9]{56}(?:[a-f0-9]{2}){0,32}$/;
const fields = (v: Data.Data | undefined, index: bigint, length: number) => v instanceof Data.Constr && v.index === index && v.fields.length === length ? v.fields : null;
const hex = (v: Data.Data | undefined) => v instanceof Uint8Array ? bytesToHex(v) : null;
const positive = (v: Data.Data | undefined): v is bigint => typeof v === "bigint" && v > 0n && v <= maximum;
const assetRows = (v: Assets.Assets): JpgValueAsset[] => Assets.getUnits(v).filter(u => u !== "lovelace").sort().map(unit => ({ unit, quantity: Assets.getByUnit(v, unit).toString() }));
export function jpgValuePaymentKey(address: string): string | null { const a = Address.fromBech32(address); return a.networkId === 1 && a.paymentCredential._tag === "KeyHash" ? KeyHash.toHex(a.paymentCredential) : null; }
/** Exact ExpectedValue names only. Native/ADA amounts never pass through Number. */
export function parseJpgValueAsk(source: JpgValueSource): JpgValueAsk {
    const a = Address.fromBech32(source.sourceAddress), ref = source.sourceRef, nft = source.inputAssets[0];
    if (source.network !== "mainnet" || a.networkId !== 1 || a.paymentCredential._tag !== "ScriptHash" || ScriptHash.toHex(a.paymentCredential) !== JPG_V2_HASH || source.referenceScript || !/^[a-f0-9]{64}$/.test(ref.txHash) || !Number.isSafeInteger(ref.index) || ref.index < 0 || ref.index > 65535 || source.inputLovelace <= 0n || source.inputLovelace > maximum || source.inputAssets.length !== 1 || !nft || !unitPattern.test(nft.unit) || nft.quantity !== "1" || ["000643b0", "0014df10", "001bc280"].some(prefix => nft.unit.slice(56).startsWith(prefix)))
        throw new Error("JPG native ask requires its exact mainnet source and one NFT.");
    const raw = source.datumType === "hash" || source.datumType === "inline" && source.datumHash ? authenticateDatum(source.datumCbor, source.datumHash ?? "").data : source.datumType === "inline" ? decodeDatumCbor(source.datumCbor) : null;
    const datum = raw === null ? null : fields(raw, 0n, 2), owner = datum && hex(datum[0]), rows = datum?.[1];
    if (!datum || !owner || owner.length !== 56 || !Array.isArray(rows) || rows.length === 0 || rows.length > 20)
        throw new Error("Unsupported exact-value JPG V2 datum.");
    const payouts: JpgValuePayout[] = [], totals = new Map<string, bigint>();
    let price = 0n, refundAddress = "";
    for (const row of rows) {
        const f = fields(row, 0n, 2), address = f ? addressFromPlutus(f[0]!, "mainnet") : null, value = f?.[1];
        if (!f || !address || !(value instanceof Map) || value.size === 0 || value.size > 64)
            throw new Error("Malformed JPG value payout.");
        const payout: JpgValuePayout = { address, lovelace: 0n, assets: [], label: address === JPG_FEE_ADDRESS ? "Venue fee" : jpgValuePaymentKey(address) === owner ? "Seller" : "Recipient payout" };
        if (payout.label === "Seller" && !refundAddress)
            refundAddress = address;
        const policies = new Set<string>();
        for (const [p, tuple] of value) {
            const policy = hex(p), expected = fields(tuple, 0n, 2);
            if (policy === null || policy.length !== 0 && policy.length !== 56 || policies.has(policy) || !expected || expected[0] !== 0n || !(expected[1] instanceof Map) || expected[1].size === 0 || expected[1].size > 64)
                throw new Error("JPG native ask requires positive exact quantities and zero wildcards.");
            policies.add(policy);
            const names = new Set<string>();
            for (const [n, quantity] of expected[1]) {
                const name = hex(n);
                if (name === null || name.length > 64 || names.has(name) || !positive(quantity) || policy === "" && name !== "")
                    throw new Error("Invalid JPG exact quantity.");
                names.add(name);
                if (policy === "")
                    payout.lovelace = quantity;
                else {
                    const unit = policy + name;
                    if (unit === nft.unit)
                        throw new Error("JPG ask cannot request its source NFT.");
                    payout.assets.push({ unit, quantity: quantity.toString() });
                    totals.set(unit, (totals.get(unit) ?? 0n) + quantity);
                    if (totals.get(unit)! > maximum)
                        throw new Error("JPG native consideration overflow.");
                }
            }
        }
        payout.assets.sort((a, b) => a.unit.localeCompare(b.unit));
        payouts.push(payout);
        price += payout.lovelace;
        if (price > maximum)
            throw new Error("JPG ADA consideration overflow.");
    }
    const priceAssets = [...totals].sort(([a], [b]) => a.localeCompare(b)).map(([unit, quantity]) => ({ unit, quantity: quantity.toString() }));
    if (!refundAddress || priceAssets.length === 0)
        throw new Error("JPG exact native ask requires its full owner refund address and native consideration.");
    const nativePrice = price === 0n && priceAssets.length === 1 ? { policyId: priceAssets[0]!.unit.slice(0, 56), assetName: priceAssets[0]!.unit.slice(56), quantity: priceAssets[0]!.quantity, anyToken: false } : undefined;
    return { source, owner, refundAddress, unit: nft.unit, price, priceAssets, ...(nativePrice ? { nativePrice } : {}), payouts };
}
export function planJpgValueAsk(source: JpgValueSource, buyerAddress: string, protocol: ProtocolParameters): JpgValueSettlement {
    const ask = parseJpgValueAsk(source), requiredSigner = jpgValuePaymentKey(buyerAddress);
    if (!requiredSigner || requiredSigner === ask.owner || ask.payouts.some(p => jpgValuePaymentKey(p.address) === requiredSigner))
        throw new Error("JPG native buyer must differ from every payout owner.");
    const outputs = ask.payouts.map(p => { let assets = Assets.fromLovelace(p.lovelace); for (const a of p.assets)
        assets = Assets.merge(assets, Assets.fromHexStrings(a.unit.slice(0, 56), a.unit.slice(56), BigInt(a.quantity), 0n)); return normalizeForeignOutput({ address: p.address, assets, label: p.label }, protocol); });
    const refund = normalizeForeignOutput({ address: ask.refundAddress, assets: Assets.fromLovelace(source.inputLovelace), label: "Source escrow returned to owner" }, protocol);
    outputs.push(refund);
    const nftOutput = normalizeForeignOutput({ address: buyerAddress, assets: Assets.fromHexStrings(ask.unit.slice(0, 56), ask.unit.slice(56), 1n, 2000000n), label: "ADA with your NFT" }, protocol);
    const deposit = Assets.lovelaceOf(refund.assets), nftDeposit = Assets.lovelaceOf(nftOutput.assets), funding = outputs.reduce((sum, p) => sum + Assets.lovelaceOf(p.assets), nftDeposit) - source.inputLovelace, minimumFunding = funding - ask.price - nftDeposit;
    const seller = ask.payouts.filter(p => p.label === "Seller").reduce((sum, p) => sum + p.lovelace, 0n), venueFee = ask.payouts.filter(p => p.label === "Venue fee").reduce((sum, p) => sum + p.lovelace, 0n);
    return { ask, buyerAddress, requiredSigner, outputs, nftOutput, price: ask.price, seller, royalty: 0n, venueFee, deposit, nftDeposit, funding, minimumFunding, terms: { payouts: outputs.map(p => ({ address: p.address, lovelace: Assets.lovelaceOf(p.assets).toString(), assets: assetRows(p.assets), label: p.label })), sellerLovelace: seller.toString(), royaltyLovelace: "0", venueFeeLovelace: venueFee.toString(), depositLovelace: deposit.toString(), escrowLovelace: source.inputLovelace.toString(), nftDepositLovelace: nftDeposit.toString() } };
}
export function jpgValueAskPresentation(plan: JpgValueSettlement): Payout[] {
    const rows: Payout[] = plan.ask.payouts.map(p => ({ address: p.address, lovelace: p.lovelace.toString(), assets: p.assets, label: p.label, side: "debit" }));
    rows.push({ address: plan.ask.refundAddress, lovelace: plan.deposit.toString(), label: "Source escrow returned to owner", side: "info" });
    if (plan.minimumFunding > 0n)
        rows.push({ address: plan.buyerAddress, lovelace: plan.minimumFunding.toString(), label: "Additional output funding", side: "debit" });
    rows.push({ address: plan.buyerAddress, lovelace: plan.nftDeposit.toString(), label: "ADA with your NFT", side: "debit" });
    return rows;
}
export function jpgValueSourceFromUtxo(u: UTxO.UTxO, witness?: AuthenticatedDatum): JpgValueSource {
    const inline = rawInlineDatum(u), hash = u.datumOption?._tag === "DatumHash" ? DatumHash.toHex(u.datumOption) : undefined;
    if (u.datumOption?._tag !== "DatumHash" && u.datumOption?._tag !== "InlineDatum" || hash && (!witness || witness.hash !== hash) || !hash && !inline)
        throw new Error("JPG native source requires its original datum bytes.");
    return { network: "mainnet", sourceAddress: Address.toBech32(u.address), sourceRef: { txHash: TransactionHash.toHex(u.transactionId), index: Number(u.index) }, datumType: hash ? "hash" : "inline", datumCbor: hash ? witness!.cbor : inline!.cbor, ...(hash ? { datumHash: hash } : inline?.hash ? { datumHash: inline.hash } : {}), inputLovelace: Assets.lovelaceOf(u.assets), inputAssets: assetRows(u.assets), referenceScript: u.scriptRef };
}
export function jpgValueAskDatum(ask: JpgValueAsk): JpgDatum { return { abi: "jpg-v2-swap", owner: ask.owner, payouts: ask.payouts.map(p => ({ address: p.address, lovelace: p.lovelace, tokens: new Map(p.assets.map(a => [a.unit, BigInt(a.quantity)])), wildcards: new Map<string, bigint>() })) }; }
