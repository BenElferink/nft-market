import { Data, DatumHash, ScriptHash } from "@evolution-sdk/evolution";
import { describe, expect, it } from "vitest";
import historical from "../test-fixtures/legacy-mainnet-witnesses.json";
import { bytesToHex, hexToBytes } from "./hex.ts";
import { FLIPR_FEE_KEY, FLIPR_HASHES, parseFliprPurchaseDatum, planFliprBuy, planFliprPurchase, type FliprProfile, type FliprPurchaseDatum, type FliprPurchaseInput } from "./flipr-purchase.ts";
import { scriptAddressFromHash } from "./scripts.ts";
import { planLegacyBuy } from "./legacy-market.ts";

const owner = "11".repeat(28), royaltyKey = "22".repeat(28), policyId = "33".repeat(28), extraFeeKey = "55".repeat(28), unit = policyId + "44";
const c = (index: number, fields: Data.Data[]) => new Data.Constr({ index: BigInt(index), fields });
function datum(profile: FliprProfile = "flipr-v1", price = 100_000_001n, royalty = 100n, extra = 0n): Data.Constr {
  const fields: Data.Data[] = [hexToBytes(owner), price, hexToBytes(policyId), hexToBytes("44"), hexToBytes(royaltyKey), royalty];
  if (profile === "flipr-v2") fields.push(new Uint8Array(), new Uint8Array(), hexToBytes(extraFeeKey), extra);
  return c(0, fields);
}
function input(profile: FliprProfile = "flipr-v1", raw = datum(profile)): FliprPurchaseInput {
  return { profile, sourceAddress: scriptAddressFromHash(ScriptHash.fromHex(FLIPR_HASHES[profile]), "mainnet"), network: "mainnet", datumType: "hash", datumCbor: Data.toCBORHex(raw), datumHash: DatumHash.toHex(Data.toDatumHash(raw)), inputLovelace: 2_000_000n, inputAssets: [{ unit, quantity: "1" }] };
}
function plan(d: FliprPurchaseDatum) { return planFliprBuy({ datum: d, inputLovelace: 2_000_000n, inputAssets: [{ unit, quantity: "1" }] }); }

