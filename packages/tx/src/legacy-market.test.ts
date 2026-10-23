import { Data, PlutusV1, ScriptHash } from "@evolution-sdk/evolution";
import { describe, expect, it } from "vitest";
import deployments from "../test-fixtures/legacy-deployments.json";
import historical from "../test-fixtures/legacy-mainnet-witnesses.json";
import { authenticateDatum } from "./datum-witness.ts";
import { hexToBytes } from "./hex.ts";
import { addressFromPaymentStake, scriptAddressFromHash } from "./scripts.ts";
import { LEGACY_JPG_FEE_KEY, LEGACY_MARKET_HASHES, decodeLegacyMarketDatum, legacyMarketProfileForAddress, legacyMarketRedeemer, parseLegacyMarketDatum, planLegacyBuy, planLegacyRecovery, type LegacyMarketProfile, type LegacyRecoveryInput } from "./legacy-market.ts";

const c = (index: number, fields: Data.Data[] = []) => new Data.Constr({ index: BigInt(index), fields });
const key = (byte: string) => byte.repeat(28), owner = key("11"), royalty = key("33"), policy = key("aa"), unit = policy + "41";
function sale(profile: "jpg-legacy-buysell" | "genesis-v3", price = 100_000_000n, royaltyParameter = 50n) {
  return profile === "jpg-legacy-buysell" ? c(0, [hexToBytes(owner), price, hexToBytes(policy), hexToBytes("41"), hexToBytes(royalty), royaltyParameter]) : c(0, [hexToBytes(policy), hexToBytes("41"), price, hexToBytes(owner), 400n, hexToBytes(LEGACY_JPG_FEE_KEY), royaltyParameter, hexToBytes(royalty)]);
}
function historicalInput(w: typeof historical.witnesses[number]): LegacyRecoveryInput {
  const profile = w.profile as LegacyMarketProfile, datum = decodeLegacyMarketDatum(w.datumCbor, profile)!;
  return { profile, sourceAddress: w.source.address, datumType: "hash", datumCbor: w.datumCbor, datumHash: w.datumHash, inputLovelace: BigInt(w.source.lovelace), inputAssets: w.source.assets, ownerAddress: addressFromPaymentStake(datum.owner, key("77"), "mainnet"), network: "mainnet" };
}

