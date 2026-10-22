import { Address, Assets, Data, KeyHash, ScriptHash, TxOut } from "@evolution-sdk/evolution";
import type { ProtocolParameters } from "@evolution-sdk/evolution/sdk/provider/Provider";
import { authenticateDatum } from "./datum-witness.ts";
import { bytesToHex } from "./hex.ts";
import { FLIPR_FEE_KEY, FLIPR_HASHES, parseFliprPurchaseDatum } from "./flipr-purchase.ts";
import { legacyFeeReceipt, type LegacyFeeReceipt } from "./legacy-fee-authorization.ts";
import type { LegacyAsset, LegacyRecoveryInput } from "./legacy-market.ts";
import { addressFromPaymentStake } from "./scripts.ts";
export type FliprNativeDatum = {
    profile: "flipr-v2";
    owner: string;
    quantity: bigint;
    policyId: string;
    assetName: string;
    paymentPolicyId: string;
    paymentAssetName: string;
    royaltyKey: string;
    royaltyParameter: bigint;
    extraFeeKey: string;
    extraFeeParameter: bigint;
};
export type FliprNativePayout = {
    address: string;
    lovelace: bigint;
    assets: Array<{
        unit: string;
        quantity: string;
    }>;
    label: "Seller" | "Venue fee" | "Collection royalties" | "Source escrow returned to owner" | "NFT delivery";
};
export type FliprNativeBuyPlan = {
    datum: FliprNativeDatum;
    sourceRef: {
        txHash: string;
        index: number;
    };
    requiredSigner: string;
    buyerAddress: string;
    nativePrice: {
        policyId: string;
        assetName: string;
        quantity: string;
        anyToken: false;
    };
    priceLovelace: bigint;
    priceAssets: Array<{
        unit: string;
        quantity: string;
    }>;
    nominalQuantity: bigint;
    quantity: bigint;
    validatorSellerMinimum: bigint;
    sellerQuantity: bigint;
    royaltyQuantity: bigint;
    fixedVenueFeeQuantity: bigint;
    extraFeeQuantity: bigint;
    sourceLovelace: bigint;
    nftDepositLovelace: bigint;
    fundingLovelace: bigint;
    payouts: FliprNativePayout[];
    redeemer: Data.Constr;
    receipt?: LegacyFeeReceipt;
    requiresSingleSigner: true;
    aggroFeeSignerCompatible: false;
    requiresSingleScriptInput: true;
    forbidsInlineDatums: true;
    forbidsReferenceInputs: true;
    requiresSourceNFT: true;
    requiresBuyerDelivery: true;
    requiresFeeReceipt: true;
};
const max = 0xffffffffffffffffn;
const number = (value: unknown, zero = false): value is bigint => typeof value === "bigint" && value >= (zero ? 0n : 1n) && value <= max;
const key = (value: unknown): value is string => typeof value === "string" && /^[a-f0-9]{56}$/.test(value);
const name = (value: unknown): value is string => typeof value === "string" && /^(?:[a-f0-9]{2}){0,32}$/.test(value);
/** Exact v2 token terms. The ADA parser validates common fields only after the
 * two payment fields are copied to ADA; the raw quantity never becomes ADA. */
