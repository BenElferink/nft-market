const alphabet = "qpzry9x8gf2tvdw0s3jn54khce6mua7l";
const generators = [0x3b6a57b2, 0x26508e6d, 0x1ea119fa, 0x3d4233dd, 0x2a1462b3];

/** Strict CIP-19 script identity for public catalog matching, without SDK/browser coupling. */
export function marketAddressIdentity(address: string): { paymentHash: string; network: "mainnet" | "testnet" } | null {
  if (address !== address.toLowerCase() && address !== address.toUpperCase()) return null;
  const value = address.toLowerCase(), split = value.lastIndexOf("1");
  if (split < 1 || value.length > 200 || split + 7 > value.length) return null;
  const hrp = value.slice(0, split);
  if (hrp !== "addr" && hrp !== "addr_test") return null;
  const data: number[] = [];
  for (const ch of value.slice(split + 1)) { const digit = alphabet.indexOf(ch); if (digit < 0) return null; data.push(digit); }
  const expanded = [...hrp].map(ch => ch.charCodeAt(0) >> 5).concat(0, [...hrp].map(ch => ch.charCodeAt(0) & 31), data);
  let checksum = 1;
  for (const digit of expanded) {
    const top = checksum >>> 25;
    checksum = ((checksum & 0x1ffffff) << 5) ^ digit;
    for (let bit = 0; bit < 5; bit++) if ((top >>> bit) & 1) checksum ^= generators[bit]!;
  }
  if (checksum !== 1) return null;
  const bytes: number[] = [];
  let acc = 0, bits = 0;
  for (const digit of data.slice(0, -6)) {
    acc = ((acc << 5) | digit) & 0xfff; bits += 5;
    while (bits >= 8) { bits -= 8; bytes.push((acc >> bits) & 255); }
  }
  if (bits >= 5 || ((acc << (8 - bits)) & 255) !== 0) return null;
  const header = bytes[0];
  if (header === undefined) return null;
  const type = header >> 4, network = header & 15;
  if (![1, 3, 5, 7].includes(type) || network > 1 || (network === 1) !== (hrp === "addr")) return null;
  if ((type === 1 || type === 3) && bytes.length !== 57 || type === 7 && bytes.length !== 29) return null;
  // Pointer forms need their own canonical variable-integer decoder before discovery.
  if (type === 5) return null;
  return { paymentHash: bytes.slice(1, 29).map(byte => byte.toString(16).padStart(2, "0")).join(""), network: network === 1 ? "mainnet" : "testnet" };
}