describe("versioned legacy deployment and raw datum evidence", () => {
  it.each(deployments.profiles)("authenticates exact mainnet $id program bytes", deployment => {
    expect(ScriptHash.toHex(ScriptHash.fromScript(new PlutusV1.PlutusV1({ bytes: hexToBytes(deployment.cbor) })))).toBe(deployment.paymentHash);
    expect(LEGACY_MARKET_HASHES[deployment.id as LegacyMarketProfile]).toBe(deployment.paymentHash);
  });
  it.each(historical.witnesses)("decodes and authenticates $profile original mainnet preimage", w => {
    expect(w.validContract).toBe(true);
    expect(authenticateDatum(w.datumCbor, w.datumHash).cbor).toBe(w.datumCbor);
    const datum = decodeLegacyMarketDatum(w.datumCbor, w.profile as LegacyMarketProfile);
    expect(datum).not.toBeNull();
    expect(legacyMarketProfileForAddress(w.source.address, "mainnet")).toBe(w.profile);
    expect(decodeLegacyMarketDatum(w.datumCbor, w.profile as LegacyMarketProfile, "preprod")).toBeNull();
  });
  it("does not attach a known ABI to other versions, networks or arbitrary source hashes", () => {
    expect(parseLegacyMarketDatum(sale("genesis-v3"), "genesis-v2" as LegacyMarketProfile)).toBeNull();
    expect(legacyMarketProfileForAddress(scriptAddressFromHash(ScriptHash.fromHex(key("ab")), "mainnet"), "mainnet")).toBeNull();
    expect(legacyMarketProfileForAddress(historical.witnesses[0]!.source.address, "preprod")).toBeNull();
    expect(() => legacyMarketRedeemer("cnft-v3-direct", "buy")).toThrow(/unverified/);
    expect(legacyMarketRedeemer("flipr-v2", "buy").index).toBe(0n);
    expect(() => legacyMarketRedeemer("flipr-v2", "accept")).toThrow(/unverified/);
    expect(() => legacyMarketRedeemer("cnft-v2", "close" as "cancel")).toThrow(/Unsupported/);
  });
  it.each(historical.witnesses)("rejects wrong constructors, arity and owner bytes for $profile", w => {
    const data = Data.fromCBORHex(w.datumCbor) as Data.Constr, profile = w.profile as LegacyMarketProfile;
    expect(parseLegacyMarketDatum(c(1, [...data.fields]), profile)).toBeNull();
    expect(parseLegacyMarketDatum(c(0, [...data.fields, 0n]), profile)).toBeNull();
    const bad = [...data.fields], ownerIndex = profile.startsWith("genesis-") ? 3 : 0;
    bad[ownerIndex] = new Uint8Array(27);
    expect(parseLegacyMarketDatum(c(0, bad), profile)).toBeNull();
  });
  it("accepts empty token names as bytes and rejects text, negative prices and out-of-range royalties", () => {
    const data = sale("jpg-legacy-buysell"), f = [...data.fields]; f[3] = new Uint8Array();
    expect(parseLegacyMarketDatum(c(0, f), "jpg-legacy-buysell")?.sale?.assetName).toBe("");
    for (const [index, value] of [[1, -1n], [5, 1001n], [3, 41n]] as const) {
      const changed = [...data.fields]; changed[index] = value as Data.Data;
      expect(parseLegacyMarketDatum(c(0, changed), "jpg-legacy-buysell")).toBeNull();
    }
  });
  it("rejects negative and duplicate semantic DirectSale Value keys", () => {
    const w = historical.witnesses.find(w => w.profile === "cnft-v3-direct")!, original = Data.fromCBORHex(w.datumCbor) as Data.Constr;
    for (const value of [new Map<Data.Data, Data.Data>([[new Uint8Array(), new Map([[new Uint8Array(), -1n]])]]), new Map<Data.Data, Data.Data>([[new Uint8Array(), new Map([[new Uint8Array(), 1n]])], [new Uint8Array(), new Map([[new Uint8Array(), 1n]])]])]) {
      const f = [...original.fields]; f[1] = [c(0, [hexToBytes(owner), value])];
      expect(parseLegacyMarketDatum(c(0, f), "cnft-v3-direct")).toBeNull();
    }
  });
});

describe("legacy owner recovery retains the complete source value", () => {
  it.each(historical.witnesses)("returns $profile source ADA and assets to the exact owner wallet", w => {
    const input = historicalInput(w), plan = planLegacyRecovery(input);
    expect(plan.refundAddress).toBe(input.ownerAddress);
    expect(plan.inputLovelace).toBe(input.inputLovelace);
    expect(plan.inputAssets).toEqual(input.inputAssets);
    expect(plan).toMatchObject({ requiresSingleSigner: true, requiresSingleScriptInput: true, forbidsInlineDatums: true, forbidsReferenceInputs: true, migration: "two-step", requiresOwnerInput: w.profile === "cnft-v2" });
    expect(plan.redeemer.index).toBe(["jpg-legacy-buysell", "genesis-v2", "genesis-v3", "flipr-v1", "flipr-v2"].includes(w.profile) ? 1n : 0n);
  });
  it("preserves extra assets, quantities and empty names during recovery", () => {
    const input = historicalInput(historical.witnesses.find(w => w.profile === "jpg-legacy-buysell")!);
    input.inputAssets = [{ unit: policy, quantity: "17" }, { unit, quantity: "3" }];
    expect(planLegacyRecovery(input).inputAssets).toEqual(input.inputAssets);
  });
  it("rejects an unowned destination, changed original datum, inline source or duplicate/invalid value", () => {
    const input = historicalInput(historical.witnesses.find(w => w.profile === "jpg-legacy-buysell")!);
    expect(() => planLegacyRecovery({ ...input, ownerAddress: addressFromPaymentStake(key("99"), null, "mainnet") })).toThrow(/owner/);
    expect(() => planLegacyRecovery({ ...input, datumCbor: Data.toCBORHex(sale("jpg-legacy-buysell")) })).toThrow(/hash/);
    expect(() => planLegacyRecovery({ ...input, datumType: "inline" as "hash" })).toThrow(/hash-datum/);
    for (const assets of [[{ unit, quantity: "0" }], [{ unit, quantity: "1" }, { unit, quantity: "1" }], [{ unit: "aa", quantity: "1" }]]) expect(() => planLegacyRecovery({ ...input, inputAssets: assets })).toThrow(/asset/);
  });
});

