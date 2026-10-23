import { Address, Assets, CBOR, KeyHash, Mint, NativeScripts, Redeemer, Redeemers, Transaction, TransactionBody, TransactionWitnessSet, TxOut } from "@evolution-sdk/evolution";
import { describe, expect, it } from "vitest";
import { assertLegacyFeeReceipt, legacyFeePolicy, legacyFeeReceipt } from "./legacy-fee-authorization.ts";
import { addressFromPaymentStake } from "./scripts.ts";
import { hexToBytes } from "./hex.ts";

const authorizer = "ab".repeat(28), payer = "11".repeat(28);
const receipt = legacyFeeReceipt(authorizer, { txHash: "cd".repeat(32), index: 7 });
function mint(assets: Assets.Assets): Mint.Mint {
  const policies = new Map<string, Map<Uint8Array, bigint>>();
  for (const unit of Assets.getUnits(assets)) {
    const quantity = Assets.getByUnit(assets, unit);
    if (unit === "lovelace" || quantity === 0n) continue;
    const tokens = policies.get(unit.slice(0, 56)) ?? new Map<Uint8Array, bigint>();
    tokens.set(hexToBytes(unit.slice(56)), quantity);
    policies.set(unit.slice(0, 56), tokens);
  }
  return Mint.fromCBORHex(CBOR.toCBORHex(new Map([...policies].map(([policy, tokens]) => [hexToBytes(policy), tokens]))));
}
function fixture() {
  const delivery = new TxOut.TransactionOutput({ address: Address.fromBech32(addressFromPaymentStake(payer, null, "mainnet")), assets: Assets.merge(Assets.fromHexStrings("aa".repeat(28), "41", 1n, 3_000_000n), Assets.fromHexStrings(receipt.policy, receipt.unit.slice(56), 1n, 0n)) });
  return { delivery, tx: new Transaction.Transaction({ body: new TransactionBody.TransactionBody({ inputs: [], outputs: [delivery], fee: 1_000_000n, requiredSigners: [KeyHash.fromHex(payer)], mint: mint(Assets.fromHexStrings(receipt.policy, receipt.unit.slice(56), 1n, 0n)) }), witnessSet: new TransactionWitnessSet.TransactionWitnessSet({ nativeScripts: [receipt.script] }), isValid: true, auxiliaryData: null }) };
}

describe("legacy fee receipt identity and exact delivery", () => {
  it("matches the independent Go canonical native policy and source-bound receipt vector", () => {
    expect(receipt.policy).toBe("ed67591f9f6bb0860f89d300936e8ceed1b71cac3f4633e993a3b8ad");
    expect(receipt.unit).toBe(receipt.policy + "e335e59c3adf3978834da4093afe6f9884bf4ec6ebc28a244eb9b2314430fb90");
    expect(receipt.cbor).toBe("8200581c" + authorizer);
    expect(legacyFeePolicy(authorizer)).toBe(receipt.policy);
    expect(legacyFeeReceipt(authorizer, { txHash: "ce".repeat(32), index: 7 }).unit).not.toBe(receipt.unit);
    expect(legacyFeeReceipt(authorizer, { txHash: "cd".repeat(32), index: 8 }).unit).not.toBe(receipt.unit);
  });
  it.each([-1, 1.5, 65536, Number.MAX_SAFE_INTEGER])("rejects source index %s", index => {
    expect(() => legacyFeeReceipt(authorizer, { txHash: "cd".repeat(32), index })).toThrow(/source/);
  });
  it("accepts the exact unsigned native policy and receipt without a second body signer", () => {
    const { tx, delivery } = fixture();
    expect(() => assertLegacyFeeReceipt(tx, receipt, delivery)).not.toThrow();
  });
  it.each([0n, -1n, 2n])("rejects receipt mint quantity %s", quantity => {
    const { tx, delivery } = fixture();
    const altered = new Transaction.Transaction({ ...tx, body: new TransactionBody.TransactionBody({ ...tx.body, mint: mint(Assets.fromHexStrings(receipt.policy, receipt.unit.slice(56), quantity, 0n)) }) });
    expect(() => assertLegacyFeeReceipt(altered, receipt, delivery)).toThrow(/exactly/);
  });
  it("rejects an unrelated mint, native script, receipt destination and private body signer", () => {
    const { tx, delivery } = fixture();
    for (const assets of [Assets.merge(Assets.fromHexStrings(receipt.policy, receipt.unit.slice(56), 1n, 0n), Assets.fromHexStrings("cc".repeat(28), "41", 1n, 0n)), Assets.merge(Assets.fromHexStrings(receipt.policy, receipt.unit.slice(56), 1n, 0n), Assets.fromHexStrings(receipt.policy, "42", 1n, 0n))]) {
      expect(() => assertLegacyFeeReceipt(new Transaction.Transaction({ ...tx, body: new TransactionBody.TransactionBody({ ...tx.body, mint: mint(assets) }) }), receipt, delivery)).toThrow(/exactly/);
    }
    expect(() => assertLegacyFeeReceipt(new Transaction.Transaction({ ...tx, witnessSet: new TransactionWitnessSet.TransactionWitnessSet({ nativeScripts: [NativeScripts.makeScriptPubKey(new Uint8Array(28))] }) }), receipt, delivery)).toThrow(/exactly/);
    const extra = new TxOut.TransactionOutput({ ...delivery, assets: Assets.fromHexStrings(receipt.policy, receipt.unit.slice(56), 1n, 2_000_000n) });
    expect(() => assertLegacyFeeReceipt(new Transaction.Transaction({ ...tx, body: new TransactionBody.TransactionBody({ ...tx.body, outputs: [delivery, extra] }) }), receipt, delivery)).toThrow(/remain/);
    expect(() => assertLegacyFeeReceipt(new Transaction.Transaction({ ...tx, body: new TransactionBody.TransactionBody({ ...tx.body, requiredSigners: [KeyHash.fromHex(payer), KeyHash.fromHex(authorizer)] }) }), receipt, delivery)).toThrow(/signatory/);
    expect(() => assertLegacyFeeReceipt(new Transaction.Transaction({ ...tx, witnessSet: new TransactionWitnessSet.TransactionWitnessSet({ ...tx.witnessSet, redeemers: Redeemers.makeRedeemerMap([new Redeemer.Redeemer({ tag: "mint", index: 0n, data: 0n, exUnits: new Redeemer.ExUnits({ mem: 1n, steps: 1n }) })]) }) }), receipt, delivery)).toThrow(/redeemer/);
  });
});
