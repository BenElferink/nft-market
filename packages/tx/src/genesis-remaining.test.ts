import { Data, KeyHash, ScriptHash, Transaction, TransactionHash } from "@evolution-sdk/evolution";
import { blake2b } from "@noble/hashes/blake2.js";
import { describe, expect, it } from "vitest";
import historical from "../test-fixtures/genesis-remaining-mainnet.json";
import deployments from "../test-fixtures/genesis-remaining-deployments.json";
import { authenticateDatum, datumWitnessPreimages } from "./datum-witness.ts";
import { bytesToHex, hexToBytes } from "./hex.ts";
import { GENESIS_REMAINING_HASHES, genesisRemainingRedeemer, parseGenesisRemainingDatum, planGenesisRemainingBuy, type GenesisRemainingProfile } from "./genesis-remaining.ts";

const owner = "11".repeat(28), fee = "22".repeat(28), royalty = "33".repeat(28), policy = "aa".repeat(28), unit = policy + "41";
function datum(profile: GenesisRemainingProfile, price = 100_000_001n, denominator = 400n, feeKey = fee, royaltyDenominator = 200n, royaltyKey = royalty) {
  const fields: Data.Data[] = [hexToBytes(policy), hexToBytes("41"), price, hexToBytes(owner), denominator, hexToBytes(feeKey)];
  if (profile === "genesis-v4") fields.push(royaltyDenominator, hexToBytes(royaltyKey));
  return new Data.Constr({ index: 0n, fields });
}
function plan(profile: GenesisRemainingProfile, price = 100_000_001n, denominator = 400n, feeKey = fee, royaltyDenominator = 200n, royaltyKey = royalty) {
  return planGenesisRemainingBuy({ datum: parseGenesisRemainingDatum(datum(profile, price, denominator, feeKey, royaltyDenominator, royaltyKey), profile)!, inputLovelace: 1_814_813n, inputAssets: [{ unit, quantity: "1" }] });
}

