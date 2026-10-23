import { bytesToHex, hexToBytes } from "./hex.ts";

/** Wire boundaries only: callers still decode and validate Cardano semantics.
 * Copying an authenticated slice avoids normalizing historical datum bytes. */
export type CborSlice = {
  start: number; headerEnd: number; end: number; major: number;
  argument: bigint | null; children: readonly CborSlice[];
};
const maximumBytes = 131_072, maximumNodes = 16_000, maximumDepth = 64;
function fail(): never { throw new Error("Malformed or oversized CBOR wire structure."); }

export function readCborSlices(hex: string): { bytes: Uint8Array; root: CborSlice } {
  if (typeof hex !== "string" || !hex.length || hex.length > maximumBytes * 2 || hex.length % 2 || !/^[a-f0-9]+$/i.test(hex)) fail();
  const bytes = hexToBytes(hex);
  let offset = 0, nodes = 0;
  function read(depth: number): CborSlice {
    if (++nodes > maximumNodes || depth > maximumDepth || offset >= bytes.length) fail();
    const start = offset, first = bytes[offset++]!, major = first >> 5, info = first & 31;
    if (info >= 28 && info !== 31) fail();
    let argument: bigint | null = BigInt(info);
    if (info === 31) {
      if (major < 2 || major > 5) fail();
      argument = null;
    } else if (info >= 24) {
      const width = 2 ** (info - 24);
      if (offset + width > bytes.length) fail();
      argument = 0n;
      for (let index = 0; index < width; index++) argument = (argument << 8n) | BigInt(bytes[offset++]!);
      if (major === 7 && info === 24 && argument < 32n) fail();
    }
    const headerEnd = offset, children: CborSlice[] = [];
    if (major === 2 || major === 3) {
      if (argument !== null) {
        if (argument > BigInt(bytes.length - offset)) fail();
        offset += Number(argument);
      } else {
        while (offset < bytes.length && bytes[offset] !== 255) {
          const child = read(depth + 1);
          if (child.major !== major || child.argument === null) fail();
          children.push(child);
        }
        if (bytes[offset++] !== 255) fail();
      }
    } else if (major === 4 || major === 5) {
      if (argument !== null) {
        // A map contributes a key and a value for every declared entry.
        const count = major === 5 ? argument + argument : argument;
        if (count > BigInt(maximumNodes - nodes) || count > BigInt(bytes.length - offset)) fail();
        for (let index = 0; index < Number(count); index++) children.push(read(depth + 1));
      } else {
        while (offset < bytes.length && bytes[offset] !== 255) children.push(read(depth + 1));
        if (bytes[offset++] !== 255 || major === 5 && children.length % 2) fail();
      }
    } else if (major === 6) children.push(read(depth + 1));
    return { start, headerEnd, end: offset, major, argument, children };
  }
  const root = read(0);
  if (offset !== bytes.length) fail();
  return { bytes, root };
}

function join(parts: readonly Uint8Array[]): Uint8Array {
  const output = new Uint8Array(parts.reduce((sum, part) => sum + part.length, 0));
  let offset = 0;
  for (const part of parts) { output.set(part, offset); offset += part.length; }
  return output;
}
function mapEntries(map: CborSlice): Array<{ key: bigint; keySlice: CborSlice; value: CborSlice }> {
  if (map.major !== 5) fail();
  const entries: Array<{ key: bigint; keySlice: CborSlice; value: CborSlice }> = [], seen = new Set<bigint>();
  for (let index = 0; index < map.children.length; index += 2) {
    const key = map.children[index]!, value = map.children[index + 1];
    if (key.major !== 0 || key.argument === null || seen.has(key.argument) || !value) fail();
    seen.add(key.argument); entries.push({ key: key.argument, keySlice: key, value });
  }
  return entries;
}
function transaction(hex: string) {
  const wire = readCborSlices(hex), { root } = wire;
  if (root.major !== 4 || root.children.length !== 4 || root.children[0]!.major !== 5 || root.children[1]!.major !== 5) fail();
  // Reject duplicate numeric fields before a domain decoder can collapse them.
  mapEntries(root.children[0]!);
  return { ...wire, witnesses: root.children[1]!, entries: mapEntries(root.children[1]!) };
}

