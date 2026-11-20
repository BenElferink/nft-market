// nftcdn.io helpers: CIP-14 fingerprints, HMAC-signed URLs, CIP-68 mapping.
// Signed URLs and keys must never be logged or persisted by callers.
import { createHmac } from 'node:crypto';
import { blake2b } from '@noble/hashes/blake2.js';

const CHARSET = 'qpzry9x8gf2tvdw0s3jn54khce6mua7l';

function polymod(values) {
  const gen = [0x3b6a57b2, 0x26508e6d, 0x1ea119fa, 0x3d4233dd, 0x2a1462b3];
  let chk = 1;
  for (const v of values) {
    const top = chk >>> 25;
    chk = ((chk & 0x1ffffff) << 5) ^ v;
    for (let i = 0; i < 5; i++) if ((top >>> i) & 1) chk ^= gen[i];
  }
  return chk >>> 0;
}

function hrpExpand(hrp) {
  const out = [];
  for (const c of hrp) out.push(c.charCodeAt(0) >> 5);
  out.push(0);
  for (const c of hrp) out.push(c.charCodeAt(0) & 31);
  return out;
}

function convertBits(bytes, from, to) {
  let acc = 0, bits = 0;
  const out = [];
  const max = (1 << to) - 1;
  for (const b of bytes) {
    acc = (acc << from) | b;
    bits += from;
    while (bits >= to) {
      bits -= to;
      out.push((acc >> bits) & max);
    }
  }
  if (bits > 0) out.push((acc << (to - bits)) & max);
  return out;
}

/** BIP-173 bech32 encode of raw bytes. */
export function bech32Encode(hrp, bytes) {
  const data = convertBits(bytes, 8, 5);
  const mod = polymod([...hrpExpand(hrp), ...data, 0, 0, 0, 0, 0, 0]) ^ 1;
  const checksum = [];
  for (let i = 0; i < 6; i++) checksum.push((mod >>> (5 * (5 - i))) & 31);
  return `${hrp}1${[...data, ...checksum].map((d) => CHARSET[d]).join('')}`;
}

function hexBytes(hex, label) {
  if (typeof hex !== 'string' || hex.length % 2 !== 0 || /[^0-9a-fA-F]/.test(hex)) {
    throw new TypeError(`${label} must be an even-length hex string`);
  }
  return Uint8Array.from(Buffer.from(hex, 'hex'));
}

/** CIP-14 asset fingerprint from hex policy id and hex asset name. */
export function cip14Fingerprint(policyIdHex, assetNameHex = '') {
  const policy = hexBytes(policyIdHex, 'policyIdHex');
  const name = hexBytes(assetNameHex, 'assetNameHex');
  const joined = new Uint8Array(policy.length + name.length);
  joined.set(policy, 0);
  joined.set(name, policy.length);
  return bech32Encode('asset', blake2b(joined, { dkLen: 20 }));
}

function buildUrl(subdomain, token, path, params) {
  return `https://${token}.${subdomain}.nftcdn.io${path}?${new URLSearchParams(params).toString()}`;
}

/** Port of the official nftcdn_hmac.js signer. Does not mutate `params`. */
export function nftcdnUrl(subdomain, keyBytes, fingerprint, path, params = {}) {
  const p = { ...params, tk: '' };
  const unsigned = buildUrl(subdomain, fingerprint, path, p);
  p.tk = createHmac('sha256', keyBytes).update(unsigned).digest('base64url');
  return buildUrl(subdomain, fingerprint, path, p);
}

const USER_PREFIX = '000de140';
const REF_PREFIX = '000643b0';

/** Maps a CIP-68 (222) user-token unit to its (100) reference-token unit, else null. */
export function cip68ReferenceUnit(unit) {
  if (typeof unit !== 'string' || !/^[0-9a-fA-F]+$/.test(unit) || unit.length < 56 + 8) return null;
  const lower = unit.toLowerCase();
  if (lower.slice(56, 64) !== USER_PREFIX) return null;
  return lower.slice(0, 56) + REF_PREFIX + lower.slice(64);
}

const CID_RE = /^(Qm[1-9A-HJ-NP-Za-km-z]{44}|b[a-z2-7]{20,})$/;
export const validCid = (cid) => typeof cid === 'string' && CID_RE.test(cid);

/** Path is '' or '/seg/seg'. Rejects dot segments, encoded dots and encoded or raw separators. */
export function validIpfsPath(path) {
  if (path === '' || path === undefined || path === null) return true;
  if (typeof path !== 'string' || !path.startsWith('/') || path.length > 2200) return false;
  if (/[\\?#\s]|%2f|%5c|%00/i.test(path)) return false;
  return path.slice(1).split('/').every((seg) => seg !== '' && !/^(\.|%2e){1,2}$/i.test(seg));
}

export const validFingerprint = (fp) => typeof fp === 'string' && /^asset1[023456789acdefghjklmnpqrstuvwxyz]{38}$/.test(fp);
