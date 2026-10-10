const MASK = (1n << 64n) - 1n;

const IV = [
  0x6a09e667f3bcc908n,
  0xbb67ae8584caa73bn,
  0x3c6ef372fe94f82bn,
  0xa54ff53a5f1d36f1n,
  0x510e527fade682d1n,
  0x9b05688c2b3e6c1fn,
  0x1f83d9abfb41bd6bn,
  0x5be0cd19137e2179n,
];

const SIGMA = [
  [0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15],
  [14, 10, 4, 8, 9, 15, 13, 6, 1, 12, 0, 2, 11, 7, 5, 3],
  [11, 8, 12, 0, 5, 2, 15, 13, 10, 14, 3, 6, 7, 1, 9, 4],
  [7, 9, 3, 1, 13, 12, 11, 14, 2, 6, 5, 10, 4, 0, 15, 8],
  [9, 0, 5, 7, 2, 4, 10, 15, 14, 1, 11, 12, 6, 8, 3, 13],
  [2, 12, 6, 10, 0, 11, 8, 3, 4, 13, 7, 5, 15, 14, 1, 9],
  [12, 5, 1, 15, 14, 13, 4, 10, 0, 7, 6, 3, 9, 2, 8, 11],
  [13, 11, 7, 14, 12, 1, 3, 9, 5, 0, 15, 4, 8, 6, 2, 10],
  [6, 15, 14, 9, 11, 3, 0, 8, 12, 2, 13, 7, 1, 4, 10, 5],
  [10, 2, 8, 4, 7, 6, 1, 5, 15, 11, 9, 14, 3, 12, 13, 0],
];

function rotr(x: bigint, n: number): bigint {
  return ((x >> BigInt(n)) | (x << BigInt(64 - n))) & MASK;
}

function add(a: bigint, b: bigint): bigint {
  return (a + b) & MASK;
}

function g(v: bigint[], a: number, b: number, c: number, d: number, x: bigint, y: bigint) {
  v[a] = add(add(v[a]!, v[b]!), x);
  v[d] = rotr(v[d]! ^ v[a]!, 32);
  v[c] = add(v[c]!, v[d]!);
  v[b] = rotr(v[b]! ^ v[c]!, 24);
  v[a] = add(add(v[a]!, v[b]!), y);
  v[d] = rotr(v[d]! ^ v[a]!, 16);
  v[c] = add(v[c]!, v[d]!);
  v[b] = rotr(v[b]! ^ v[c]!, 63);
}

function compress(h: bigint[], block: Uint8Array, t0: bigint, t1: bigint, last: boolean) {
  const m: bigint[] = [];
  for (let i = 0; i < 16; i += 1) {
    let word = 0n;
    for (let b = 0; b < 8; b += 1) word |= BigInt(block[i * 8 + b] ?? 0) << BigInt(8 * b);
    m.push(word);
  }
  const v = h.slice();
  for (let i = 0; i < 8; i += 1) v.push(IV[i]!);
  v[12] = (v[12]! ^ t0) & MASK;
  v[13] = (v[13]! ^ t1) & MASK;
  if (last) v[14] = (v[14]! ^ MASK) & MASK;
  for (let round = 0; round < 12; round += 1) {
    const s = SIGMA[round % 10]!;
    g(v, 0, 4, 8, 12, m[s[0]!]!, m[s[1]!]!);
    g(v, 1, 5, 9, 13, m[s[2]!]!, m[s[3]!]!);
    g(v, 2, 6, 10, 14, m[s[4]!]!, m[s[5]!]!);
    g(v, 3, 7, 11, 15, m[s[6]!]!, m[s[7]!]!);
    g(v, 0, 5, 10, 15, m[s[8]!]!, m[s[9]!]!);
    g(v, 1, 6, 11, 12, m[s[10]!]!, m[s[11]!]!);
    g(v, 2, 7, 8, 13, m[s[12]!]!, m[s[13]!]!);
    g(v, 3, 4, 9, 14, m[s[14]!]!, m[s[15]!]!);
  }
  for (let i = 0; i < 8; i += 1) h[i] = (h[i]! ^ v[i]! ^ v[i + 8]!) & MASK;
}

/** Unkeyed BLAKE2b. Cardano key hashes use 28-byte output. */
export function blake2b(data: Uint8Array, outlen: number): Uint8Array {
  if (outlen < 1 || outlen > 64) throw new Error("blake2b output length out of range");
  const h = IV.slice();
  h[0] = (h[0]! ^ 0x01010000n ^ BigInt(outlen)) & MASK;
  let offset = 0;
  let counter = 0n;
  const block = new Uint8Array(128);
  while (data.length - offset > 128) {
    block.set(data.subarray(offset, offset + 128));
    counter += 128n;
    compress(h, block, counter & MASK, counter >> 64n, false);
    offset += 128;
  }
  block.fill(0);
  const rest = data.subarray(offset);
  block.set(rest);
  counter += BigInt(rest.length);
  compress(h, block, counter & MASK, counter >> 64n, true);
  const out = new Uint8Array(outlen);
  for (let i = 0; i < outlen; i += 1) {
    out[i] = Number((h[Math.floor(i / 8)]! >> BigInt((i % 8) * 8)) & 0xffn);
  }
  return out;
}

export function blake2b224(data: Uint8Array): Uint8Array {
  return blake2b(data, 28);
}
