import { describe, expect, it } from "vitest";
import { Data, DatumHash, KeyHash, PlutusV2, PrivateKey, Redeemer, Redeemers, Transaction, TransactionBody, TransactionHash, TransactionWitnessSet, VKey } from "@evolution-sdk/evolution";
import { assembleSignedCbor, signedTxFromCbor } from "./witness.ts";
import { authenticateDatum, datumWitnessPreimages, serializeDatumTransaction, withDatumWitnesses } from "./datum-witness.ts";
import protocolFixture from "../test-fixtures/mainnet-protocol-2026-10-14.json";
import jpgDeployments from "../test-fixtures/jpg-deployments.json";
import { historicalJpgPreimage } from "../test-fixtures/jpg-historical.ts";
import { hexToBytes } from "./hex.ts";
import { readCborSlices, transactionBodyBytes } from "./cbor-slices.ts";
import type { ProtocolParameters } from "@evolution-sdk/evolution/sdk/provider/Provider";

const key = PrivateKey.fromHex("11".repeat(32));
const other = PrivateKey.fromHex("22".repeat(32));
function unsigned(fee = 10n, requiredKey = key, ttl: bigint | undefined = 100n) {
  return new Transaction.Transaction({
    body: new TransactionBody.TransactionBody({ inputs: [], outputs: [], fee, ttl, requiredSigners: [KeyHash.fromPrivateKey(requiredKey)] }),
    witnessSet: TransactionWitnessSet.empty(), isValid: true, auxiliaryData: null,
  });
}
function witness(tx: Transaction.Transaction, signingKey = key) {
  return new TransactionWitnessSet.VKeyWitness({ vkey: VKey.fromPrivateKey(signingKey), signature: PrivateKey.sign(signingKey, TransactionHash.toBytes(TransactionBody.toHash(tx.body))) });
}
function cbor(tx: Transaction.Transaction) { return Transaction.toCBORHex(tx); }
function keys(tx: Transaction.Transaction, signingKey = key) { return TransactionWitnessSet.toCBORHex(TransactionWitnessSet.fromVKeyWitnesses([witness(tx, signingKey)])); }

describe("wallet witnesses", () => {
  it("assembles an authentic signature without changing the body", () => {
    const tx = unsigned();
    const signed = assembleSignedCbor(cbor(tx), keys(tx));
    expect(signed.hash).toBe(TransactionHash.toHex(TransactionBody.toHash(tx.body)));
    expect(signedTxFromCbor(signed.cbor).tx.witnessSet.vkeyWitnesses).toHaveLength(1);
  });
  it("refuses a valid signature over a different transaction body", () => {
    expect(() => assembleSignedCbor(cbor(unsigned()), keys(unsigned(11n)))).toThrow(/does not sign/);
  });
  it("refuses a different key even when its signature is authentic", () => {
    const tx = unsigned();
    expect(() => assembleSignedCbor(cbor(tx), keys(tx, other))).toThrow(/required wallet signature/);
  });
  it("refuses empty witnesses and transactions with no expiry", () => {
    expect(() => assembleSignedCbor(cbor(unsigned()), TransactionWitnessSet.toCBORHex(TransactionWitnessSet.empty()))).toThrow(/signature is required/);
    const tx = new Transaction.Transaction({ body: new TransactionBody.TransactionBody({ inputs: [], outputs: [], fee: 0n }), witnessSet: TransactionWitnessSet.empty(), isValid: true, auxiliaryData: null });
    expect(() => assembleSignedCbor(cbor(tx), keys(tx))).toThrow(/validity interval/);
  });
  it("refuses collateral-only transactions even with an authentic wallet signature", () => {
    const tx = unsigned();
    const invalid = new Transaction.Transaction({ body: tx.body, witnessSet: TransactionWitnessSet.empty(), isValid: false, auxiliaryData: null });
    expect(() => assembleSignedCbor(cbor(invalid), keys(tx))).toThrow(/Collateral-only/);
  });
  it("refuses wallet-supplied datum changes before merging", () => {
    const tx = unsigned();
    const extra = new TransactionWitnessSet.TransactionWitnessSet({ vkeyWitnesses: [witness(tx)], plutusData: [1n] });
    expect(() => assembleSignedCbor(cbor(tx), TransactionWitnessSet.toCBORHex(extra))).toThrow(/only key signatures/);
  });
  it("validates a direct signed CBOR and deduplicates identical key witnesses", () => {
    const tx = unsigned();
    const signed = assembleSignedCbor(cbor(tx), keys(tx));
    expect(() => signedTxFromCbor(cbor(tx))).toThrow(/signature is required/);
    const again = assembleSignedCbor(signed.cbor, keys(tx));
    expect(signedTxFromCbor(again.cbor).tx.witnessSet.vkeyWitnesses).toHaveLength(1);
  });
  it.each(["default", "historical JPG v2"])("retains exact %s datum bytes and body encoding through wallet signature assembly", form => {
    const data = new Data.Constr({ index: 0n, fields: [new Uint8Array(28), [1n, 2n], new Map<Data.Data, Data.Data>([[new Uint8Array(), new Data.Constr({ index: 0n, fields: [1n] })]])] });
    const historical = jpgDeployments.profiles[0]!.historicalWitnesses[0]!.datum;
    const raw = form === "default" ? Data.toCBORHex(data) : historicalJpgPreimage(historical).cbor;
    const datum = authenticateDatum(raw, form === "default" ? DatumHash.toHex(Data.toDatumHash(data)) : historical.hash);
    const initial = unsigned();
    const tx = new Transaction.Transaction({ ...initial, witnessSet: new TransactionWitnessSet.TransactionWitnessSet({ plutusV2Scripts: [new PlutusV2.PlutusV2({ bytes: new Uint8Array([0x41, 0]) })], redeemers: Redeemers.makeRedeemerMap([new Redeemer.Redeemer({ tag: "spend", index: 0n, data: 0n, exUnits: new Redeemer.ExUnits({ mem: 1n, steps: 1n }) })]) }) });
    const protocol = { ...protocolFixture, keyDeposit: 0n, poolDeposit: 0n, drepDeposit: 0n, govActionDeposit: 0n, maxTxExMem: BigInt(protocolFixture.maxTxExMem), maxTxExSteps: BigInt(protocolFixture.maxTxExSteps), coinsPerUtxoByte: BigInt(protocolFixture.coinsPerUtxoByte) } satisfies ProtocolParameters;
    const prepared = withDatumWitnesses(tx, [datum], protocol), unsignedCbor = serializeDatumTransaction(prepared);
    expect(datumWitnessPreimages(unsignedCbor)).toEqual([raw]);
    const signed = assembleSignedCbor(unsignedCbor, keys(prepared));
    expect(datumWitnessPreimages(signed.cbor)).toEqual([raw]);
    expect(Transaction.extractBodyBytes(hexToBytes(signed.cbor))).toEqual(Transaction.extractBodyBytes(hexToBytes(unsignedCbor)));
    expect(signed.hash).toBe(TransactionHash.toHex(TransactionBody.toHash(prepared.body)));
    expect(signedTxFromCbor(signed.cbor).tx.body.scriptDataHash).toEqual(prepared.body.scriptDataHash);
  });
});


