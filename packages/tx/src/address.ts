export function sameAddress(a?: string | null, b?: string | null): boolean {
  if (!a || !b) return false;
  return a.trim().toLowerCase() === b.trim().toLowerCase();
}

/** Connected CIP-30 wallet: payment addresses we can spend, plus stake identity. */
export type WalletIdentity = {
  address: string | null;
  stakeAddress: string | null;
  addresses: string[];
};

export function emptyIdentity(): WalletIdentity {
  return { address: null, stakeAddress: null, addresses: [] };
}

export function identityFromAddresses(opts: {
  address?: string | null;
  stakeAddress?: string | null;
  addresses?: Iterable<string | null | undefined>;
}): WalletIdentity {
  const address = normalizeAddr(opts.address);
  const listed: string[] = [];
  const seen = new Set<string>();
  for (const value of [...(opts.addresses ?? []), address]) {
    const next = normalizeAddr(value);
    if (!next) continue;
    const key = next.toLowerCase();
    if (seen.has(key)) continue;
    seen.add(key);
    listed.push(next);
  }
  const givenStake = normalizeAddr(opts.stakeAddress);
  const stakeAddress =
    (givenStake && isStakeHrp(givenStake) ? stakeAddressFrom(givenStake) : null) ||
    (givenStake && !isStakeHrp(givenStake)
      ? stakeAddressFrom(givenStake)
      : null) ||
    (address ? stakeAddressFrom(address) : null) ||
    firstStake(listed);
  return {
    address: address ?? listed[0] ?? null,
    stakeAddress,
    addresses: listed,
  };
}

export function sessionIdentity(session: {
  address?: string | null;
  stakeAddress?: string | null;
  addresses?: string[];
}): WalletIdentity {
  return identityFromAddresses(session);
}

/** True when the CIP-30 payment set includes this exact address, or the same payment key. */
export function controlsPayment(
  identity: WalletIdentity,
  target?: string | null,
): boolean {
  const needle = normalizeAddr(target);
  if (!needle || identity.addresses.length === 0) return false;
  if (identity.addresses.some((item) => sameAddress(item, needle))) return true;
  return identity.addresses.some((item) => samePaymentKey(item, needle));
}

/**
 * Same CIP-1852 account (shared stake credential), or exact match when there is no stake
 * (enterprise / Byron). Use for portfolio grouping and hiding self-buy - never as proof of
 * payment-key control. Mangled addresses (foreign payment + this stake) share the stake.
 */
export function identitySameAccount(
  identity: WalletIdentity,
  target?: string | null,
): boolean {
  const needle = normalizeAddr(target);
  if (!needle) return false;
  if (controlsPayment(identity, needle)) return true;
  if (identity.stakeAddress && sameAddress(needle, identity.stakeAddress))
    return true;
  const targetStake = stakeAddressFrom(needle);
  if (
    targetStake &&
    identity.stakeAddress &&
    sameAddress(targetStake, identity.stakeAddress)
  ) {
    return true;
  }
  return false;
}

export function sameWallet(a?: string | null, b?: string | null): boolean {
  if (!a || !b) return false;
  if (sameAddress(a, b)) return true;
  const sa = stakeAddressFrom(a);
  const sb = stakeAddressFrom(b);
  return Boolean(sa && sb && sameAddress(sa, sb));
}

/** Connected wallet may show owner actions on this public /wallet/[address] page. */
export function ownsWalletPage(
  identity: WalletIdentity,
  pageAddress: string,
): boolean {
  if (controlsPayment(identity, pageAddress)) return true;
  return Boolean(
    identity.stakeAddress && sameAddress(pageAddress, identity.stakeAddress),
  );
}

/**
 * CIP-19 payment credential is a script (Ask, Bid, or third-party venue).
 * Type 1/3/5/7 - not a wallet key. Undecodable test fixtures are not scripts.
 */
export function paymentCredentialIsScript(address?: string | null): boolean {
  const value = normalizeAddr(address);
  if (!value || isStakeHrp(value)) return false;
  const decoded = decodeBech32(value);
  if (!decoded || decoded.bytes.length < 1) return false;
  const type = decoded.bytes[0]! >> 4;
  return type === 1 || type === 3 || type === 5 || type === 7;
}