describe("authenticated Flipr ADA purchase planning", () => {
  it("uses independently proven V1 rational ceilings without a one-ADA fee floor", () => {
    expect(planFliprPurchase(input())).toMatchObject({ nominalPrice: 100_000_001n, validatorSellerMinimum: 88_000_001n, sellerLovelace: 88_000_001n, royaltyLovelace: 10_000_001n, venueFeeLovelace: 2_000_001n, fixedVenueFeeLovelace: 2_000_001n, extraFeeLovelace: 0n, price: 100_000_003n });
    expect(planFliprPurchase(input("flipr-v1", datum("flipr-v1", 2_000_000n, 0n)))).toMatchObject({ price: 2_000_000n, sellerLovelace: 1_960_000n, venueFeeLovelace: 40_000n, royaltyLovelace: 0n });
  });
  it("uses V2 floor division and preserves the datum-selected fee split", () => {
    const settlement = planFliprPurchase(input("flipr-v2", datum("flipr-v2", 100_000_001n, 100n, 5n)));
    expect(settlement).toMatchObject({ nominalPrice: 100_000_001n, validatorSellerMinimum: 88_000_000n, sellerLovelace: 88_000_001n, royaltyLovelace: 10_000_000n, venueFeeLovelace: 2_000_000n, fixedVenueFeeLovelace: 1_500_000n, extraFeeLovelace: 500_000n, extraFeeKey, price: 100_000_001n });
    expect(settlement.payouts.map(p => p.label)).toEqual(["Seller", "Venue fee", "Venue fee", "Collection royalties", "Source escrow returned to owner"]);
    expect(settlement.payouts.at(-1)!.lovelace).toBe(2_000_000n);
  });
  it.each(["flipr-v1", "flipr-v2"] as const)("preserves %s source and buyer safeguards independently of validator weaknesses", profile => {
    const settlement = planFliprPurchase(input(profile));
    expect(settlement).toMatchObject({ requiresSourceNFT: true, requiresBuyerDelivery: true, requiresSingleSigner: true, aggroFeeSignerCompatible: false, requiresSingleScriptInput: true, forbidsInlineDatums: true, forbidsReferenceInputs: true });
    expect(settlement.redeemer).toEqual(c(0, []));
    for (const inputAssets of [[], [{ unit: policyId + "45", quantity: "1" }], [{ unit, quantity: "2" }], [{ unit, quantity: "01" }], [{ unit, quantity: "1" }, { unit: policyId + "45", quantity: "1" }]]) expect(() => planFliprPurchase({ ...input(profile), inputAssets })).toThrow(/datum NFT/);
  });
  it("folds aliased seller shares once and retains equal nonowner fee/royalty rows", () => {
    const d = parseFliprPurchaseDatum(datum("flipr-v2"), "flipr-v2")!;
    expect(plan({ ...d, owner: FLIPR_FEE_KEY, royaltyKey: FLIPR_FEE_KEY, extraFeeKey: FLIPR_FEE_KEY, extraFeeParameter: 5n })).toMatchObject({ price: d.price, sellerLovelace: d.price, venueFeeLovelace: 0n, royaltyLovelace: 0n });
    const sameRecipient = plan({ ...d, royaltyKey: FLIPR_FEE_KEY, extraFeeKey: FLIPR_FEE_KEY, extraFeeParameter: 5n });
    expect(sameRecipient.price).toBe(d.price);
    expect(sameRecipient.payouts.filter(p => p.label === "Venue fee")).toHaveLength(2);
  });
  it("rejects changed preimages, wrong deployments/networks and inline datums", () => {
    const original = input();
    for (const altered of [{ ...original, datumHash: "00".repeat(32) }, { ...original, profile: "flipr-v2" as const }, { ...original, network: "preprod" as const }, { ...original, datumType: "inline" as "hash" }]) expect(() => planFliprPurchase(altered)).toThrow();
  });
  it("recognizes the original authenticated recovery datums without changing their bytes", () => {
    for (const w of historical.witnesses.filter(w => w.profile.startsWith("flipr-"))) {
      const settlement = planFliprPurchase({ ...input(w.profile as FliprProfile), sourceAddress: w.source.address, datumCbor: w.datumCbor, datumHash: w.datumHash, inputLovelace: BigInt(w.source.lovelace), inputAssets: w.source.assets });
      expect(settlement.datum.owner).toBe(bytesToHex((Data.fromCBORHex(w.datumCbor) as Data.Constr).fields[0] as Uint8Array));
      expect(settlement.depositLovelace).toBe(BigInt(w.source.lovelace));
    }
  });
  it("rejects token prices, malformed ABIs, unsafe fee splits and unsupported purchase royalties", () => {
    for (const profile of ["flipr-v1", "flipr-v2"] as const) {
      const d = datum(profile);
      expect(parseFliprPurchaseDatum(c(1, [...d.fields]), profile)).toBeNull();
      expect(parseFliprPurchaseDatum(c(0, [...d.fields, 0n]), profile)).toBeNull();
      for (const [index, value] of [[0, new Uint8Array(27)], [1, 0n], [1, 1n << 64n], [3, new Uint8Array(33)], [5, -1n], [5, 981n]] as const) {
        const changed = [...d.fields]; changed[index] = value; expect(parseFliprPurchaseDatum(c(0, changed), profile)).toBeNull();
      }
    }
    for (const [index, value] of [[6, hexToBytes("aa".repeat(28))], [7, hexToBytes("01")], [8, new Uint8Array(27)], [9, -1n], [9, 21n]] as const) {
      const changed = [...datum("flipr-v2").fields]; changed[index] = value; expect(parseFliprPurchaseDatum(c(0, changed), "flipr-v2")).toBeNull();
    }
  });
  it("rejects forged pure terms, nonpositive proceeds, reference/FT tokens and uint64 overflow", () => {
    const d = parseFliprPurchaseDatum(datum(), "flipr-v1")!;
    for (const changed of [{ ...d, owner: "aa" }, { ...d, price: -1n }, { ...d, price: 0xffffffffffffffffn }, { ...d, extraFeeParameter: 1n }, { ...d, royaltyParameter: 980n }]) expect(() => plan(changed)).toThrow();
    for (const prefix of ["000643b0", "0014df10", "001bc280"]) expect(() => planFliprBuy({ datum: { ...d, assetName: prefix }, inputLovelace: 2_000_000n, inputAssets: [{ unit: policyId + prefix, quantity: "1" }] })).toThrow(/datum NFT/);
    expect(() => planFliprPurchase({ ...input(), inputLovelace: 0n })).toThrow(/source ADA/);
    const original = planFliprPurchase(input()).datum;
    expect(() => planLegacyBuy({ datum: { ...original, profile: "flipr-v2" }, inputLovelace: 2_000_000n, inputAssets: [{ unit, quantity: "1" }] })).toThrow(/Unsupported/);
  });
});
