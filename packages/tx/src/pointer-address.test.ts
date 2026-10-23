import { Address, Assets, CBOR, Ed25519Signature, KeyHash, ScriptHash, Transaction, TransactionBody, TransactionHash, TransactionWitnessSet, TxOut, VKey } from "@evolution-sdk/evolution";
import { describe, expect, it } from "vitest";
import { addressFromPlutus, plutusAddress } from "./jpg-market.ts";
import { decodeUTxO } from "./public-provider.ts";
import { decodeDatumTransaction, serializeDatumTransaction, serializeWalletWitnessTransaction } from "./datum-witness.ts";
import { transactionBodyBytes } from "./cbor-slices.ts";
import { bytesToHex, hexToBytes } from "./hex.ts";

const key = "11".repeat(28);
const pointer = { slot: 2498243, txIndex: 27, certIndex: 3 };
const make = (p = pointer, script = false, networkId = 1) => new Address.Address({ networkId, paymentCredential: script ? ScriptHash.fromHex(key) : KeyHash.fromHex(key), pointer: p });
const minimum = (a: Address.Address) => {
  let lovelace = 0n;
  for (let i = 0; i < 8; i++) {
    const output = new TxOut.TransactionOutput({ address: a, assets: Assets.fromLovelace(lovelace) });
    const next = 4310n * (160n + BigInt(TxOut.toCBORBytes(output).length));
    if (next === lovelace) return { output, lovelace };
    lovelace = next;
  }
  throw new Error("Minimum did not converge.");
};

describe("patched SDK represents real pointer payment addresses throughout", () => {
  for (const p of [{ slot: 0, txIndex: 0, certIndex: 0 }, pointer, { slot: 0xffffffff, txIndex: 0xffff, certIndex: 0xffff }]) for (const script of [false, true]) it(`round-trips ${JSON.stringify(p)} script=${script} through Plutus, TxOut and UTxO`, () => {
    const a = make(p, script), address = Address.toBech32(a), raw = Address.toHex(a), decoded = Address.fromHex(raw);
    expect(decoded.pointer).toEqual(p); expect(Address.toBech32(decoded)).toBe(address); expect(Address.isEnterprise(a)).toBe(false);
    expect(addressFromPlutus(plutusAddress(address), "mainnet")).toBe(address);
    expect(addressFromPlutus(plutusAddress(address), "preview")).toBe(Address.toBech32(make(p, script, 0)));
    const output = new TxOut.TransactionOutput({ address: a, assets: Assets.fromLovelace(2_000_000n) });
    expect(Address.toHex(TxOut.fromCBORHex(TxOut.toCBORHex(output)).address)).toBe(raw);
    const utxo = decodeUTxO({ txHash: "aa".repeat(32), index: 0, address, lovelace: "2000000", assets: [] });
    expect(Address.toHex(utxo.address)).toBe(raw);
    expect(Address.getAddressDetails(address)).toMatchObject({ type: "Pointer", pointer: p });
  });
  it("matches the canonical CIP-19 pointer vector and measures actual output minima", () => {
    expect(Address.toHex(make())).toBe("41" + key + "8198bd431b03");
    expect(minimum(make()).lovelace).toBeGreaterThan(minimum(new Address.Address({ networkId: 1, paymentCredential: KeyHash.fromHex(key) })).lovelace);
  });
  it.each(["", "00", "0000", "00000000", "8180808080000000", "90808080000000", "00 848000 00", "00 00 848000", "00 80808000 00"])("rejects malformed/out-of-range pointer bytes %s", suffix => {
    expect(() => Address.fromHex("41" + key + suffix.replaceAll(" ", ""))).toThrow();
  });
  it("rejects invalid construction, mixed staking forms and network prefix confusion", () => {
    for (const p of [{ slot: -1, txIndex: 0, certIndex: 0 }, { slot: 0x100000000, txIndex: 0, certIndex: 0 }, { slot: 0, txIndex: 65536, certIndex: 0 }, { slot: 0, txIndex: 0, certIndex: 0.5 }]) expect(() => make(p)).toThrow();
    expect(() => Address.toBytes(new Address.Address({ networkId: 1, paymentCredential: KeyHash.fromHex(key), stakingCredential: KeyHash.fromHex(key), pointer }))).toThrow();
    expect(() => Address.fromBech32(Address.toBech32(make()).replace("addr1", "addr_test1"))).toThrow();
  });
  it("preserves accepted nonminimal pointer groups and original body bytes through witness transport", () => {
    const raw = "41" + key + "8080808000808000808000";
    const a = Address.fromHex(raw);
    expect(a.pointer).toEqual({ slot: 0, txIndex: 0, certIndex: 0 }); expect(Address.toHex(a)).toBe(raw);
    expect(minimum(a).lovelace - minimum(make({ slot: 0, txIndex: 0, certIndex: 0 })).lovelace).toBe(8n * 4310n);
    const tx = new Transaction.Transaction({ body: new TransactionBody.TransactionBody({ inputs: [], outputs: [new TxOut.TransactionOutput({ address: a, assets: Assets.fromLovelace(2_000_000n) })], fee: 0n }), witnessSet: new TransactionWitnessSet.TransactionWitnessSet({}), isValid: true, auxiliaryData: null });
    const cbor = Transaction.toCBORHex(tx), decoded = decodeDatumTransaction(cbor);
    expect(serializeDatumTransaction(decoded)).toBe(cbor);
    expect(TransactionHash.toHex(TransactionBody.toHash(decoded.body))).toBe(TransactionHash.toHex(TransactionBody.toHash(tx.body)));
    // Dummy encoded witness tests transport only; no key signs a transaction.
    const witness = new TransactionWitnessSet.VKeyWitness({ vkey: VKey.fromBytes(new Uint8Array(32)), signature: Ed25519Signature.fromBytes(new Uint8Array(64)) });
    const signed = new Transaction.Transaction({ ...decoded, witnessSet: new TransactionWitnessSet.TransactionWitnessSet({ vkeyWitnesses: [witness] }) });
    const wire = serializeWalletWitnessTransaction(signed, cbor);
    expect(bytesToHex(transactionBodyBytes(wire))).toBe(bytesToHex(transactionBodyBytes(cbor)));
    expect(wire).toContain(raw); expect(CBOR.fromCBORHex(TxOut.toCBORHex(decoded.body.outputs[0]!))).toBeDefined();
    expect(hexToBytes(raw)).toHaveLength(40);
  });
  it.each([
    { pointer: undefined },
    { pointer: { slot: 1, txIndex: 0, certIndex: 0 } },
    { networkId: 0 },
    { paymentCredential: KeyHash.fromHex("22".repeat(28)) },
    { paymentCredential: ScriptHash.fromHex(key) },
    { stakingCredential: KeyHash.fromHex(key) },
  ])("rejects mutation of a decoded pointer address: %j", mutation => {
    const address = Address.fromHex("41" + key + "8080808000808000808000");
    Object.assign(address, mutation);
    expect(() => Address.toHex(address)).toThrow(/changed|ambiguous/);
  });
});
