import { Address, Assets, Data, TxOut } from "@evolution-sdk/evolution";
import { blake2b } from "@noble/hashes/blake2.js";
import type { ProtocolParameters } from "@evolution-sdk/evolution/sdk/provider/Provider";
import { describe, expect, it } from "vitest";
import { bytesToHex, hexToBytes } from "./hex.ts";
import { addressFromPaymentStake } from "./scripts.ts";
import { normalizeFliprNativeBuy, parseFliprNativeDatum, planFliprNativeBuy, planFliprNativePurchase } from "./flipr-native.ts";
import { FLIPR_FEE_KEY } from "./flipr-purchase.ts";
const c = (index: number, fields: Data.Data[]) => new Data.Constr({ index: BigInt(index), fields });
const buyer = addressFromPaymentStake("66".repeat(28), "77".repeat(28), "mainnet"), sourceAddress = "addr1w8cklyxvkfu4k9k9tevcnqsrk5fxc5rvw2fqwxfvjaswrrgzlu9dt", sourceRef = { txHash: "88".repeat(32), index: 0 };
const policy = "aa".repeat(28), unit = "33".repeat(28) + "44";
function fixture(name = "bb", quantity = 9007199254740993n) { const data = c(0, [hexToBytes("11".repeat(28)), quantity, hexToBytes("33".repeat(28)), hexToBytes("44"), hexToBytes("22".repeat(28)), 100n, hexToBytes(policy), name ? hexToBytes(name) : new Uint8Array(), hexToBytes("55".repeat(28)), 5n]); const datumCbor = Data.toCBORHex(data), datumHash = bytesToHex(blake2b(hexToBytes(datumCbor), { dkLen: 32 })); return { data, input: { profile: "flipr-v2" as const, sourceRef, sourceAddress, datumType: "hash" as const, datumCbor, datumHash, inputLovelace: 2000000n, inputAssets: [{ unit, quantity: "1" }], buyerAddress: buyer, network: "mainnet" as const } }; }
describe("Flipr v2 exact native payment helper", () => {
    it("supports zero seller token proceeds when royalty plus fee consumes the exact price", () => { const d = parseFliprNativeDatum(fixture("bb", 1000n).data)!; const plan = planFliprNativeBuy({ datum: { ...d, royaltyParameter: 980n }, sourceRef, inputLovelace: 2000000n, inputAssets: [{ unit, quantity: "1" }], buyerAddress: buyer }); expect(plan.quantity).toBe(1000n); expect(plan.sellerQuantity).toBe(0n); expect(plan.royaltyQuantity).toBe(980n); expect(plan.payouts.some(p => p.label === "Seller")).toBe(false); expect(plan.payouts.some(p => p.label === "Source escrow returned to owner")).toBe(true); });
    it.each(["bb", ""])("preserves named/empty raw native quantity and full source Value (%s)", name => {
        const { input } = fixture(name), plan = planFliprNativePurchase(input);
        expect(plan).toMatchObject({ priceLovelace: 0n, nativePrice: { policyId: policy, assetName: name, quantity: "9007199254740993", anyToken: false }, priceAssets: [{ unit: policy + name, quantity: "9007199254740993" }], fixedVenueFeeQuantity: 135107988821114n, extraFeeQuantity: 45035996273704n, royaltyQuantity: 900719925474099n, requiresSingleSigner: true, requiresSingleScriptInput: true, forbidsInlineDatums: true, forbidsReferenceInputs: true, requiresSourceNFT: true, requiresBuyerDelivery: true, requiresFeeReceipt: true });
        expect(plan.payouts.find(p => p.label === "Source escrow returned to owner")).toMatchObject({ lovelace: 2000000n, assets: [] });
        expect(plan.payouts.find(p => p.label === "NFT delivery")).toMatchObject({ address: buyer, assets: [{ unit, quantity: "1" }] });
    });
    it("normalizes every native payout and source refund, binding the native fee receipt to NFT delivery", () => {
        const { input } = fixture(), pure = planFliprNativePurchase(input), protocol = { coinsPerUtxoByte: 4310n } as ProtocolParameters, plan = normalizeFliprNativeBuy(pure, protocol, "ab".repeat(28));
        expect(() => normalizeFliprNativeBuy(plan, protocol, "ab".repeat(28))).toThrow(/pure Flipr/);
        expect(() => normalizeFliprNativeBuy(pure, protocol, pure.requiredSigner)).toThrow(/buyer signatory/);
        expect(pure.priceLovelace).toBe(0n);
        expect(plan.priceLovelace).toBeGreaterThan(0n);
        expect(plan.priceLovelace).toBeLessThan(10000000n);
        expect(plan.fundingLovelace).toBe(plan.priceLovelace + plan.nftDepositLovelace);
        for (const payout of plan.payouts) {
            let assets = Assets.fromLovelace(payout.lovelace);
            for (const asset of payout.assets)
                assets = Assets.merge(assets, Assets.fromHexStrings(asset.unit.slice(0, 56), asset.unit.slice(56), BigInt(asset.quantity), 0n));
            const out = new TxOut.TransactionOutput({ address: Address.fromBech32(payout.address), assets });
            expect(payout.lovelace).toBeGreaterThanOrEqual(4310n * (160n + BigInt(TxOut.toCBORBytes(out).length)));
        }
        expect(plan.payouts.find(p => p.label === "NFT delivery")?.assets).toEqual([{ unit, quantity: "1" }, { unit: plan.receipt!.unit, quantity: "1" }]);
        expect(plan.payouts.find(p => p.label === "Source escrow returned to owner")!.lovelace).toBeGreaterThanOrEqual(2000000n);
        expect(() => normalizeFliprNativeBuy(pure, { coinsPerUtxoByte: 0n } as ProtocolParameters, "ab".repeat(28))).toThrow(/minimum UTxO/);
    });
    it("rejects wrong source identity, malformed raw terms, owner self-purchase and non-NFT sources", () => {
        const { input, data } = fixture();
        for (const changed of [{ ...input, datumHash: "00".repeat(32) }, { ...input, sourceAddress: buyer }, { ...input, inputAssets: [{ unit, quantity: "2" }] }, { ...input, inputAssets: [{ unit, quantity: "1" }, { unit: policy, quantity: "0" }] }, { ...input, buyerAddress: addressFromPaymentStake("11".repeat(28), null, "mainnet") }])
            expect(() => planFliprNativePurchase(changed)).toThrow();
        for (const [index, value] of [[1, 0n], [5, 981n], [9, 21n], [6, new Uint8Array()], [7, hexToBytes("ff".repeat(33))]] as const) {
            const fields = [...data.fields];
            fields[index] = value;
            expect(parseFliprNativeDatum(c(0, fields))).toBeNull();
        }
        const parsed = parseFliprNativeDatum(data)!;
        expect(() => planFliprNativeBuy({ datum: { ...parsed, paymentAssetName: "f" }, sourceRef, inputLovelace: 2000000n, inputAssets: [{ unit, quantity: "1" }], buyerAddress: buyer })).toThrow(/terms/);
    });
    it("retains exact nominal native price under owner/fee/royalty aliases and tiny integer floors", () => {
        const parsed = parseFliprNativeDatum(fixture("", 1001n).data)!;
        for (const d of [parsed, { ...parsed, owner: FLIPR_FEE_KEY }, { ...parsed, owner: parsed.extraFeeKey }, { ...parsed, owner: parsed.royaltyKey }, { ...parsed, extraFeeKey: FLIPR_FEE_KEY, royaltyKey: FLIPR_FEE_KEY }, { ...parsed, owner: FLIPR_FEE_KEY, extraFeeKey: FLIPR_FEE_KEY, royaltyKey: FLIPR_FEE_KEY }]) {
            const plan = planFliprNativeBuy({ datum: d, sourceRef, inputLovelace: 2000000n, inputAssets: [{ unit, quantity: "1" }], buyerAddress: buyer });
            expect(plan.quantity).toBe(1001n);
            expect(plan.priceAssets[0]!.quantity).toBe("1001");
            expect(plan.payouts.filter(p => p.assets.some(a => a.unit === policy)).reduce((sum, p) => sum + BigInt(p.assets[0]!.quantity), 0n)).toBe(1001n);
        }
    });
});
