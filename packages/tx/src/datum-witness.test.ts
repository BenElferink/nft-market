import { CBOR, Data, KeyHash, PlutusV1, PrivateKey, Redeemer, Redeemers, Transaction, TransactionBody, TransactionHash, TransactionWitnessSet, VKey } from "@evolution-sdk/evolution";
import type { ProtocolParameters } from "@evolution-sdk/evolution/sdk/provider/Provider";
import { blake2b } from "@noble/hashes/blake2.js";
import { describe, expect, it } from "vitest";
import historical from "../test-fixtures/legacy-mainnet-witnesses.json";
import deployments from "../test-fixtures/legacy-deployments.json";
import protocolFixture from "../test-fixtures/mainnet-protocol-2026-10-14.json";
import { authenticateDatum, datumWitnessPreimages, decodeDatumTransaction, serializeDatumTransaction, withDatumWitnesses } from "./datum-witness.ts";
import { assembleSignedCbor, signedTxFromCbor } from "./witness.ts";
import { bytesToHex, hexToBytes } from "./hex.ts";

const key = PrivateKey.fromHex("11".repeat(32));
const protocol = { ...protocolFixture, keyDeposit: 0n, poolDeposit: 0n, drepDeposit: 0n, govActionDeposit: 0n, maxTxExMem: BigInt(protocolFixture.maxTxExMem), maxTxExSteps: BigInt(protocolFixture.maxTxExSteps), coinsPerUtxoByte: BigInt(protocolFixture.coinsPerUtxoByte) } satisfies ProtocolParameters;
function unsigned(profile: string) {
  const program = deployments.profiles.find(deployment => deployment.id === profile)!;
  return new Transaction.Transaction({
    body: new TransactionBody.TransactionBody({ inputs: [], outputs: [], fee: 1_000_000n, ttl: 100n, requiredSigners: [KeyHash.fromPrivateKey(key)] }),
    witnessSet: new TransactionWitnessSet.TransactionWitnessSet({ plutusV1Scripts: [new PlutusV1.PlutusV1({ bytes: hexToBytes(program.cbor) })], redeemers: Redeemers.makeRedeemerMap([new Redeemer.Redeemer({ tag: "spend", index: 0n, data: new Data.Constr({ index: 1n, fields: [] }), exUnits: new Redeemer.ExUnits({ mem: 2_000_000n, steps: 1_000_000_000n }) })]) }),
    isValid: true, auxiliaryData: null,
  });
}
function walletKeys(tx: Transaction.Transaction) {
  const witness = new TransactionWitnessSet.VKeyWitness({ vkey: VKey.fromPrivateKey(key), signature: PrivateKey.sign(key, TransactionHash.toBytes(TransactionBody.toHash(tx.body))) });
  return TransactionWitnessSet.toCBORHex(TransactionWitnessSet.fromVKeyWitnesses([witness]));
}

