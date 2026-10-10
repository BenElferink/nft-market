function isBytes(value: unknown): value is Uint8Array {
  return Object.prototype.toString.call(value) === "[object Uint8Array]";
}

export type CborValue =
  | number
  | bigint
  | string
  | Uint8Array
  | CborValue[]
  | Map<CborValue, CborValue>;

function writeUint(major: number, value: number | bigint, out: number[]) {
  const n = typeof value === "bigint" ? value : BigInt(value);
  if (n < 0n) throw new Error("CBOR unsigned value is negative");
  const head = major << 5;
  if (n < 24n) {
    out.push(head | Number(n));
    return;
  }
  const bytes = n < 0x100n ? 1 : n < 0x10000n ? 2 : n < 0x100000000n ? 4 : 8;
  out.push(head | (bytes === 1 ? 24 : bytes === 2 ? 25 : bytes === 4 ? 26 : 27));
  for (let shift = (bytes - 1) * 8; shift >= 0; shift -= 8) {
    out.push(Number((n >> BigInt(shift)) & 0xffn));
  }
}

export function encodeCbor(value: CborValue): Uint8Array {
  const out: number[] = [];
  write(value, out);
  return Uint8Array.from(out);
}

function write(value: CborValue, out: number[]) {
  if (typeof value === "number" || typeof value === "bigint") {
    const n = typeof value === "bigint" ? value : BigInt(value);
    if (n >= 0n) writeUint(0, n, out);
    else writeUint(1, -1n - n, out);
    return;
  }
  if (typeof value === "string") {
    const bytes = new TextEncoder().encode(value);
    writeUint(3, bytes.length, out);
    for (const byte of bytes) out.push(byte);
    return;
  }
  if (isBytes(value)) {
    writeUint(2, value.length, out);
    for (const byte of value) out.push(byte);
    return;
  }
  if (Array.isArray(value)) {
    writeUint(4, value.length, out);
    for (const item of value) write(item, out);
    return;
  }
  writeUint(5, value.size, out);
  for (const [key, item] of value) {
    write(key, out);
    write(item, out);
  }
}

export function decodeCbor(bytes: Uint8Array): CborValue {
  const [value, offset] = read(bytes, 0);
  if (offset !== bytes.length) throw new Error("CBOR has trailing bytes");
  return value;
}

function read(bytes: Uint8Array, offset: number): [CborValue, number] {
  if (offset >= bytes.length) throw new Error("CBOR ended early");
  const initial = bytes[offset]!;
  const major = initial >> 5;
  const info = initial & 0x1f;
  if (info === 31) throw new Error("indefinite CBOR is not accepted");
  let cursor = offset + 1;
  let length = BigInt(info);
  if (info >= 24) {
    const width = info === 24 ? 1 : info === 25 ? 2 : info === 26 ? 4 : info === 27 ? 8 : 0;
    if (!width) throw new Error("unsupported CBOR additional info");
    length = 0n;
    for (let i = 0; i < width; i += 1) length = (length << 8n) | BigInt(bytes[cursor + i] ?? 0);
    cursor += width;
  }
  if (major === 0) return [length <= BigInt(Number.MAX_SAFE_INTEGER) ? Number(length) : length, cursor];
  if (major === 1) {
    const n = -1n - length;
    return [n >= BigInt(Number.MIN_SAFE_INTEGER) ? Number(n) : n, cursor];
  }
  if (major === 6) return read(bytes, cursor);
  if (major === 2 || major === 3) {
    const size = Number(length);
    const slice = bytes.slice(cursor, cursor + size);
    if (slice.length !== size) throw new Error("CBOR string ended early");
    const copy = Uint8Array.from(slice);
    return [major === 2 ? copy : new TextDecoder().decode(copy), cursor + size];
  }
  if (major === 4) {
    const items: CborValue[] = [];
    for (let i = 0; i < length; i += 1) {
      const [item, next] = read(bytes, cursor);
      items.push(item);
      cursor = next;
    }
    return [items, cursor];
  }
  if (major === 5) {
    const map = new Map<CborValue, CborValue>();
    for (let i = 0; i < length; i += 1) {
      const [key, afterKey] = read(bytes, cursor);
      const [item, afterItem] = read(bytes, afterKey);
      map.set(key, item);
      cursor = afterItem;
    }
    return [map, cursor];
  }
  throw new Error(`unsupported CBOR major type ${major}`);
}
