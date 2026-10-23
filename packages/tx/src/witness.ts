import {
  KeyHash,
  Transaction,
  TransactionBody,
  TransactionHash,
  TransactionWitnessSet,
  VKey,
} from "@evolution-sdk/evolution";
import { decodeDatumTransaction, serializeWalletWitnessTransaction } from "./datum-witness.ts";
import { transactionBodyBytes } from "./cbor-slices.ts";

function validateWitnesses(tx: Transaction.Transaction, bodyHash: TransactionHash.TransactionHash): void {
  if (tx.isValid !== true) throw new Error("Collateral-only transactions are not supported.");
  const digest = TransactionHash.toBytes(bodyHash);
  const witnesses = tx.witnessSet.vkeyWitnesses ?? [];
  if (witnesses.length === 0) throw new Error("A wallet signature is required.");
  // Current builders use Shelley key addresses. Byron bootstrap signatures need
  // separate address/attribute verification and are deliberately unsupported.
  if (tx.witnessSet.bootstrapWitnesses?.length) throw new Error("Bootstrap witnesses are unsupported.");
  const signedKeys = new Set<string>();
  for (const witness of witnesses) {
    if (!VKey.verify(witness.vkey, digest, witness.signature.bytes)) {
      throw new Error("Wallet witness does not sign this transaction body.");
    }
    signedKeys.add(KeyHash.toHex(KeyHash.fromVKey(witness.vkey)));
  }
  for (const signer of tx.body.requiredSigners ?? []) {
    if (!signedKeys.has(KeyHash.toHex(signer))) throw new Error("A required wallet signature is missing.");
  }
  if (tx.body.ttl === undefined || tx.body.ttl <= (tx.body.validityIntervalStart ?? 0n)) {
    throw new Error("A finite transaction validity interval is required.");
  }
}

export function assembleSignedCbor(unsignedCbor: string, witnessCbor: string): { cbor: string; hash: string } {
  const tx = decodeDatumTransaction(unsignedCbor), bodyHash = TransactionBody.toHashFromBytes(transactionBodyBytes(unsignedCbor));
  const extra = TransactionWitnessSet.fromCBORHex(witnessCbor);
  // CIP-30 partial signing adds keys only. Scripts, datums, or redeemers must
  // remain exactly those evaluated by the builder.
  if (extra.nativeScripts?.length || extra.bootstrapWitnesses?.length || extra.plutusV1Scripts?.length ||
      extra.plutusV2Scripts?.length || extra.plutusV3Scripts?.length || extra.plutusData?.length || extra.redeemers) {
    throw new Error("Wallet witness may contain only key signatures.");
  }
  const byKey = new Map<string, TransactionWitnessSet.VKeyWitness>();
  for (const witness of [...(tx.witnessSet.vkeyWitnesses ?? []), ...(extra.vkeyWitnesses ?? [])]) {
    const key = VKey.toHex(witness.vkey);
    const prior = byKey.get(key);
    if (prior && prior.signature.bytes.some((byte, index) => byte !== witness.signature.bytes[index])) {
      throw new Error("Conflicting signatures for one wallet key.");
    }
    byKey.set(key, witness);
  }
  const merged = new TransactionWitnessSet.TransactionWitnessSet({
    ...tx.witnessSet,
    vkeyWitnesses: [...byKey.values()],
  });
  const signed = new Transaction.Transaction({
    body: tx.body,
    witnessSet: merged,
    isValid: tx.isValid,
    auxiliaryData: tx.auxiliaryData,
  });
  validateWitnesses(signed, bodyHash);
  // Preserve the exact datum/redeemer encodings evaluated before CIP-30
  // signing. A new domain object alone loses the transaction's format cache.
  const cbor = serializeWalletWitnessTransaction(signed, unsignedCbor);
  return { cbor, hash: TransactionHash.toHex(bodyHash) };
}

export function signedTxFromCbor(cbor: string): { tx: Transaction.Transaction; hash: string } {
  const tx = decodeDatumTransaction(cbor), bodyHash = TransactionBody.toHashFromBytes(transactionBodyBytes(cbor));
  validateWitnesses(tx, bodyHash);
  return { tx, hash: TransactionHash.toHex(bodyHash) };
}
