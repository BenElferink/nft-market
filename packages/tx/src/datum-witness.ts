import { CBOR, Data, Redeemer, Redeemers, ScriptDataHash, Transaction, TransactionBody, TransactionWitnessSet } from "@evolution-sdk/evolution";
import { blake2b } from "@noble/hashes/blake2.js";
import * as CostModel from "@evolution-sdk/evolution/CostModel";
import type { ProtocolParameters } from "@evolution-sdk/evolution/sdk/provider/Provider";
import { bytesToHex, hexToBytes } from "./hex.ts";

export type AuthenticatedDatum = { hash: string; cbor: string; data: Data.Data };
const formats = new WeakMap<Transaction.Transaction, CBOR.CBORFormat>();
const originalDatums = new WeakMap<Transaction.Transaction, readonly AuthenticatedDatum[]>();

/** The public decoder converts CBOR bignum tags to bigint even when they encode
 * zero. Restore that explicit wrapper before replaying its captured format.
 * The exact-byte comparison below still rejects any form we cannot reconstruct. */
function originalCborValue(value: CBOR.CBOR, format: CBOR.CBORFormat): CBOR.CBOR {
  if (typeof value === "bigint" && format._tag === "tag") {
    const magnitude = value >= 0n ? value : -value - 1n;
    const raw = magnitude.toString(16);
    return { _tag: "Tag", tag: value >= 0n ? 2 : 3, value: hexToBytes(raw.length % 2 ? "0" + raw : raw) };
  }
  if (CBOR.isTag(value) && format._tag === "tag") return { ...value, value: originalCborValue(value.value, format.child) };
  if (Array.isArray(value) && format._tag === "array") return value.map((item, index) => originalCborValue(item, format.children[index]!));
  if (value instanceof Map && format._tag === "map") return new Map([...value].map(([key, item], index) => {
    const entry = format.entries[index]!;
    return [originalCborValue(key, entry[0]), originalCborValue(item, entry[1])];
  }));
  return value;
}
function containsOriginalDataTag(value: CBOR.CBOR): boolean {
  if (CBOR.isTag(value)) return value.tag === 102 || value.tag === 2 || value.tag === 3 || containsOriginalDataTag(value.value);
  if (Array.isArray(value)) return value.some(containsOriginalDataTag);
  if (value instanceof Map) return [...value].some(([key, item]) => containsOriginalDataTag(key) || containsOriginalDataTag(item));
  return false;
}
function originalDatumValue(cbor: string): CBOR.CBOR {
  const captured = CBOR.fromCBORHexWithFormat(cbor);
  return originalCborValue(captured.value, captured.format);
}

function positionalMapFormats(format: CBOR.CBORFormat): CBOR.CBORFormat {
  if (format._tag === "array") return { ...format, children: format.children.map(positionalMapFormats) };
  if (format._tag === "tag") return { ...format, child: positionalMapFormats(format.child) };
  if (format._tag === "map") {
    // Data.FromCDDL uses BoundedBytes map keys. The SDK's map-key equality
    // does not equate them with decoded Uint8Arrays, so replay by the original
    // authenticated insertion positions within datum maps only.
    const { keyOrder: _keyOrder, ...rest } = format;
    return { ...rest, entries: format.entries.map(([key, value]) => [positionalMapFormats(key), positionalMapFormats(value)] as const) };
  }
  return format;
}

export function serializeDatumTransaction(tx: Transaction.Transaction): string {
  const format = formats.get(tx);
  const datums = originalDatums.get(tx);
  if (!format || !datums) return format ? Transaction.toCBORHexWithFormat(tx, format) : Transaction.toCBORHex(tx);
  const captured = CBOR.fromCBORHexWithFormat(Transaction.toCBORHex(tx));
  if (!Array.isArray(captured.value) || !(captured.value[1] instanceof Map)) throw new Error("Malformed transaction while preserving datum witnesses.");
  // Format metadata describes container shapes and integer widths; it cannot
  // change a short constructor into a general tag-102 constructor. Replay the
  // authenticated CBOR values as well as their encoding metadata.
  const datumSet = captured.value[1].get(4n);
  if (!CBOR.isTag(datumSet) || datumSet.tag !== 258) throw new Error("Malformed datum witness set while retaining original preimages.");
  captured.value[1].set(4n, { ...datumSet, value: datums.map(datum => originalDatumValue(datum.cbor)) });
  return CBOR.toCBORHexWithFormat(captured.value, format);
}

/** CIP-30 adds only key witnesses. Keep the original body and every original
 * script/datum/redeemer value, including general constructors, byte-for-byte. */
export function serializeWalletWitnessTransaction(signed: Transaction.Transaction, unsignedCbor: string): string {
  const original = CBOR.fromCBORHexWithFormat(unsignedCbor), updated = CBOR.fromCBORHexWithFormat(Transaction.toCBORHex(signed));
  original.value = originalCborValue(original.value, original.format);
  if (!Array.isArray(original.value) || !(original.value[1] instanceof Map) || !Array.isArray(updated.value) || !(updated.value[1] instanceof Map)) throw new Error("Malformed wallet witness transaction.");
  const keys = updated.value[1].get(0n);
  if (keys === undefined) throw new Error("Wallet key witnesses are missing.");
  original.value[1].set(0n, keys);
  const cbor = CBOR.toCBORHexWithFormat(original.value, original.format);
  if (bytesToHex(Transaction.extractBodyBytes(hexToBytes(cbor))) !== bytesToHex(Transaction.extractBodyBytes(hexToBytes(unsignedCbor)))) throw new Error("Wallet witness assembly changed the transaction body.");
  return cbor;
}

