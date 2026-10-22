import { CBOR, Data, Redeemer, Redeemers, ScriptDataHash, Transaction, TransactionBody, TransactionWitnessSet } from "@evolution-sdk/evolution";
import { blake2b } from "@noble/hashes/blake2.js";
import * as CostModel from "@evolution-sdk/evolution/CostModel";
import type { ProtocolParameters } from "@evolution-sdk/evolution/sdk/provider/Provider";
import { bytesToHex, hexToBytes } from "./hex.ts";
import { cborForSemanticRead, rawDatumWitnesses, replaceTransactionWitness, transactionBodyBytes, transactionWitnessField } from "./cbor-slices.ts";
import { decodeDatumCbor } from "./datum-codec.ts";

export type AuthenticatedDatum = { hash: string; cbor: string; data: Data.Data };
const originalDatums = new WeakMap<Transaction.Transaction, readonly AuthenticatedDatum[]>();
const originalTransactions = new WeakMap<Transaction.Transaction, Readonly<{ cbor: string; snapshot: string }>>();
const semanticSnapshot = (tx: Transaction.Transaction) => Transaction.toCBORHex(new Transaction.Transaction({ ...tx }));

/** SDK domain decoding narrows only datum-witness length headers. Keep the
 * complete original transaction for exact subsequent serialization; no body,
 * script, redeemer or auxiliary-data encoding is changed for this read. */
export function decodeDatumTransaction(cbor: string): Transaction.Transaction {
  const preimages = rawDatumWitnesses(cbor);
  const datums = preimages.map(raw => authenticateDatum(raw, bytesToHex(blake2b(hexToBytes(raw), { dkLen: 32 }))));
  const field = transactionWitnessField(cbor, 4n);
  const semantic = field === undefined ? cbor : replaceTransactionWitness(cbor, 4n, cborForSemanticRead(field));
  const tx = Transaction.fromCBORHex(semantic);
  originalDatums.set(tx, datums);
  originalTransactions.set(tx, Object.freeze({ cbor: cbor.toLowerCase(), snapshot: semanticSnapshot(tx) }));
  return tx;
}

export function serializeDatumTransaction(tx: Transaction.Transaction): string {
  const original = originalTransactions.get(tx);
  if (original) {
    if (semanticSnapshot(tx) !== original.snapshot) throw new Error("Decoded transaction changed after its original wire was recorded. Rebuild before signing.");
    return original.cbor;
  }
  const encoded = Transaction.toCBORHex(tx), datums = originalDatums.get(tx);
  if (!datums) return encoded;
  const set = CBOR.encodeTaggedValue(258, CBOR.encodeArrayAsDefinite(datums.map(datum => hexToBytes(datum.cbor))));
  return replaceTransactionWitness(encoded, 4n, bytesToHex(set));
}

/** CIP-30 changes only key witnesses. Copy the original body, scripts, datums,
 * redeemers and auxiliary data as wire slices instead of re-encoding them. */
export function serializeWalletWitnessTransaction(signed: Transaction.Transaction, unsignedCbor: string): string {
  const keys = transactionWitnessField(Transaction.toCBORHex(signed), 0n);
  if (keys === undefined) throw new Error("Wallet key witnesses are missing.");
  const cbor = replaceTransactionWitness(unsignedCbor, 0n, keys);
  if (bytesToHex(transactionBodyBytes(cbor)) !== bytesToHex(transactionBodyBytes(unsignedCbor))) throw new Error("Wallet witness assembly changed the transaction body.");
  return cbor;
}

/** Extract original preimages, including widths/chunks absent from Data values. */
export function datumWitnessPreimages(cbor: string): string[] { return rawDatumWitnesses(cbor); }

/** Format metadata for existing synthetic mutation fixtures. Actual signing
 * always uses original wire slices, including forms this encoder cannot replay. */
export function walletWitnessFormat(cbor: string): CBOR.CBORFormat {
  function positional(format: CBOR.CBORFormat): CBOR.CBORFormat {
    if (format._tag === "array") return { ...format, children: format.children.map(positional) };
    if (format._tag === "tag") return { ...format, child: positional(format.child) };
    if (format._tag === "map") {
      const { keyOrder: _keyOrder, ...rest } = format;
      return { ...rest, entries: format.entries.map(([key, value]) => [positional(key), positional(value)] as const) };
    }
    return format;
  }
  const captured = CBOR.fromCBORHexWithFormat(cbor);
  if (!Array.isArray(captured.value) || captured.format._tag !== "array" || !(captured.value[1] instanceof Map)) throw new Error("Malformed transaction witness encoding.");
  const witness = captured.format.children[1];
  if (witness?._tag !== "map") throw new Error("Malformed transaction witness format.");
  const datumIndex = [...captured.value[1].keys()].findIndex(key => key === 4n);
  if (datumIndex < 0) return captured.format;
  return { ...captured.format, children: captured.format.children.map((child, index) => index === 1 ? { ...witness, entries: witness.entries.map((entry, position) => position === datumIndex ? [entry[0], positional(entry[1])] as const : entry) } : child) };
}

/** Authenticate original bytes and validate bounded, unambiguous Plutus data.
 * Witness serialization copies those exact bytes; no SDK round-trip is needed. */
