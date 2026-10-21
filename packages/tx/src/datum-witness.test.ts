import { CBOR, Data, KeyHash, PlutusV1, PrivateKey, Redeemer, Redeemers, Transaction, TransactionBody, TransactionHash, TransactionWitnessSet, VKey } from "@evolution-sdk/evolution";
import type { ProtocolParameters } from "@evolution-sdk/evolution/sdk/provider/Provider";
import { blake2b } from "@noble/hashes/blake2.js";
import { describe, expect, it } from "vitest";
import historical from "../test-fixtures/legacy-mainnet-witnesses.json";
import deployments from "../test-fixtures/legacy-deployments.json";
import protocolFixture from "../test-fixtures/mainnet-protocol-2026-10-14.json";
import { authenticateDatum, datumWitnessPreimages, serializeDatumTransaction, withDatumWitnesses } from "./datum-witness.ts";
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
  it("fails closed for byte-string header widths the public CBOR codec cannot preserve", () => {
    const raw = "580100", hash = bytesToHex(blake2b(hexToBytes(raw), { dkLen: 32 }));
    expect(() => authenticateDatum(raw, hash)).toThrow(/CBOR form cannot be preserved/);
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
