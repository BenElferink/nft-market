import { CBOR, Data, DatumHash } from "@evolution-sdk/evolution";

type Node = { constructor?: number; fields?: Node[]; bytes?: string; int?: number; list?: Node[]; map?: Array<{ k: Node; v: Node }> };
export function historicalJpgData(node: unknown): Data.Data {
  const value = node as Node;
  if (typeof value.bytes === "string") return Uint8Array.from(value.bytes.match(/../g) ?? [], pair => Number.parseInt(pair, 16));
  if (value.int !== undefined && Number.isSafeInteger(value.int)) return BigInt(value.int);
  if (value.list) return value.list.map(historicalJpgData);
  if (value.map) return new Map(value.map.map(({ k, v }) => [historicalJpgData(k), historicalJpgData(v)]));
  if (typeof value.constructor === "number" && value.fields) return new Data.Constr({ index: BigInt(value.constructor), fields: value.fields.map(historicalJpgData) });
  throw new Error("Malformed historical Plutus datum node.");
}

/** A recorded datum hash proves which exact original serialization was used. */
export function historicalJpgPreimage(datum: { hash: string; value: unknown }): { data: Data.Data; cbor: string } {
  const data = historicalJpgData(datum.value);
  const base = { mode: "custom" as const, useIndefiniteArrays: true, useIndefiniteMaps: true, useDefiniteForEmpty: true, sortMapKeys: false, useMinimalEncoding: true };
  const variants: CBOR.CodecOptions[] = [base, { ...base, useIndefiniteMaps: false }, { ...base, useIndefiniteArrays: false }, CBOR.CML_DEFAULT_OPTIONS];
  for (const options of variants) if (DatumHash.toHex(Data.toDatumHash(data, options)) === datum.hash) return { data, cbor: Data.toCBORHex(data, options) };
  throw new Error(`Recorded JPG datum preimage is not represented by the pinned encoding variants: ${datum.hash}`);
}
