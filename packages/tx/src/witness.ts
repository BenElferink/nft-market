import {
  Transaction,
  TransactionBody,
  TransactionHash,
  TransactionWitnessSet,
} from "@evolution-sdk/evolution";

export function assembleSignedCbor(unsignedCbor: string, witnessCbor: string): {
  cbor: string;
  hash: string;
} {
  const tx = Transaction.fromCBORHex(unsignedCbor);
  const extra = TransactionWitnessSet.fromCBORHex(witnessCbor);
  const existing = tx.witnessSet;
  const merged = new TransactionWitnessSet.TransactionWitnessSet({
    vkeyWitnesses: [...(existing.vkeyWitnesses ?? []), ...(extra.vkeyWitnesses ?? [])],
    nativeScripts: [...(existing.nativeScripts ?? []), ...(extra.nativeScripts ?? [])],
    bootstrapWitnesses: [...(existing.bootstrapWitnesses ?? []), ...(extra.bootstrapWitnesses ?? [])],
    plutusV1Scripts: [...(existing.plutusV1Scripts ?? []), ...(extra.plutusV1Scripts ?? [])],
    plutusV2Scripts: [...(existing.plutusV2Scripts ?? []), ...(extra.plutusV2Scripts ?? [])],
    plutusV3Scripts: [...(existing.plutusV3Scripts ?? []), ...(extra.plutusV3Scripts ?? [])],
    plutusData: [...(existing.plutusData ?? []), ...(extra.plutusData ?? [])],
    redeemers: existing.redeemers ?? extra.redeemers,
  });
  const signed = new Transaction.Transaction({
    body: tx.body,
    witnessSet: merged,
    isValid: tx.isValid,
    auxiliaryData: tx.auxiliaryData,
  });
  return {
    cbor: Transaction.toCBORHex(signed),
    hash: TransactionHash.toHex(TransactionBody.toHash(tx.body)),
  };
}

export function signedTxFromCbor(cbor: string): {
  tx: Transaction.Transaction;
  hash: string;
} {
  const tx = Transaction.fromCBORHex(cbor);
  return {
    tx,
    hash: TransactionHash.toHex(TransactionBody.toHash(tx.body)),
  };
}
