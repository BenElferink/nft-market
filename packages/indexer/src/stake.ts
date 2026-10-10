/** CIP-19 stake bech32 from a payment (or stake) address. Wallet pages query listings by this. */

const CHARSET = "qpzry9x8gf2tvdw0s3jn54khce6mua7l";
const CHARSET_MAP: Record<string, number> = {};
for (let i = 0; i < CHARSET.length; i += 1) CHARSET_MAP[CHARSET[i]!] = i;
const GEN = [0x3b6a57b2, 0x26508e6d, 0x1ea119fa, 0x3d4233dd, 0x2a1462b3];

function polymod(values: number[]): number {
  let chk = 1;
  for (const value of values) {
    const b = chk >>> 25;
    chk = ((chk & 0x1ffffff) << 5) ^ value;
    for (let i = 0; i < 5; i += 1) if ((b >>> i) & 1) chk ^= GEN[i]!;
  }
  return chk;
}

function hrpExpand(hrp: string): number[] {
  const out: number[] = [];
  for (const ch of hrp) out.push(ch.charCodeAt(0) >> 5);
  out.push(0);
  for (const ch of hrp) out.push(ch.charCodeAt(0) & 31);
  return out;
}

function decodeBech32(address: string): { hrp: string; bytes: Uint8Array } | null {
  const lower = address.toLowerCase();
  const split = lower.lastIndexOf("1");
  if (split < 1 || split + 7 > lower.length) return null;
  const hrp = lower.slice(0, split);
  const data: number[] = [];
  for (const ch of lower.slice(split + 1)) {
    const n = CHARSET_MAP[ch];
    if (n == null) return null;
    data.push(n);
  }
  if (polymod([...hrpExpand(hrp), ...data]) !== 1) return null;
  const words = data.slice(0, -6);
  let acc = 0;
  let bits = 0;
  const bytes: number[] = [];
  for (const word of words) {
    acc = (acc << 5) | word;
    bits += 5;
    if (bits >= 8) {
      bits -= 8;
      bytes.push((acc >> bits) & 0xff);
    }
  }
  return { hrp, bytes: Uint8Array.from(bytes) };
}

function encodeBech32(hrp: string, bytes: Uint8Array): string {
  let acc = 0;
  let bits = 0;
  const words: number[] = [];
  for (const b of bytes) {
    acc = (acc << 8) | b;
    bits += 8;
    while (bits >= 5) {
      bits -= 5;
      words.push((acc >> bits) & 31);
    }
  }
  if (bits > 0) words.push((acc << (5 - bits)) & 31);
  const values = [...hrpExpand(hrp), ...words, 0, 0, 0, 0, 0, 0];
  const mod = polymod(values) ^ 1;
  const checksum = Array.from({ length: 6 }, (_, i) => (mod >> (5 * (5 - i))) & 31);
  return `${hrp}1${[...words, ...checksum].map((w) => CHARSET[w]).join("")}`;
}

export function sellerStakeOf(seller?: string): string | undefined {
  const value = seller?.trim();
  if (!value || value === "unknown") return undefined;
  const lowerValue = value.toLowerCase();
  if (lowerValue.startsWith("stake1") || lowerValue.startsWith("stake_test1")) {
    const decodedStake = decodeBech32(value);
    return decodedStake?.bytes[0] != null && (decodedStake.bytes[0]! >> 4) === 14
      ? lowerValue
      : undefined;
  }
  const decoded = decodeBech32(value);
  if (!decoded || decoded.bytes.length < 1) return undefined;
  const header = decoded.bytes[0]!;
  const type = header >> 4;
  const network = header & 0x0f;
  if (type >= 14) {
    return type === 14 ? encodeBech32(network === 0 ? "stake_test" : "stake", decoded.bytes) : undefined;
  }
  if (type !== 0 || decoded.bytes.length < 57) return undefined;
  const stakeBytes = new Uint8Array(29);
  stakeBytes[0] = (14 << 4) | network;
  stakeBytes.set(decoded.bytes.subarray(29, 57), 1);
  const stakeHrp = decoded.hrp.includes("test") || network === 0 ? "stake_test" : "stake";
  return encodeBech32(stakeHrp, stakeBytes);
}