export function parseFliprNativeDatum(data: Data.Data): FliprNativeDatum | null {
    if (!(data instanceof Data.Constr) || data.index !== 0n || data.fields.length !== 10 || !(data.fields[6] instanceof Uint8Array) || data.fields[6].length !== 28 || !(data.fields[7] instanceof Uint8Array) || data.fields[7].length > 32)
        return null;
    const fields = [...data.fields];
    fields[6] = new Uint8Array();
    fields[7] = new Uint8Array();
    const common = parseFliprPurchaseDatum(new Data.Constr({ index: 0n, fields }), "flipr-v2");
    if (!common)
        return null;
    return { profile: "flipr-v2", owner: common.owner, quantity: common.price, policyId: common.policyId, assetName: common.assetName, paymentPolicyId: bytesToHex(data.fields[6]), paymentAssetName: bytesToHex(data.fields[7]), royaltyKey: common.royaltyKey, royaltyParameter: common.royaltyParameter, extraFeeKey: common.extraFeeKey, extraFeeParameter: common.extraFeeParameter };
}
export function planFliprNativeBuy(input: {
    datum: FliprNativeDatum;
    sourceRef: {
        txHash: string;
        index: number;
    };
    inputLovelace: bigint;
    inputAssets: readonly LegacyAsset[];
    buyerAddress: string;
}): FliprNativeBuyPlan {
    const d = input.datum;
    if (d.profile !== "flipr-v2" || ![d.owner, d.policyId, d.paymentPolicyId, d.royaltyKey, d.extraFeeKey].every(key) || !name(d.assetName) || !name(d.paymentAssetName) || !number(d.quantity) || !number(d.royaltyParameter, true) || d.royaltyParameter > 980n || !number(d.extraFeeParameter, true) || d.extraFeeParameter > 20n || !number(input.inputLovelace) || !/^[a-f0-9]{64}$/.test(input.sourceRef.txHash) || !Number.isInteger(input.sourceRef.index) || input.sourceRef.index < 0 || input.sourceRef.index > 65535)
        throw new Error("Invalid Flipr v2 native purchase terms.");
    const unit = d.policyId + d.assetName, asset = input.inputAssets[0];
    if (input.inputAssets.length !== 1 || !asset || asset.unit !== unit || asset.quantity !== "1" || ["000643b0", "0014df10", "001bc280"].some(prefix => d.assetName.startsWith(prefix)))
        throw new Error("Flipr native buy requires exactly its source NFT.");
    const buyer = Address.fromBech32(input.buyerAddress);
    if (buyer.networkId !== 1 || buyer.paymentCredential._tag !== "KeyHash")
        throw new Error("Flipr native buy requires its mainnet buyer wallet.");
    const signer = KeyHash.toHex(buyer.paymentCredential);
    if (signer === d.owner)
        throw new Error("Flipr owners cannot buy their own listing.");
    const floor = (parameter: bigint) => d.quantity * parameter / 1000n, maximum = (a: bigint, b: bigint) => a > b ? a : b;
    let fixed = floor(20n - d.extraFeeParameter), extra = floor(d.extraFeeParameter), royalty = floor(d.royaltyParameter), aliased = 0n;
    const sellerMinimum = floor(980n - d.royaltyParameter);
    if (d.owner === FLIPR_FEE_KEY) {
        aliased = maximum(aliased, fixed);
        fixed = 0n;
    }
    if (d.owner === d.extraFeeKey) {
        aliased = maximum(aliased, extra);
        extra = 0n;
    }
    if (d.owner === d.royaltyKey) {
        aliased = maximum(aliased, royalty);
        royalty = 0n;
    }
    const seller = maximum(aliased, maximum(sellerMinimum, d.quantity - fixed - extra - royalty)), quantity = seller + fixed + extra + royalty;
    if (!number(seller, true) || !number(quantity))
        throw new Error("Flipr native payout quantity exceeds the supported ledger range.");
    const paymentUnit = d.paymentPolicyId + d.paymentAssetName, payouts: FliprNativePayout[] = [], pay = (recipient: string, value: bigint, label: FliprNativePayout["label"]) => {
        if (value > 0n)
            payouts.push({ address: addressFromPaymentStake(recipient, null, "mainnet"), lovelace: 0n, assets: [{ unit: paymentUnit, quantity: value.toString() }], label });
    };
    pay(d.owner, seller, "Seller");
    pay(FLIPR_FEE_KEY, fixed, "Venue fee");
    pay(d.extraFeeKey, extra, "Venue fee");
    pay(d.royaltyKey, royalty, "Collection royalties");
    payouts.push({ address: addressFromPaymentStake(d.owner, null, "mainnet"), lovelace: input.inputLovelace, assets: [], label: "Source escrow returned to owner" }, { address: input.buyerAddress, lovelace: 0n, assets: [{ unit, quantity: "1" }], label: "NFT delivery" });
    return { datum: d, sourceRef: { ...input.sourceRef }, requiredSigner: signer, buyerAddress: input.buyerAddress, nativePrice: { policyId: d.paymentPolicyId, assetName: d.paymentAssetName, quantity: d.quantity.toString(), anyToken: false }, priceLovelace: 0n, priceAssets: [{ unit: paymentUnit, quantity: quantity.toString() }], nominalQuantity: d.quantity, quantity, validatorSellerMinimum: sellerMinimum, sellerQuantity: seller, royaltyQuantity: royalty, fixedVenueFeeQuantity: fixed, extraFeeQuantity: extra, sourceLovelace: input.inputLovelace, nftDepositLovelace: 0n, fundingLovelace: 0n, payouts, redeemer: new Data.Constr({ index: 0n, fields: [] }), requiresSingleSigner: true, aggroFeeSignerCompatible: false, requiresSingleScriptInput: true, forbidsInlineDatums: true, forbidsReferenceInputs: true, requiresSourceNFT: true, requiresBuyerDelivery: true, requiresFeeReceipt: true };
}
export type FliprNativeOrderInput = Omit<LegacyRecoveryInput, "ownerAddress" | "profile"> & {
    profile: "flipr-v2";
    sourceRef: {
        txHash: string;
        index: number;
    };
};
/** Authenticate indexed terms without selecting or inventing a buyer. */
export function authenticateFliprNativeOrder(input: FliprNativeOrderInput): FliprNativeDatum {
    const address = Address.fromBech32(input.sourceAddress);
    if (input.network !== "mainnet" || input.profile !== "flipr-v2" || input.datumType !== "hash" || address.networkId !== 1 || address.paymentCredential._tag !== "ScriptHash" || ScriptHash.toHex(address.paymentCredential) !== FLIPR_HASHES["flipr-v2"])
        throw new Error("Flipr native purchase requires its exact mainnet hash-datum deployment.");
    const authenticated = authenticateDatum(input.datumCbor, input.datumHash), datum = parseFliprNativeDatum(authenticated.data);
    if (!datum)
        throw new Error("Unsupported Flipr v2 native purchase datum.");
    const asset = input.inputAssets[0];
    if (!number(input.inputLovelace) || input.inputAssets.length !== 1 || !asset || asset.unit !== datum.policyId + datum.assetName || asset.quantity !== "1" || ["000643b0", "0014df10", "001bc280"].some(prefix => datum.assetName.startsWith(prefix)))
        throw new Error("Flipr native buy requires exactly its source NFT.");
    return datum;
}
export function planFliprNativePurchase(input: FliprNativeOrderInput & {
    buyerAddress: string;
}): FliprNativeBuyPlan {
    const datum = authenticateFliprNativeOrder(input);
    return planFliprNativeBuy({ datum, sourceRef: input.sourceRef, inputLovelace: input.inputLovelace, inputAssets: input.inputAssets, buyerAddress: input.buyerAddress });
}
/** Current wire minima plus the exact native authorization receipt. The ADA
 * funding is distinct from raw priceAssets and excludes the returned escrow. */