export function authenticateDatum(cbor: string, hash: string): AuthenticatedDatum {
  if (!/^[a-f0-9]{64}$/i.test(hash) || !/^(?:[a-f0-9]{2}){1,32768}$/i.test(cbor)) throw new Error("Malformed marketplace datum preimage.");
  const encoded = cbor.toLowerCase();
  if (bytesToHex(blake2b(hexToBytes(encoded), { dkLen: 32 })) !== hash.toLowerCase()) throw new Error("Marketplace datum hash does not match its original CBOR.");
  return { hash: hash.toLowerCase(), cbor: encoded, data: decodeDatumCbor(encoded) };
}

function costs(model: Record<string, number> | undefined): CostModel.CostModel {
  if (!model || Object.keys(model).length === 0) throw new Error("Script language cost model is unavailable.");
  const values = Object.keys(model).map((_, index) => model[String(index)]);
  if (values.some(value => !Number.isSafeInteger(value))) throw new Error("Malformed script language cost model.");
  return new CostModel.CostModel({ costs: values.map(value => BigInt(value!)) });
}

/** Add witnesses without changing spent outputs to inline datums. */
export function withDatumWitnesses(tx: Transaction.Transaction, datums: readonly AuthenticatedDatum[], protocol: ProtocolParameters): Transaction.Transaction {
  if (!datums.length) return tx;
  if (!tx.witnessSet.redeemers?.size) throw new Error("Datum witnesses require a Plutus spending transaction.");
  const byHash = new Map<string, AuthenticatedDatum>();
  for (const datum of datums) {
    const authenticated = authenticateDatum(datum.cbor, datum.hash);
    byHash.set(authenticated.hash, authenticated);
  }
  // Provider resolution order is not stable. A deterministic set order keeps
  // draft/final evaluation and returned scriptDataHash on the identical body.
  const witnesses = [...byHash.values()].sort((left, right) => left.hash < right.hash ? -1 : left.hash > right.hash ? 1 : 0), data = witnesses.map(witness => witness.data);
  if (tx.witnessSet.plutusData?.some(existing => !data.some(authenticated => Data.equals(existing, authenticated)))) throw new Error("Unexpected unauthenticated datum witness in marketplace transaction.");
  const empty = () => new CostModel.CostModel({ costs: [] });
  // Venue builders attach the authenticated bytecode; this narrow bridge does
  // not infer language from a venue label or an unverified reference script.
  const models = new CostModel.CostModels({
    PlutusV1: tx.witnessSet.plutusV1Scripts?.length ? costs(protocol.costModels.PlutusV1) : empty(),
    PlutusV2: tx.witnessSet.plutusV2Scripts?.length ? costs(protocol.costModels.PlutusV2) : empty(),
    PlutusV3: tx.witnessSet.plutusV3Scripts?.length ? costs(protocol.costModels.PlutusV3) : empty(),
  });
  if (!tx.witnessSet.plutusV1Scripts?.length && !tx.witnessSet.plutusV2Scripts?.length && !tx.witnessSet.plutusV3Scripts?.length) throw new Error("Hash-datum bridge requires an authenticated attached spending script.");
  const redeemers = tx.witnessSet.redeemers;
  const redeemerBytes = redeemers._tag === "RedeemerMap" ? Redeemers.toCBORBytesMap(redeemers) : Redeemers.toCBORBytes(redeemers);
  const datumBytes = CBOR.encodeTaggedValue(258, CBOR.encodeArrayAsDefinite(witnesses.map(witness => hexToBytes(witness.cbor))));
  const languages = CostModel.languageViewsEncoding(models);
  const payload = new Uint8Array(redeemerBytes.length + datumBytes.length + languages.length);
  payload.set(redeemerBytes); payload.set(datumBytes, redeemerBytes.length); payload.set(languages, redeemerBytes.length + datumBytes.length);
  const result = new Transaction.Transaction({ ...tx,
    witnessSet: new TransactionWitnessSet.TransactionWitnessSet({ ...tx.witnessSet, plutusData: data }),
    body: new TransactionBody.TransactionBody({ ...tx.body, scriptDataHash: new ScriptDataHash.ScriptDataHash({ hash: blake2b(payload, { dkLen: 32 }) }) }),
  });
  originalDatums.set(result, witnesses);
  const wire = datumWitnessPreimages(serializeDatumTransaction(result));
  for (const datum of witnesses) if (!wire.includes(datum.cbor)) throw new Error("Serialized transaction changed an authenticated datum preimage.");
  return result;
}

export function transactionRedeemers(tx: Transaction.Transaction): Redeemer.Redeemer[] {
  const redeemers = tx.witnessSet.redeemers;
  if (!redeemers) return [];
  if (redeemers._tag === "RedeemerArray") return [...redeemers.value];
  return [...redeemers.toArray()];
}

export function assertEvaluationBudgets(tx: Transaction.Transaction, evaluated: readonly { redeemer_tag: Redeemer.RedeemerTag; redeemer_index: number; ex_units: Redeemer.ExUnits }[]): void {
  const redeemers = transactionRedeemers(tx);
  if (evaluated.length !== redeemers.length) throw new Error("Final datum-witness evaluation did not cover every spending redeemer.");
  for (const redeemer of redeemers) {
    const matches = evaluated.filter(row => row.redeemer_tag === redeemer.tag && BigInt(row.redeemer_index) === redeemer.index);
    if (matches.length !== 1 || matches[0]!.ex_units.mem > redeemer.exUnits.mem || matches[0]!.ex_units.steps > redeemer.exUnits.steps) throw new Error("Final datum-witness evaluation exceeds its declared execution budget. Refresh before signing.");
  }
}