/** Payment credential (28-byte hex) for a Shelley payment address. */
export function paymentCredentialHex(address?: string | null): string | null {
  const value = normalizeAddr(address);
  if (!value || isStakeHrp(value)) return null;
  const decoded = decodeBech32(value);
  if (!decoded || decoded.bytes.length < 29) return null;
  const type = decoded.bytes[0]! >> 4;
  if (type >= 14) return null;
  return bytesToHex(decoded.bytes.subarray(1, 29));
}

/** Stake credential (28-byte hex) for a base address or a stake address. */
export function stakeCredentialHex(address?: string | null): string | null {
  const stake = stakeAddressFrom(address);
  if (!stake) return null;
  const decoded = decodeBech32(stake);
  if (!decoded || decoded.bytes.length < 29) return null;
  return bytesToHex(decoded.bytes.subarray(1, 29));
}

/** CIP-30 signData takes raw address bytes as hexadecimal. */
export function cardanoBech32ToHex(address: string): string {
  const decoded = decodeBech32(address);
  if (!decoded || !["addr", "addr_test", "stake", "stake_test"].includes(decoded.hrp)) throw new Error("Invalid Cardano bech32 address.");
  const hex = bytesToHex(decoded.bytes);
  if (cardanoHexToBech32(hex) !== address.toLowerCase()) throw new Error("Invalid Cardano address bytes.");
  return hex;
}

function bytesToHex(bytes: Uint8Array): string {
  let out = "";
  for (const value of bytes) out += value.toString(16).padStart(2, "0");
  return out;
}

function addressNetworkNibble(address?: string | null): number | null {
  const value = normalizeAddr(address);
  if (!value) return null;
  const decoded = decodeBech32(value);
  if (!decoded || decoded.bytes.length < 1) return null;
  return decoded.bytes[0]! & 0x0f;
}

function samePaymentKey(a?: string | null, b?: string | null): boolean {
  const left = paymentCredentialHex(a);
  const right = paymentCredentialHex(b);
  if (!left || !right || left !== right) return false;
  const leftNetwork = addressNetworkNibble(a);
  const rightNetwork = addressNetworkNibble(b);
  return leftNetwork != null && leftNetwork === rightNetwork;
}

export function stakeAddressFrom(address?: string | null): string | null {
  const value = normalizeAddr(address);
  if (!value) return null;
  const decoded = decodeBech32(value);
  if (!decoded) return null;
  const { hrp, bytes } = decoded;
  if (bytes.length < 1) return null;
  const header = bytes[0]!;
  const type = header >> 4;
  const network = header & 0x0f;
  if (isStakeHrp(value) && type !== 14) return null;
  if (type >= 14) {
    if (type !== 14) return null;
    return encodeBech32(network === 0 ? "stake_test" : "stake", bytes);
  }
  // Only a key-payment/key-stake base address identifies a wallet. Script
  // payment or stake credentials are not a wallet identity.
  if (type !== 0 || bytes.length < 57) return null;
  const stakeType = 14;
  const stakeBytes = new Uint8Array(29);
  stakeBytes[0] = (stakeType << 4) | network;
  stakeBytes.set(bytes.subarray(29, 57), 1);
  const stakeHrp =
    hrp.includes("test") || network === 0 ? "stake_test" : "stake";
  return encodeBech32(stakeHrp, stakeBytes);
}

/** CIP-30 `getUsedAddresses` hex → bech32. Passes through existing bech32. */
export function cardanoHexToBech32(input?: string | null): string | null {
  const raw = input?.trim();
  if (!raw) return null;
  if (raw.startsWith("addr") || raw.startsWith("stake"))
    return normalizeAddr(raw);
  const hex = raw.toLowerCase().replace(/^0x/, "");
  if (hex.length < 2 || hex.length % 2 !== 0 || /[^0-9a-f]/.test(hex))
    return null;
  const bytes = new Uint8Array(hex.length / 2);
  for (let i = 0; i < bytes.length; i += 1) {
    bytes[i] = Number.parseInt(hex.slice(i * 2, i * 2 + 2), 16);
  }
  const header = bytes[0] ?? 0;
  const type = header >> 4;
  const network = header & 0x0f;
  const test = network === 0;
  if (type === 15) return null;
  if (type === 14) return encodeBech32(test ? "stake_test" : "stake", bytes);
  return encodeBech32(test ? "addr_test" : "addr", bytes);
}

