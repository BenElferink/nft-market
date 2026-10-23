import { Data } from "@evolution-sdk/evolution";
import { blake2b } from "@noble/hashes/blake2.js";
import { describe, expect, it } from "vitest";
import historical from "../test-fixtures/jab-legacy-mainnet.json";
import { JAB_LEGACY_HASH, JAB_LEGACY_TREASURY_ADDRESS, JAB_LEGACY_TREASURY_PAYMENT, JAB_LEGACY_TREASURY_STAKE, jabLegacyRedeemer, parseJabLegacyDatum, parseJabLegacyRecoveryDatum, planJabLegacyBuy, planJabLegacyPurchase, planJabLegacyRecovery, type JabLegacySource } from "./jab-legacy.ts";
import { jabAddressData, jabAddressFromBech32 } from "./jab-market.ts";
import { decodeDatumCbor } from "./datum-codec.ts";
import { bytesToHex, hexToBytes } from "./hex.ts";
import { addressFromPaymentStake, scriptAddressFromHash } from "./scripts.ts";
import { ScriptHash } from "@evolution-sdk/evolution";

const seller = addressFromPaymentStake("11".repeat(28), "22".repeat(28), "mainnet"), royalty = addressFromPaymentStake("55".repeat(28), "66".repeat(28), "mainnet");
const unit = "33".repeat(28) + "44", assets = [{ unit, quantity: "1" }];
const c = (index: bigint, fields: Data.Data[]) => new Data.Constr({ index, fields });
function datum(price = 100_000_000n, bps: bigint | null = 500n, owner = seller, recipient = royalty): Data.Constr {
  return c(0n, [jabAddressData(jabAddressFromBech32(owner)), price, c(0n, [hexToBytes(unit.slice(0, 56)), hexToBytes(unit.slice(56))]), bps === null ? c(1n, []) : c(0n, [c(0n, [bps, jabAddressData(jabAddressFromBech32(recipient))])])]);
}
function source(data = datum(), extraAssets = assets): JabLegacySource {
  const raw = Data.toCBORHex(data);
  return { sourceAddress: scriptAddressFromHash(ScriptHash.fromHex(JAB_LEGACY_HASH), "mainnet"), datumType: "hash", datumCbor: raw, datumHash: bytesToHex(blake2b(hexToBytes(raw), { dkLen: 32 })), network: "mainnet", inputLovelace: 2_000_000n, inputAssets: extraAssets };
}
const buy = (price = 100_000_000n, bps: bigint | null = 500n) => planJabLegacyPurchase(source(datum(price, bps)));

