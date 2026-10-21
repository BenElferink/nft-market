import { Assets, KeyHash, Mint, NativeScripts, ScriptHash, Transaction, TxOut } from "@evolution-sdk/evolution";
import { blake2b } from "@noble/hashes/blake2.js";
import { bytesToHex, hexToBytes } from "./hex.ts";
export { legacyFeePolicy } from "./legacy-fee-policy.ts";

export type LegacyFeeReceipt = {
  policy: string;
  unit: string;
  cbor: string;
  script: NativeScripts.NativeScript;
};

/** A native mint forces the pinned fee witness without adding a V1 signatory.
 * The receipt is a wallet-owned protocol asset, never a marketplace NFT. */
export function legacyFeeReceipt(authorizationKey: string, source: { txHash: string; index: number }): LegacyFeeReceipt {
  if (!/^[a-f0-9]{56}$/.test(authorizationKey) || !/^[a-f0-9]{64}$/.test(source.txHash) || !Number.isSafeInteger(source.index) || source.index < 0 || source.index > 65535) throw new Error("Invalid legacy fee authorization identity or source.");
  const script = NativeScripts.makeScriptPubKey(hexToBytes(authorizationKey));
  const policy = ScriptHash.toHex(ScriptHash.fromScript(script));
  const name = bytesToHex(blake2b(new TextEncoder().encode(`aggro-fee-authorization-v1:${source.txHash}#${source.index}`), { dkLen: 32 }));
  return { policy, unit: policy + name, cbor: NativeScripts.toCBORHex(script), script };
}

export function assertLegacyFeeReceipt(tx: Transaction.Transaction, receipt: LegacyFeeReceipt, delivery: TxOut.TransactionOutput): void {
  if (!/^[a-f0-9]{120}$/.test(receipt.unit) || !receipt.unit.startsWith(receipt.policy) || receipt.policy.length !== 56 || ScriptHash.toHex(ScriptHash.fromScript(receipt.script)) !== receipt.policy || NativeScripts.toCBORHex(receipt.script) !== receipt.cbor) throw new Error("Legacy authorization receipt identity differs from its native policy.");
  const minted = tx.body.mint;
  if (!minted || Mint.getByHex(minted, receipt.policy, receipt.unit.slice(56)) !== 1n || minted.map.size !== 1 || [...minted.map.values()][0]?.size !== 1 || tx.witnessSet.nativeScripts?.length !== 1 || NativeScripts.toCBORHex(tx.witnessSet.nativeScripts[0]!) !== receipt.cbor) throw new Error("Legacy purchase requires exactly its pinned authorization receipt and native policy.");
  const carrying = tx.body.outputs.filter(output => Assets.getByUnit(output.assets, receipt.unit) !== 0n);
  if (Assets.getByUnit(delivery.assets, receipt.unit) !== 1n || carrying.length !== 1 || TxOut.toCBORHex(carrying[0]!) !== TxOut.toCBORHex(delivery)) throw new Error("The authorization receipt must remain with the purchased NFT.");
  const condition = receipt.script.script;
  if (condition._tag !== "ScriptPubKey" || tx.body.requiredSigners?.some(key => KeyHash.toHex(key) === bytesToHex(condition.keyHash))) throw new Error("The native authorization key cannot become a legacy body signatory.");
  if (tx.witnessSet.redeemers && (tx.witnessSet.redeemers._tag === "RedeemerMap" ? tx.witnessSet.redeemers.toArray() : tx.witnessSet.redeemers.value).some(redeemer => redeemer.tag === "mint")) throw new Error("A native authorization receipt cannot have a Plutus mint redeemer.");
}

