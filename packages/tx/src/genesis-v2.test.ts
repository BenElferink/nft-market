import { marketProfileById } from "@aggro/types";
import { Data, KeyHash, ScriptHash, Transaction, TransactionHash } from "@evolution-sdk/evolution";
import { blake2b } from "@noble/hashes/blake2.js";
import { describe, expect, it } from "vitest";
import historical from "../test-fixtures/genesis-v2-mainnet.json";
import { authenticateDatum, datumWitnessPreimages } from "./datum-witness.ts";
import { bytesToHex, hexToBytes } from "./hex.ts";
import { decodeLegacyMarketDatum, legacyMarketRedeemer, parseLegacyMarketDatum, planLegacyBuy } from "./legacy-market.ts";

const c = (fields: Data.Data[]) => new Data.Constr({ index: 0n, fields });
const owner = "11".repeat(28), fee = "22".repeat(28), policy = "aa".repeat(28), unit = policy + "41";
function datum(price = 100_000_001n, denominator = 400n, feeKey = fee) {
  return c([hexToBytes(policy), hexToBytes("41"), price, hexToBytes(owner), denominator, hexToBytes(feeKey)]);
}
function plan(price = 100_000_001n, denominator = 400n, feeKey = fee) {
  return planLegacyBuy({ datum: parseLegacyMarketDatum(datum(price, denominator, feeKey), "genesis-v2")!, inputLovelace: 1_814_813n, inputAssets: [{ unit, quantity: "1" }] });
}

describe("Genesis v2 exact six-field deployment", () => {
  it("authenticates observed buy/cancel raw body IDs, deployed witness, original datum and authority", () => {
    for (const record of historical.transactions) {
      expect(bytesToHex(blake2b(Transaction.extractBodyBytes(hexToBytes(record.cbor)), { dkLen: 32 }))).toBe(record.txHash);
      const tx = Transaction.fromCBORHex(record.cbor);
      expect(tx.isValid && record.validContract).toBe(true);
      expect(tx.witnessSet.plutusV1Scripts).toHaveLength(1);
      expect(ScriptHash.toHex(ScriptHash.fromScript(tx.witnessSet.plutusV1Scripts![0]!))).toBe(record.scriptHash);
      expect(tx.body.requiredSigners?.map(key => KeyHash.toHex(key))).toEqual(record.requiredSigners);
      expect(tx.body.inputs.some(input => TransactionHash.toHex(input.transactionId) === record.source.txHash && input.index === BigInt(record.source.index))).toBe(true);
      expect(datumWitnessPreimages(record.cbor)).toEqual([record.datumCbor]);
      expect(authenticateDatum(record.datumCbor, record.datumHash).cbor).toBe(record.datumCbor);
      expect(decodeLegacyMarketDatum(record.datumCbor, "genesis-v2")?.sale?.royaltyParameter).toBe(0n);
      const redeemers = tx.witnessSet.redeemers!.toArray();
      expect(redeemers).toHaveLength(1);
      expect(Data.toCBORHex(redeemers[0]!.data)).toBe(Data.toCBORHex(Data.fromCBORHex(record.redeemerCbor)));
    }
  });

  it("rejects v3 trailing fields, missing fields, wrong types and nonpositive denominators", () => {
    const original = datum();
    for (const fields of [original.fields.slice(0, 5), [...original.fields, 200n, hexToBytes(fee)], ...[2, 4].flatMap(index => [0n, -1n, 0x1_0000_0000_0000_0000n].map(value => original.fields.map((field, i) => i === index ? value : field))), original.fields.map((field, i) => i === 3 ? new Uint8Array(27) : field), original.fields.map((field, i) => i === 1 ? 1n : field)]) {
      expect(parseLegacyMarketDatum(c(fields), "genesis-v2")).toBeNull();
    }
    expect(parseLegacyMarketDatum(original, "genesis-v3")).toBeNull();
    for (const profile of ["genesis-v1", "genesis-v4"] as const) {
      expect(legacyMarketRedeemer(profile, "cancel").index).toBe(1n);
      expect(marketProfileById(profile)!.actions.migrate).toBe(false);
      expect(() => legacyMarketRedeemer(profile, "accept")).toThrow(/no native offer/);
    }
    expect(legacyMarketRedeemer("genesis-v2", "buy").index).toBe(0n);
    expect(legacyMarketRedeemer("genesis-v2", "cancel").index).toBe(1n);
    for (const action of ["fill", "accept"] as const) expect(() => legacyMarketRedeemer("genesis-v2", action)).toThrow(/unverified/);
  });

  it("uses inverse integer fees, no royalties, exact source refunds and one-ADA floors", () => {
    expect(plan()).toMatchObject({ nominalPrice: 100_000_001n, price: 100_000_001n, sellerLovelace: 97_500_001n, venueFeeLovelace: 2_500_000n, royaltyLovelace: 0n, depositLovelace: 1_814_813n });
    expect(plan(1_000_000n)).toMatchObject({ price: 2_000_000n, sellerLovelace: 1_000_000n, venueFeeLovelace: 1_000_000n, royaltyLovelace: 0n });
    expect(plan().payouts.find(payout => payout.label === "Source escrow returned to owner")?.lovelace).toBe(1_814_813n);
    expect(plan().payouts.some(payout => payout.label === "Collection royalties")).toBe(false);
  });

  it("enforces the separate two-ADA total for coincident fee/seller, including extreme denominators", () => {
    expect(plan(1_000_000n, 400n, owner)).toMatchObject({ price: 2_000_000n, sellerLovelace: 2_000_000n, venueFeeLovelace: 0n });
    expect(plan(100_000_001n, 1n, owner)).toMatchObject({ price: 1_000_000_010n, sellerLovelace: 1_000_000_010n, venueFeeLovelace: 0n });
    expect(() => plan(0xffff_ffff_ffff_ffffn, 1n)).toThrow(/positive ADA/);
    const parsed = parseLegacyMarketDatum(datum(), "genesis-v2")!;
    expect(() => planLegacyBuy({ datum: { ...parsed, sale: { ...parsed.sale!, royaltyKey: fee, royaltyParameter: 200n } }, inputLovelace: 1_814_813n, inputAssets: [{ unit, quantity: "1" }] })).toThrow(/parameters/);
  });
});
