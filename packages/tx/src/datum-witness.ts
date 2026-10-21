import { CBOR, Data, Redeemer, Redeemers, ScriptDataHash, Transaction, TransactionBody, TransactionWitnessSet } from "@evolution-sdk/evolution";
import { blake2b } from "@noble/hashes/blake2.js";
import * as CostModel from "@evolution-sdk/evolution/CostModel";
import type { ProtocolParameters } from "@evolution-sdk/evolution/sdk/provider/Provider";
import { bytesToHex, hexToBytes } from "./hex.ts";
import { rawDatumWitnesses, readCborSlices, replaceTransactionWitness, transactionWitnessField, type CborSlice } from "./cbor-slices.ts";

export type AuthenticatedDatum = { hash: string; cbor: string; data: Data.Data };
const originalDatums = new WeakMap<Transaction.Transaction, readonly AuthenticatedDatum[]>();

export function serializeDatumTransaction(tx: Transaction.Transaction): string {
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
  if (bytesToHex(Transaction.extractBodyBytes(hexToBytes(cbor))) !== bytesToHex(Transaction.extractBodyBytes(hexToBytes(unsignedCbor)))) throw new Error("Wallet witness assembly changed the transaction body.");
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

function validateDatumWire(bytes: Uint8Array, item: CborSlice): void {
  if (item.major === 3 || item.major === 7) throw new Error("Marketplace datum contains non-Plutus CBOR.");
  if (item.major >= 2 && item.major <= 5 && item.headerEnd - item.start === 9) throw new Error("Eight-byte datum length headers remain unsupported by the SDK semantic decoder (NFT-171).");
  if (item.major === 2 && item.argument !== null && item.argument > 64n) throw new Error("Marketplace datum bytes must use bounded Plutus chunks.");
  if (item.major === 6 && !(item.argument === 2n || item.argument === 3n || item.argument === 102n || item.argument !== null && (item.argument >= 121n && item.argument <= 127n || item.argument >= 1280n && item.argument <= 1400n))) throw new Error("Marketplace datum contains an unsupported Plutus tag.");
  for (const child of item.children) validateDatumWire(bytes, child);
  if (item.major === 5) {
    const keys = new Set<string>();
    for (let index = 0; index < item.children.length; index += 2) {
      const key = item.children[index]!;
      const semantic = Data.toCBORHex(Data.fromCBORHex(bytesToHex(bytes.subarray(key.start, key.end))), CBOR.CANONICAL_OPTIONS);
      if (keys.has(semantic)) throw new Error("Marketplace datum contains duplicate semantic map keys.");
      keys.add(semantic);
    }
  }
}

/** Authenticate original bytes and validate bounded, unambiguous Plutus data.
 * Witness serialization copies those exact bytes; no SDK round-trip is needed. */
export function authenticateDatum(cbor: string, hash: string): AuthenticatedDatum {
  if (!/^[a-f0-9]{64}$/i.test(hash) || !/^(?:[a-f0-9]{2}){1,32768}$/i.test(cbor)) throw new Error("Malformed marketplace datum preimage.");
  const encoded = cbor.toLowerCase();
  if (bytesToHex(blake2b(hexToBytes(encoded), { dkLen: 32 })) !== hash.toLowerCase()) throw new Error("Marketplace datum hash does not match its original CBOR.");
  const wire = readCborSlices(encoded);
  validateDatumWire(wire.bytes, wire.root);
  return { hash: hash.toLowerCase(), cbor: encoded, data: Data.fromCBORHex(encoded) };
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