function firstStake(addresses: string[]): string | null {
  for (const item of addresses) {
    const stake = stakeAddressFrom(item);
    if (stake) return stake;
  }
  return null;
}

function normalizeAddr(input?: string | null): string | null {
  const text = input?.trim();
  return text ? text : null;
}

function isStakeHrp(address: string): boolean {
  return address.startsWith("stake1") || address.startsWith("stake_test1");
}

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
  for (const ch of hrp) out.push(ch.charCodeAt(0) >>> 5);
  out.push(0);
  for (const ch of hrp) out.push(ch.charCodeAt(0) & 31);
  return out;
}

function convertBits(
  data: number[],
  from: number,
  to: number,
  pad: boolean,
): number[] | null {
  let acc = 0;
  let bits = 0;
  const maxv = (1 << to) - 1;
  const maxAcc = (1 << (from + to - 1)) - 1;
  const out: number[] = [];
  for (const value of data) {
    if (value < 0 || value >> from) return null;
    acc = ((acc << from) | value) & maxAcc;
    bits += from;
    while (bits >= to) {
      bits -= to;
      out.push((acc >> bits) & maxv);
    }
  }
  if (pad) {
    if (bits > 0) out.push((acc << (to - bits)) & maxv);
  } else if (bits >= from || (acc << (to - bits)) & maxv) {
    return null;
  }
  return out;
}

function decodeBech32(
  address: string,
): { hrp: string; bytes: Uint8Array } | null {
  const lowered = address.toLowerCase();
  if (address !== lowered && address !== address.toUpperCase()) return null;
  const sep = lowered.lastIndexOf("1");
  if (sep < 1 || sep + 7 > lowered.length) return null;
  const hrp = lowered.slice(0, sep);
  const data: number[] = [];
  for (const ch of lowered.slice(sep + 1)) {
    const v = CHARSET_MAP[ch];
    if (v === undefined) return null;
    data.push(v);
  }
  if (polymod([...hrpExpand(hrp), ...data]) !== 1) return null;
  const bytes = convertBits(data.slice(0, -6), 5, 8, false);
  if (!bytes) return null;
  return { hrp, bytes: Uint8Array.from(bytes) };
}

function encodeBech32(hrp: string, bytes: Uint8Array): string | null {
  const data = convertBits([...bytes], 8, 5, true);
  if (!data) return null;
  const values = [...hrpExpand(hrp), ...data];
  const mod = polymod([...values, 0, 0, 0, 0, 0, 0]) ^ 1;
  const checksum: number[] = [];
  for (let i = 0; i < 6; i += 1) checksum.push((mod >>> (5 * (5 - i))) & 31);
  let out = `${hrp}1`;
  for (const d of data) out += CHARSET[d];
  for (const d of checksum) out += CHARSET[d];
  return out;
}

export function stakeAddressForKeyHash(
  keyHashHex: string,
  network: "mainnet" | "testnet" = "mainnet",
): string | null {
  if (!/^[0-9a-f]{56}$/.test(keyHashHex)) return null;
  const bytes = new Uint8Array(29);
  bytes[0] = network === "mainnet" ? 0xe1 : 0xe0;
  for (let i = 0; i < 28; i += 1) {
    bytes[i + 1] = Number.parseInt(keyHashHex.slice(i * 2, i * 2 + 2), 16);
  }
  return encodeBech32(network === "mainnet" ? "stake" : "stake_test", bytes);
}

/** Enterprise form for a known wallet payment key, on the same network. */
export function enterpriseAddressFrom(address: string): string | null {
  const key = paymentCredentialHex(address);
  if (!key || paymentCredentialIsScript(address)) return null;
  const decoded = decodeBech32(address);
  if (!decoded) return null;
  return cardanoHexToBech32((0x60 | (decoded.bytes[0]! & 0x0f)).toString(16) + key);
}

export function paymentKeyHashHex(address: string): string {
  if (paymentCredentialIsScript(address)) throw new Error("Expected a payment-key address");
  const key = paymentCredentialHex(address);
  if (!key) throw new Error("Expected a payment-key address");
  return key;
}
export function stakeKeyHex(address: string): string | null { return stakeCredentialHex(address); }