describe("Genesis v1/v4 exact independently qualified programs", () => {
  it("authenticates each original mainnet body, deployment, raw datum and source input", () => {
    const actions = new Map<string, Set<bigint>>();
    for (const record of historical.transactions) {
      const profile = record.profile as GenesisRemainingProfile;
      expect(bytesToHex(blake2b(Transaction.extractBodyBytes(hexToBytes(record.cbor)), { dkLen: 32 }))).toBe(record.txHash);
      const tx = Transaction.fromCBORHex(record.cbor);
      expect(tx.isValid && record.validContract).toBe(true);
      expect(tx.witnessSet.plutusV1Scripts).toHaveLength(1);
      expect(ScriptHash.toHex(ScriptHash.fromScript(tx.witnessSet.plutusV1Scripts![0]!))).toBe(GENESIS_REMAINING_HASHES[profile]);
      expect(record.scriptHash).toBe(GENESIS_REMAINING_HASHES[profile]);
      expect(tx.body.requiredSigners?.map(key => KeyHash.toHex(key))).toEqual(record.requiredSigners);
      expect(tx.body.inputs.some(input => TransactionHash.toHex(input.transactionId) === record.source.txHash && input.index === BigInt(record.source.index))).toBe(true);
      expect(datumWitnessPreimages(record.cbor)).toEqual([record.datumCbor]);
      const original = authenticateDatum(record.datumCbor, record.datumHash);
      expect(original.cbor).toBe(record.datumCbor);
      const parsed = parseGenesisRemainingDatum(original.data, profile)!;
      expect(parsed).not.toBeNull();
      expect(parsed.sale.royaltyKey === "").toBe(profile === "genesis-v1");
      const redeemer = Data.fromCBORHex(record.redeemerCbor);
      expect(redeemer).toBeInstanceOf(Data.Constr);
      expect(tx.witnessSet.redeemers?.toArray()).toHaveLength(1);
      expect(Data.toCBORHex(tx.witnessSet.redeemers!.toArray()[0]!.data)).toBe(Data.toCBORHex(redeemer));
      const seen = actions.get(profile) ?? new Set<bigint>(); seen.add((redeemer as Data.Constr).index); actions.set(profile, seen);
      expect(planGenesisRemainingBuy({ datum: parsed, inputLovelace: BigInt(record.source.lovelace), inputAssets: record.source.assets }).depositLovelace).toBe(BigInt(record.source.lovelace));
    }
    for (const profile of Object.keys(GENESIS_REMAINING_HASHES)) expect(actions.get(profile)).toEqual(new Set([0n, 1n]));
    expect(deployments.profiles.map(row => row.paymentHash)).toEqual(Object.values(GENESIS_REMAINING_HASHES));
  });

  it.each(["genesis-v1", "genesis-v4"] as const)("keeps %s field arity and native offer actions separate", profile => {
    const raw = datum(profile), original = raw.fields;
    for (const fields of [original.slice(0, -1), [...original, 0n], ...[2, 4].flatMap(index => [0n, -1n, 0x1_0000_0000_0000_0000n].map(value => original.map((field, i) => i === index ? value : field))), original.map((field, i) => i === 3 ? new Uint8Array(27) : field), original.map((field, i) => i === 1 ? new Uint8Array(33) : field)]) {
      expect(parseGenesisRemainingDatum(new Data.Constr({ index: 0n, fields }), profile)).toBeNull();
    }
    expect(parseGenesisRemainingDatum(raw, profile === "genesis-v1" ? "genesis-v4" : "genesis-v1")).toBeNull();
    expect(genesisRemainingRedeemer(profile, "buy").index).toBe(0n);
    expect(genesisRemainingRedeemer(profile, "cancel").index).toBe(1n);
    for (const action of ["fill", "accept"] as const) expect(() => genesisRemainingRedeemer(profile, action)).toThrow(/no native offer/);
    expect(plan(profile)).toMatchObject({ requiresSingleSigner: true, requiresSingleScriptInput: true, forbidsInlineDatums: true, forbidsReferenceInputs: true, aggroFeeSignerCompatible: false });
  });

  it("keeps v1 inverse fees, no royalties, the two-ADA alias floor and exact source refund", () => {
    expect(plan("genesis-v1")).toMatchObject({ nominalPrice: 100_000_001n, price: 100_000_001n, sellerLovelace: 97_500_001n, venueFeeLovelace: 2_500_000n, royaltyLovelace: 0n });
    expect(plan("genesis-v1", 1n)).toMatchObject({ price: 2_000_000n, sellerLovelace: 1_000_000n, venueFeeLovelace: 1_000_000n });
    expect(plan("genesis-v1", 1n, 400n, owner)).toMatchObject({ price: 2_000_000n, sellerLovelace: 2_000_000n, venueFeeLovelace: 0n });
    expect(plan("genesis-v1", 100_000_001n, 1n, owner)).toMatchObject({ price: 1_000_000_010n, sellerLovelace: 1_000_000_010n, venueFeeLovelace: 0n });
    const result = plan("genesis-v1");
    expect(result.payouts.find(p => p.label === "Source escrow returned to owner")?.lovelace).toBe(1_814_813n);
    const parsed = parseGenesisRemainingDatum(datum("genesis-v1"), "genesis-v1")!;
    expect(() => planGenesisRemainingBuy({ datum: { ...parsed, sale: { ...parsed.sale, royaltyKey: royalty, royaltyParameter: 200n } }, inputLovelace: 1_814_813n, inputAssets: [{ unit, quantity: "1" }] })).toThrow(/parameters/);
  });

  it("keeps v4 royalty floors and recipient aliases independently of v1/v2", () => {
    expect(plan("genesis-v4")).toMatchObject({ nominalPrice: 100_000_001n, price: 100_000_001n, sellerLovelace: 92_500_001n, venueFeeLovelace: 2_500_000n, royaltyLovelace: 5_000_000n });
    expect(plan("genesis-v4", 1n)).toMatchObject({ price: 3_000_000n, sellerLovelace: 1_000_000n, venueFeeLovelace: 1_000_000n, royaltyLovelace: 1_000_000n });
    expect(plan("genesis-v4", 1n, 400n, owner, 0n)).toMatchObject({ price: 1_000_000n, sellerLovelace: 1_000_000n, venueFeeLovelace: 0n, royaltyLovelace: 0n });
    expect(plan("genesis-v4", 100_000_001n, 400n, owner)).toMatchObject({ sellerLovelace: 95_000_001n, venueFeeLovelace: 0n, royaltyLovelace: 5_000_000n });
    expect(plan("genesis-v4", 100_000_001n, 400n, fee, 200n, owner)).toMatchObject({ sellerLovelace: 97_500_001n, venueFeeLovelace: 2_500_000n, royaltyLovelace: 0n });
    expect(plan("genesis-v4", 1n, 400n, owner, 200n, owner)).toMatchObject({ price: 1_000_000n, sellerLovelace: 1_000_000n });
  });

  it.each(["genesis-v1", "genesis-v4"] as const)("rejects %s wrong source, non-NFTs, zero funding and overflow", profile => {
    const parsed = parseGenesisRemainingDatum(datum(profile), profile)!;
    for (const inputAssets of [[], [{ unit: policy + "42", quantity: "1" }], [{ unit, quantity: "2" }]]) {
      expect(() => planGenesisRemainingBuy({ datum: parsed, inputLovelace: 1_814_813n, inputAssets })).toThrow(/exactly/);
    }
    const base=planGenesisRemainingBuy({datum:parsed,inputLovelace:1_814_813n,inputAssets:[{unit,quantity:"1"}]});
    expect(planGenesisRemainingBuy({datum:parsed,inputLovelace:1_814_813n,inputAssets:[{unit,quantity:"1"},{unit:policy+"42",quantity:"17"}]}).price).toBe(base.price);
    expect(()=>planGenesisRemainingBuy({datum:parsed,inputLovelace:1_814_813n,inputAssets:[{unit,quantity:"1"},{unit,quantity:"1"}]})).toThrow(/Value/);
    expect(() => planGenesisRemainingBuy({ datum: parsed, inputLovelace: 0n, inputAssets: [{ unit, quantity: "1" }] })).toThrow(/positive source ADA/);
    for (const assetName of ["000643b041", "0014df1041", "001bc28041"]) expect(() => planGenesisRemainingBuy({ datum: { ...parsed, sale: { ...parsed.sale, assetName } }, inputLovelace: 1_814_813n, inputAssets: [{ unit: policy + assetName, quantity: "1" }] })).toThrow(/exactly/);
    expect(() => plan(profile, 0xffff_ffff_ffff_ffffn, 1n)).toThrow(/positive ADA/);
  });
});