describe("exact JOB legacy V1 purchase economics", () => {
  it.each([
    [2_000_000n, null, 0n, 0n, 2_000_000n],
    [49_999_999n, null, 0n, 0n, 49_999_999n],
    [50_000_000n, null, 1_000_000n, 0n, 49_000_000n],
    [50_000_050n, null, 1_000_001n, 0n, 49_000_049n],
    [100_000_001n, 500n, 2_000_000n, 5_000_000n, 93_000_001n],
    [100_000_000n, 99n, 2_000_000n, 0n, 98_000_000n],
    [100_000_000n, 100n, 2_000_000n, 1_000_000n, 97_000_000n],
  ] as const)("uses threshold waiver and integer division for price %s / royalty %s", (price, bps, fee, royaltyPaid, net) => {
    const plan = buy(price, bps);
    expect(plan.price).toBe(price); expect(plan.nominalPrice).toBe(price);
    expect(plan.venueFeeLovelace).toBe(fee); expect(plan.royaltyLovelace).toBe(royaltyPaid); expect(plan.sellerLovelace).toBe(net);
    expect(plan.sellerPayoutLovelace).toBe(net + 2_000_000n);
    expect(plan.payouts.filter(p => p.address === seller)).toEqual([{ address: seller, lovelace: net + 2_000_000n, label: "Seller" }]);
    expect(plan.payouts.reduce((n, p) => n + p.lovelace, 0n)).toBe(price + plan.depositLovelace);
    expect(new Set(plan.payouts.map(p => p.address)).size).toBe(plan.payouts.length);
    expect(plan).toMatchObject({ combinesSellerAndEscrow: true, requiresUniquePayoutAddresses: true, forbidsPubkeyOutputDatums: true, requiresSourceNFT: true, requiresBuyerDelivery: true, requiresSingleScriptInput: true, forbidsInlineDatums: true, forbidsReferenceInputs: true, requiresSingleSigner: true, aggroFeeSignerCompatible: false, programAllowsAdditionalSigners: true });
  });
  it("retains incidental raw escrow without changing named NFT merchandise or economics",()=>{const p=planJabLegacyPurchase(source(datum(),[...assets,{unit:"aa".repeat(28),quantity:"18446744073709551615"}]));expect(p.incidentalAssets).toEqual([{unit:"aa".repeat(28),quantity:"18446744073709551615"}]);expect(p.price).toBe(100000000n);expect(p.datum.sale.policyId+p.datum.sale.assetName).toBe(unit);});
  it("pins one full treasury address rather than interpreting its two keys as two recipients", () => {
    expect(JAB_LEGACY_TREASURY_ADDRESS).toBe(addressFromPaymentStake(JAB_LEGACY_TREASURY_PAYMENT, JAB_LEGACY_TREASURY_STAKE, "mainnet"));
    expect(buy().payouts.find(p => p.label === "Venue fee")?.address).toBe(JAB_LEGACY_TREASURY_ADDRESS);
  });
  it("waives only exact full self-royalty and retains self-owned treasury fee in seller net", () => {
    const self = planJabLegacyPurchase(source(datum(100_000_000n, 500n, seller, seller)));
    expect(self.royaltyLovelace).toBe(0n); expect(self.sellerLovelace).toBe(98_000_000n);
    const differentStake = addressFromPaymentStake("11".repeat(28), "99".repeat(28), "mainnet");
    const distinct = planJabLegacyPurchase(source(datum(100_000_000n, 500n, seller, differentStake)));
    expect(distinct.royaltyLovelace).toBe(5_000_000n); expect(distinct.payouts.find(p => p.address === differentStake)?.lovelace).toBe(5_000_000n);
    const treasurySeller = planJabLegacyPurchase(source(datum(100_000_000n, 500n, JAB_LEGACY_TREASURY_ADDRESS)));
    expect(treasurySeller.venueFeeLovelace).toBe(0n); expect(treasurySeller.sellerLovelace).toBe(95_000_000n);
    expect(treasurySeller.payouts.filter(p => p.address === JAB_LEGACY_TREASURY_ADDRESS)).toHaveLength(1);
  });
  it("sums royalty and venue obligations sharing one full treasury output", () => {
    const plan = planJabLegacyPurchase(source(datum(100_000_000n, 500n, seller, JAB_LEGACY_TREASURY_ADDRESS)));
    expect(plan.venueFeeLovelace).toBe(2_000_000n); expect(plan.royaltyLovelace).toBe(5_000_000n);
    expect(plan.payouts.filter(p => p.address === JAB_LEGACY_TREASURY_ADDRESS)).toEqual([{ address: JAB_LEGACY_TREASURY_ADDRESS, lovelace: 7_000_000n, label: "Venue fee" }]);
  });
  it("rejects source mismatch, malformed values, zero/negative price and unsafe royalty", () => {
    for (const price of [0n, -1n, 0x10000000000000000n]) expect(() => planJabLegacyPurchase(source(datum(price)))).toThrow();
    for (const bps of [-1n, 10001n, 10000n]) expect(() => buy(100_000_000n, bps)).toThrow();
    for (const rows of [[], [{ unit, quantity: "2" }], [{ unit, quantity: "01" }], [{ unit: unit.slice(0, -2) + "45", quantity: "1" }]]) expect(() => planJabLegacyPurchase(source(datum(), rows))).toThrow();
    const plan = buy();
    expect(() => planJabLegacyBuy({ datum: { ...plan.datum, owner: "99".repeat(28) }, inputLovelace: 2_000_000n, inputAssets: assets })).toThrow(/mismatch/);
    expect(() => planJabLegacyBuy({ datum: { ...plan.datum, sale: { ...plan.datum.sale, feeParameter: 250n } }, inputLovelace: 2_000_000n, inputAssets: assets })).toThrow(/parameters/);
    expect(() => planJabLegacyBuy({ datum: plan.datum, inputLovelace: 0xffffffffffffffffn, inputAssets: assets })).toThrow(/proceeds/);
  });
});