describe("pure V1 buy mathematics preserve one body required signer", () => {
  function plan(profile: "jpg-legacy-buysell" | "genesis-v3", price: bigint, royaltyParameter: bigint) {
    return planLegacyBuy({ datum: parseLegacyMarketDatum(sale(profile, price, royaltyParameter), profile)!, inputLovelace: 2_000_000n, inputAssets: [{ unit, quantity: "1" }] });
  }
  it("retains JPG's zero-royalty validator floor while paying the seller the full nominal net", () => {
    const result = plan("jpg-legacy-buysell", 100_000_000n, 0n);
    expect(result).toMatchObject({ nominalPrice: 100_000_000n, price: 100_000_000n, validatorSellerMinimum: 97_000_000n, sellerLovelace: 98_000_000n, royaltyLovelace: 0n, venueFeeLovelace: 2_000_000n, depositLovelace: 2_000_000n, requiresSingleSigner: true, aggroFeeSignerCompatible: false });
  });
  it("rounds fractional JPG rational inequalities upward without underpaying any recipient", () => {
    expect(plan("jpg-legacy-buysell", 100_000_001n, 25n)).toMatchObject({ venueFeeLovelace: 2_000_001n, royaltyLovelace: 2_500_001n, validatorSellerMinimum: 95_500_001n, sellerLovelace: 95_500_001n, price: 100_000_003n });
  });
  it("uses Genesis inverse denominators, integer floors and one-ADA payout floors", () => {
    expect(plan("genesis-v3", 100_000_001n, 200n)).toMatchObject({ venueFeeLovelace: 2_500_000n, royaltyLovelace: 5_000_000n, sellerLovelace: 92_500_001n, price: 100_000_001n });
    expect(plan("genesis-v3", 1_000_000n, 0n)).toMatchObject({ venueFeeLovelace: 1_000_000n, royaltyLovelace: 0n, sellerLovelace: 1_000_000n, price: 2_000_000n });
  });
  it("includes seller fee shares without charging twice and rejects wrong or unproven NFTs", () => {
    const datum = parseLegacyMarketDatum(sale("jpg-legacy-buysell"), "jpg-legacy-buysell")!;
    expect(planLegacyBuy({ datum: { ...datum, owner: LEGACY_JPG_FEE_KEY }, inputLovelace: 2_000_000n, inputAssets: [{ unit, quantity: "1" }] })).toMatchObject({ sellerLovelace: 95_000_000n, venueFeeLovelace: 0n, royaltyLovelace: 5_000_000n, price: 100_000_000n });
    expect(() => planLegacyBuy({ datum, inputLovelace: 2_000_000n, inputAssets: [{ unit: policy + "42", quantity: "1" }] })).toThrow(/datum NFT/);
    expect(() => planLegacyBuy({ datum: { profile: "cnft-v3-direct", owner, sale: null }, inputLovelace: 2_000_000n, inputAssets: [{ unit, quantity: "1" }] })).toThrow(/unverified/);
  });
});