/** Extract actual wire preimages without reconstructing Data's default CBOR. */
export function datumWitnessPreimages(cbor: string): string[] {
  const captured = CBOR.fromCBORHexWithFormat(cbor);
  if (!Array.isArray(captured.value) || captured.format._tag !== "array" || !(captured.value[1] instanceof Map)) throw new Error("Malformed serialized transaction.");
  const witness = captured.value[1], witnessFormat = captured.format.children[1];
  if (witnessFormat?._tag !== "map") throw new Error("Malformed serialized witness map.");
  const datumIndex = [...witness.keys()].findIndex(key => key === 4n);
  if (datumIndex < 0) return [];
  const set = witness.get(4n), tagFormat = witnessFormat.entries[datumIndex]?.[1];
  if (!CBOR.isTag(set) || set.tag !== 258 || !Array.isArray(set.value) || tagFormat?._tag !== "tag" || tagFormat.child._tag !== "array") throw new Error("Malformed serialized datum witness set.");
  const childFormats = tagFormat.child.children;
  return set.value.map((value, index) => CBOR.toCBORHexWithFormat(originalCborValue(value, childFormats[index]!), childFormats[index]!));
}

/** Preserve supplied witness bytes when adding wallet keys to evaluated CBOR. */
export function walletWitnessFormat(cbor: string): CBOR.CBORFormat {
  const captured = CBOR.fromCBORHexWithFormat(cbor);
  if (!Array.isArray(captured.value) || captured.format._tag !== "array" || !(captured.value[1] instanceof Map)) throw new Error("Malformed transaction witness encoding.");
  const witness = captured.format.children[1];
  if (witness?._tag !== "map") throw new Error("Malformed transaction witness format.");
  const datumIndex = [...captured.value[1].keys()].findIndex(key => key === 4n);
  if (datumIndex < 0) return captured.format;
  return { ...captured.format, children: captured.format.children.map((child, index) => index === 1 ? { ...witness, entries: witness.entries.map((entry, position) => position === datumIndex ? [entry[0], positionalMapFormats(entry[1])] as const : entry) } : child) };
}

/**
 * Authenticate the actual original bytes, then prove the public SDK's format
 * encoder can preserve them. Datum hashes do not authenticate a semantically
 * equivalent re-encoding (JPG v2 uses a different map form from Data defaults).
 */
export function authenticateDatum(cbor: string, hash: string): AuthenticatedDatum {
  if (!/^[a-f0-9]{64}$/i.test(hash) || !/^(?:[a-f0-9]{2}){1,32768}$/i.test(cbor)) throw new Error("Malformed marketplace datum preimage.");
  const encoded = cbor.toLowerCase(), data = Data.fromCBORHex(encoded);
  if (bytesToHex(blake2b(hexToBytes(encoded), { dkLen: 32 })) !== hash.toLowerCase()) throw new Error("Marketplace datum hash does not match its original CBOR.");
  const captured = CBOR.fromCBORHexWithFormat(encoded);
  const original = originalCborValue(captured.value, captured.format);
  const normal = CBOR.toCBORHexWithFormat(Data.plutusDataToCBORValue(data), positionalMapFormats(captured.format));
  if (CBOR.toCBORHexWithFormat(original, captured.format) !== encoded || (normal !== encoded && !containsOriginalDataTag(original))) throw new Error("This datum CBOR form cannot be preserved by the installed SDK. This venue action remains disabled for that output.");
  return { hash: hash.toLowerCase(), cbor: encoded, data };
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
  // TransactionWitnessSet's default codec uses definite containers even though
  // Data.toDatumHash uses the original CML data encoding. Preserve each exact
  // datum's public CBOR format tree in the final transaction, rather than
  // treating a decoded semantic equality as proof of byte equality.
  const captured = CBOR.fromCBORHexWithFormat(Transaction.toCBORHex(result));
  if (!Array.isArray(captured.value) || captured.format._tag !== "array") throw new Error("Unexpected transaction CBOR format.");
  const witness = captured.value[1], witnessFormat = captured.format.children[1];
  if (!(witness instanceof Map) || witnessFormat?._tag !== "map") throw new Error("Unexpected transaction witness format.");
  const datumIndex = [...witness.keys()].findIndex(key => key === 4n), old = witnessFormat.entries[datumIndex]?.[1];
  if (datumIndex < 0 || old?._tag !== "tag" || old.child._tag !== "array") throw new Error("Missing tagged datum witness set.");
  const dataFormat: CBOR.CBORFormat = { ...old, child: { ...old.child, children: witnesses.map(item => positionalMapFormats(CBOR.fromCBORHexWithFormat(item.cbor).format)) } };
  const entries = witnessFormat.entries.map((entry, index) => index === datumIndex ? [entry[0], dataFormat] as const : entry);
  const format: CBOR.CBORFormat = { ...captured.format, children: captured.format.children.map((child, index) => index === 1 ? { ...witnessFormat, entries } : child) };
  formats.set(result, format);
  originalDatums.set(result, witnesses);
  const encoded = serializeDatumTransaction(result);
  const wire = datumWitnessPreimages(encoded);
  for (const datum of datums) if (!wire.includes(datum.cbor)) throw new Error("Serialized transaction changed an authenticated datum preimage.");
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
