import { describe, expect, it } from "vitest";
import { KeyHash, PrivateKey, Transaction, TransactionBody, TransactionHash, TransactionWitnessSet, VKey } from "@evolution-sdk/evolution";
import { assembleSignedCbor, signedTxFromCbor } from "./witness.ts";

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
});