describe("wallet signatures bind original body wire", () => {
  it("signs and repeatedly merges a nonminimal body without canonicalizing its commitment", () => {
    const initial = unsigned(), raw = cbor(initial), { root } = readCborSlices(raw), body = root.children[0]!;
    const nonminimal = raw.slice(0, body.start * 2) + "bf" + raw.slice(body.headerEnd * 2, body.end * 2) + "ff" + raw.slice(body.end * 2);
    const bodyHash = TransactionBody.toHashFromBytes(transactionBodyBytes(nonminimal));
    expect(TransactionHash.toHex(bodyHash)).not.toBe(TransactionHash.toHex(TransactionBody.toHash(initial.body)));
    const signature = new TransactionWitnessSet.VKeyWitness({ vkey: VKey.fromPrivateKey(key), signature: PrivateKey.sign(key, TransactionHash.toBytes(bodyHash)) });
    const extra = TransactionWitnessSet.toCBORHex(TransactionWitnessSet.fromVKeyWitnesses([signature]));
    const signed = assembleSignedCbor(nonminimal, extra), again = assembleSignedCbor(signed.cbor, extra);
    expect(transactionBodyBytes(signed.cbor)).toEqual(transactionBodyBytes(nonminimal));
    expect(again.cbor).toBe(signed.cbor);
    expect(signed.hash).toBe(TransactionHash.toHex(bodyHash));
    expect(signedTxFromCbor(signed.cbor).hash).toBe(signed.hash);
    expect(serializeDatumTransaction(signedTxFromCbor(signed.cbor).tx)).toBe(signed.cbor);
    expect(() => assembleSignedCbor(nonminimal, keys(initial))).toThrow(/does not sign/);
  });
  it("refuses to serialize mutated decoded domain state under old original-wire metadata", () => {
    const initial = unsigned(), signed = assembleSignedCbor(cbor(initial), keys(initial)), decoded = signedTxFromCbor(signed.cbor).tx;
    Object.defineProperty(decoded, "body", { value: new TransactionBody.TransactionBody({ ...decoded.body, fee: 99n }) });
    expect(() => serializeDatumTransaction(decoded)).toThrow(/changed after its original wire/);
  });
});