describe("original authenticated legacy constructors survive every serialization boundary", () => {
  it.each(historical.witnesses)("preserves $profile raw mainnet bytes through evaluation serialization and wallet assembly", witness => {
    const authenticated = authenticateDatum(witness.datumCbor, witness.datumHash), prepared = withDatumWitnesses(unsigned(witness.profile), [authenticated], protocol);
    const wire = serializeDatumTransaction(prepared);
    expect(datumWitnessPreimages(wire)).toEqual([witness.datumCbor]);
    const signed = assembleSignedCbor(wire, walletKeys(prepared));
    expect(datumWitnessPreimages(signed.cbor)).toEqual([witness.datumCbor]);
    expect(Transaction.extractBodyBytes(hexToBytes(signed.cbor))).toEqual(Transaction.extractBodyBytes(hexToBytes(wire)));
    expect(signed.hash).toBe(TransactionHash.toHex(TransactionBody.toHash(prepared.body)));
    expect(signedTxFromCbor(signed.cbor).tx.body.scriptDataHash).toEqual(prepared.body.scriptDataHash);
    const again = assembleSignedCbor(signed.cbor, walletKeys(prepared));
    expect(datumWitnessPreimages(again.cbor)).toEqual([witness.datumCbor]);
    expect(signedTxFromCbor(again.cbor).tx.witnessSet.vkeyWitnesses).toHaveLength(1);
  });
  it("keeps generic tag 102 distinct from a semantic short-tag reencoding", () => {
    for (const witness of historical.witnesses.filter(witness => witness.datumCbor.startsWith("d866"))) {
      const canonical = Data.toCBORHex(Data.fromCBORHex(witness.datumCbor));
      expect(canonical).not.toBe(witness.datumCbor);
      expect(bytesToHex(blake2b(hexToBytes(canonical), { dkLen: 32 }))).not.toBe(witness.datumHash);
      expect(() => authenticateDatum(canonical, witness.datumHash)).toThrow(/hash does not match/);
    }
  });
  it.each([
    "580100", "59000100", "5a0000000100", "5b000000000000000100",
    "9b0000000000000000", "bb0000000000000000", "5f5b0000000000000001005b000000000000000101ff",
    "d8799b000000000000000100", "d8669b0000000000000002009b000000000000000100",
    "5f58010059000101ff", "1800", "190000", "1a00000000", "1b0000000000000000",
    "c249000100000000000000", "c24100", "c34100", "d900799fff", "d8668218009fff",
    "bf5801001801590001015f580102ffff", "5f5840" + "aa".repeat(64) + "5801bbff",
  ])("preserves original datum %s through integrity hashing and wallet signature assembly", raw => {
    const hash = bytesToHex(blake2b(hexToBytes(raw), { dkLen: 32 }));
    const tx = withDatumWitnesses(unsigned("genesis-v3"), [authenticateDatum(raw, hash)], protocol);
    const before = serializeDatumTransaction(tx), signed = assembleSignedCbor(before, walletKeys(tx));
    expect(datumWitnessPreimages(before)).toEqual([raw]);
    expect(datumWitnessPreimages(signed.cbor)).toEqual([raw]);
    expect(serializeDatumTransaction(decodeDatumTransaction(before))).toBe(before);
    expect(serializeDatumTransaction(signedTxFromCbor(signed.cbor).tx)).toBe(signed.cbor);
    expect(Transaction.extractBodyBytes(hexToBytes(signed.cbor))).toEqual(Transaction.extractBodyBytes(hexToBytes(before)));
    expect(assembleSignedCbor(signed.cbor, walletKeys(tx)).cbor).toBe(signed.cbor);
    expect(() => authenticateDatum(raw === "580100" ? "4100" : "01", hash)).toThrow(/hash does not match/);
  });
  it.each([
    "01ff", "6161", "f4", "d82080", "5841" + "aa".repeat(65), "5f5f40ffff",
    "a20001180002", "a240014002", "81".repeat(66) + "00",
    "5b000000000000000200", "9bffffffffffffffff", "bbffffffffffffffff",
  ])("rejects malformed, ambiguous or unbounded datum %s before signing", raw => {
    const hash = bytesToHex(blake2b(hexToBytes(raw), { dkLen: 32 }));
    expect(() => authenticateDatum(raw, hash)).toThrow();
  });
  it("preserves redeemer values and original body bytes when adding wallet keys", () => {
    const witness = historical.witnesses.find(witness => witness.profile === "genesis-v3")!, prepared = withDatumWitnesses(unsigned(witness.profile), [authenticateDatum(witness.datumCbor, witness.datumHash)], protocol);
    const before = serializeDatumTransaction(prepared), after = assembleSignedCbor(before, walletKeys(prepared)).cbor;
    const witnessValue = (raw: string) => { const root = CBOR.fromCBORHexWithFormat(raw).value; if (!Array.isArray(root) || !(root[1] instanceof Map)) throw new Error("Malformed test fixture"); return root[1].get(5n); };
    expect(witnessValue(after)).toEqual(witnessValue(before));
  });
  it("keeps distinct original preimages and the complete body identical across provider input orders", () => {
    const selected = historical.witnesses.slice(0, 2).map(witness => authenticateDatum(witness.datumCbor, witness.datumHash));
    expect(selected[0]!.hash).not.toBe(selected[1]!.hash);
    const original = unsigned(historical.witnesses[0]!.profile);
    const first = withDatumWitnesses(original, selected, protocol), reverse = withDatumWitnesses(original, [...selected].reverse(), protocol);
    expect(serializeDatumTransaction(first) === serializeDatumTransaction(reverse)).toBe(true);
    const repeated = withDatumWitnesses(first, [...selected].reverse(), protocol);
    expect(serializeDatumTransaction(repeated) === serializeDatumTransaction(first)).toBe(true);
    expect(datumWitnessPreimages(serializeDatumTransaction(first))).toEqual([...selected].sort((a, b) => a.hash.localeCompare(b.hash)).map(witness => witness.cbor));
    const signed = assembleSignedCbor(serializeDatumTransaction(first), walletKeys(first));
    expect(datumWitnessPreimages(signed.cbor)).toEqual(datumWitnessPreimages(serializeDatumTransaction(first)));
  });
});