export function normalizeFliprNativeBuy(plan: FliprNativeBuyPlan, protocol: ProtocolParameters, authorizationKey: string): FliprNativeBuyPlan {
    if (protocol.coinsPerUtxoByte <= 0n)
        throw new Error("Current minimum UTxO cost is unavailable.");
    if (plan.receipt)
        throw new Error("Regenerate the pure Flipr native plan before applying current minima.");
    if (authorizationKey === plan.requiredSigner)
        throw new Error("The private fee authorization key cannot be the buyer signatory.");
    const receipt = legacyFeeReceipt(authorizationKey, plan.sourceRef), payouts: FliprNativePayout[] = [];
    let total = 0n, nft = 0n;
    for (const source of plan.payouts) {
        const native = [...source.assets.map(asset => ({ ...asset }))];
        if (source.label === "NFT delivery")
            native.push({ unit: receipt.unit, quantity: "1" });
        let coins = source.lovelace;
        for (let attempt = 0; attempt < 8; attempt++) {
            let assets = Assets.fromLovelace(coins);
            for (const asset of native)
                assets = Assets.merge(assets, Assets.fromHexStrings(asset.unit.slice(0, 56), asset.unit.slice(56), BigInt(asset.quantity), 0n));
            const output = new TxOut.TransactionOutput({ address: Address.fromBech32(source.address), assets });
            const minimum = protocol.coinsPerUtxoByte * (160n + BigInt(TxOut.toCBORBytes(output).length));
            if (coins >= minimum)
                break;
            coins = minimum;
            if (attempt === 7)
                throw new Error("Flipr native output minimum did not converge.");
        }
        payouts.push({ ...source, lovelace: coins, assets: native });
        total += coins;
        if (source.label === "NFT delivery")
            nft += coins;
    }
    const funding = total - plan.sourceLovelace;
    if (funding < 0n || funding > max || nft > funding)
        throw new Error("Invalid Flipr native funding plan.");
    return { ...plan, payouts, receipt, nftDepositLovelace: nft, fundingLovelace: funding, priceLovelace: funding - nft };
}