export function transactionWitnessField(hex: string, key: bigint): string | undefined {
  const { bytes, entries } = transaction(hex), value = entries.find(entry => entry.key === key)?.value;
  return value ? bytesToHex(bytes.subarray(value.start, value.end)) : undefined;
}

/** Change only one witness value. All other fields, body bytes and datum
 * preimages remain original slices, including nonminimal/indefinite headers. */
export function replaceTransactionWitness(hex: string, key: bigint, encoded: string): string {
  if (key !== 0n && key !== 4n) throw new Error("Unsupported witness replacement.");
  const value = readCborSlices(encoded), wire = transaction(hex);
  const existing = wire.entries.some(entry => entry.key === key), count = wire.entries.length + (existing ? 0 : 1);
  if (count > 23) fail();
  const fields: Uint8Array[] = [];
  for (const entry of wire.entries) {
    fields.push(wire.bytes.subarray(entry.keySlice.start, entry.keySlice.end));
    fields.push(entry.key === key ? value.bytes : wire.bytes.subarray(entry.value.start, entry.value.end));
  }
  if (!existing) fields.push(new Uint8Array([Number(key)]), value.bytes);
  const header = existing ? wire.bytes.subarray(wire.witnesses.start, wire.witnesses.headerEnd) : new Uint8Array([0xa0 + count]);
  const ending = existing && wire.witnesses.argument === null ? new Uint8Array([255]) : new Uint8Array();
  return bytesToHex(join([wire.bytes.subarray(0, wire.witnesses.start), header, ...fields, ending, wire.bytes.subarray(wire.witnesses.end)]));
}

export function rawDatumWitnesses(hex: string): string[] {
  const encoded = transactionWitnessField(hex, 4n);
  if (encoded === undefined) return [];
  const { bytes, root } = readCborSlices(encoded);
  const array = root.major === 6 && root.argument === 258n ? root.children[0] : root;
  if (!array || array.major !== 4) fail();
  return array.children.map(item => bytesToHex(bytes.subarray(item.start, item.end)));
}

/** Disposable SDK read copy. Only eight-byte string/container length headers
 * are narrowed after the bounded parser has proved their actual lengths.
 * Tags, integers, chunks, map order and every other byte remain unchanged.
 * Never hash, evaluate, sign or submit this semantic copy as original wire. */
export function cborForSemanticRead(hex: string): string {
  const { bytes, root } = readCborSlices(hex);
  const output = new Uint8Array(bytes.length);
  let offset = 0;
  const copy = (start: number, end: number) => { output.set(bytes.subarray(start, end), offset); offset += end - start; };
  function write(item: CborSlice): void {
    if (item.major >= 2 && item.major <= 5 && item.headerEnd - item.start === 9 && item.argument !== null) {
      const length = item.argument, major = item.major << 5;
      if (length < 24n) output[offset++] = major | Number(length);
      else {
        const width = length <= 255n ? 1 : length <= 65535n ? 2 : 4;
        output[offset++] = major | (width === 1 ? 24 : width === 2 ? 25 : 26);
        for (let index = width - 1; index >= 0; index--) output[offset++] = Number((length >> BigInt(index * 8)) & 255n);
      }
    } else copy(item.start, item.headerEnd);
    let cursor = item.headerEnd;
    for (const child of item.children) {
      copy(cursor, child.start); write(child); cursor = child.end;
    }
    copy(cursor, item.end);
  }
  write(root);
  return bytesToHex(output.subarray(0, offset));
}

/** Original signing commitment, without any domain-decoder normalization. */
export function transactionBodyBytes(hex: string): Uint8Array {
  const { bytes, root } = transaction(hex), body = root.children[0]!;
  return bytes.slice(body.start, body.end);
}