describe("minimal JOB legacy owner recovery", () => {
  it("recovers complete real source value for typed nonstandard economic terms and pointer stake", () => {
    const original = datum(), f = [...original.fields];
    f[1] = -1n; f[2] = c(0n, [new Uint8Array([1]), new Uint8Array()]); f[3] = c(0n, [c(0n, [-100n, jabAddressData(jabAddressFromBech32(royalty))])]);
    f[0] = c(0n, [c(0n, [hexToBytes("11".repeat(28))]), c(0n, [c(1n, [1n, 2n, 3n])])]);
    const weird = c(0n, f), actual = [...assets, { unit: "aa".repeat(28), quantity: "7" }];
    expect(parseJabLegacyDatum(weird)).toBeNull();
    expect(parseJabLegacyRecoveryDatum(weird)).toMatchObject({ owner: "11".repeat(28), sale: null });
    const recovered = planJabLegacyRecovery({ ...source(weird, actual), ownerAddress: seller });
    expect(recovered.inputAssets).toEqual(actual); expect(recovered.inputLovelace).toBe(2_000_000n);
    expect(recovered.refundAddress).toBe(seller); expect(recovered.migration).toBe("two-step"); expect(recovered.forbidsPubkeyOutputDatums).toBe(true);
    expect(recovered.inputAssets).not.toBe(actual);
    expect(() => planJabLegacyPurchase(source(weird, actual))).toThrow();
  });
  it("rejects a stake-only owner, wrong deployment/network/hash and malformed typed datum", () => {
    const original = source(), wrongOwner = addressFromPaymentStake("22".repeat(28), null, "mainnet");
    expect(() => planJabLegacyRecovery({ ...original, ownerAddress: wrongOwner })).toThrow(/payment key/);
    for (const changed of [{ ...original, network: "preprod" as const }, { ...original, datumHash: "00".repeat(32) }, { ...original, datumType: "inline" as unknown as "hash" }, { ...original, sourceAddress: seller }]) expect(() => planJabLegacyRecovery({ ...changed, ownerAddress: seller })).toThrow();
    expect(parseJabLegacyRecoveryDatum(c(0n, [...datum().fields, 0n]))).toBeNull();
    expect(parseJabLegacyRecoveryDatum(c(0n, [datum().fields[0]!, new Uint8Array(), datum().fields[2]!, datum().fields[3]!]))).toBeNull();
    expect(() => jabLegacyRedeemer("accept-offer")).toThrow(/no native offer/); expect(() => jabLegacyRedeemer("cancel-offer")).toThrow(/no native offer/);
    expect(jabLegacyRedeemer("buy")).toEqual(c(0n, [])); expect(jabLegacyRedeemer("cancel")).toEqual(c(1n, []));
  });
  it.each(historical.witnesses)("authenticates original generic constructor wire for $txHash", witness => {
    const parsed = parseJabLegacyRecoveryDatum(decodeDatumCbor(witness.datumCbor));
    expect(parsed).not.toBeNull();
    const input: JabLegacySource = { ...witness.source, sourceAddress: witness.source.address, datumType: "hash", datumCbor: witness.datumCbor, datumHash: witness.datumHash, inputLovelace: BigInt(witness.source.lovelace), inputAssets: witness.source.assets, network: "mainnet" };
    const recovered = planJabLegacyRecovery({ ...input, ownerAddress: addressFromPaymentStake(parsed!.owner, null, "mainnet") });
    expect(recovered.inputAssets).toEqual(witness.source.assets); expect(witness.validContract).toBe(true);
    expect(() => planJabLegacyPurchase(input)).not.toThrow();
    expect(() => planJabLegacyRecovery({ ...input, datumCbor: Data.toCBORHex(decodeDatumCbor(input.datumCbor)), ownerAddress: recovered.refundAddress })).toThrow(/hash/);
  });
});
