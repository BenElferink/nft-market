/** Content identity is independent of the HTTP gateway chosen to deliver it. */
export interface IpfsReference { cid: string; path: string }

export const PUBLIC_IPFS_GATEWAY = "https://gateway.pinata.cloud/ipfs/";
/** Recognition only: stored URLs from the retired gateway must normalize safely. */
export const LEGACY_IPFS_GATEWAY = "https://moccasin-impressive-constrictor-229.mypinata.cloud/ipfs/";
/** Public-only delivery; storefront requests still use the public API. */
export const DEFAULT_IPFS_GATEWAYS: readonly string[] = [PUBLIC_IPFS_GATEWAY];
const KNOWN_HOSTS = new Set(["ipfs.io", "dweb.link", "nftstorage.link", "cloudflare-ipfs.com", "w3s.link", new URL(LEGACY_IPFS_GATEWAY).hostname, ...DEFAULT_IPFS_GATEWAYS.map(base => new URL(base).hostname)]);
const BASE58 = "123456789ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz";

function base58Bytes(text: string): number[] | null {
  let value = 0n;
  for (const c of text) {
    const digit = BASE58.indexOf(c);
    if (digit < 0) return null;
    value = value * 58n + BigInt(digit);
  }
  const bytes: number[] = [];
  while (value) { bytes.unshift(Number(value & 255n)); value >>= 8n; }
  for (const c of text) { if (c !== "1") break; bytes.unshift(0); }
  return bytes;
}

function base32Bytes(text: string): number[] | null {
  const alphabet = "abcdefghijklmnopqrstuvwxyz234567";
  let bits = 0, value = 0;
  const out: number[] = [];
  for (const c of text) {
    const digit = alphabet.indexOf(c);
    if (digit < 0) return null;
    value = (value << 5) | digit; bits += 5;
    if (bits >= 8) { bits -= 8; out.push((value >> bits) & 255); value &= (1 << bits) - 1; }
  }
  return value === 0 && bits < 5 ? out : null;
}

/** Validate supported CIDv0 and canonical lowercase base32 CIDv1 multihashes. */
export function isValidIpfsCid(cid: string): boolean {
  if (cid.length > 256) return false;
  if (/^Qm[1-9A-HJ-NP-Za-km-z]{44}$/.test(cid)) {
    const bytes = base58Bytes(cid);
    return bytes?.length === 34 && bytes[0] === 18 && bytes[1] === 32;
  }
  if (!/^b[a-z2-7]+$/.test(cid)) return false;
  const bytes = base32Bytes(cid.slice(1));
  if (!bytes) return false;
  let cursor = 0;
  function varint(): number {
    let value = 0, factor = 1;
    for (let i = 0; i < 8 && cursor < bytes!.length; i++) {
      const byte = bytes![cursor++]; value += (byte & 127) * factor;
      if (!Number.isSafeInteger(value)) return -1;
      if (!(byte & 128)) return i > 0 && byte === 0 ? -1 : value;
      factor *= 128;
    }
    return -1;
  }
  if (varint() !== 1 || varint() <= 0 || varint() <= 0) return false;
  const digestLength = varint();
  return digestLength > 0 && digestLength <= 128 && cursor + digestLength === bytes.length;
}

/** Signed delivery accepts encoded file paths, never traversal or nested separators. */
export function validateIpfsPath(path: string): boolean {
  if (!path) return true;
  if (path.length > 2048 || !path.startsWith("/") || /[^\x21-\x7e]|[?#\\]/.test(path)) return false;
  return path.slice(1).split("/").every(segment => {
    if (!segment) return false;
    let decoded = segment;
    for (let i = 0; i < 5; i++) {
      if (decoded === "." || decoded === ".." || /[\p{Cc}/\\]/u.test(decoded)) return false;
      if (!decoded.includes("%")) return true;
      try {
        const next = decodeURIComponent(decoded);
        if (next === decoded) return true;
        decoded = next;
      } catch { return false; }
    }
    return false;
  });
}

export function validIpfsGateway(base: string): boolean {
  try {
    const url = new URL(base);
    return url.protocol === "https:" && !url.username && !url.password && !url.port &&
      !url.search && !url.hash && url.pathname === "/ipfs/" && url.href === base &&
      !/^(localhost|127\.|0\.|10\.|192\.168\.|169\.254\.|\[)/i.test(url.hostname) &&
      !/^172\.(1[6-9]|2\d|3[01])\./.test(url.hostname);
  } catch { return false; }
}

export function parseIpfsReference(source: string, gateways: readonly string[] = []): IpfsReference | null {
  const raw = source.trim();
  if (!raw || raw.length > 4096 || /[\x00-\x20\x7f\\#]/.test(raw)) return null;
  function filenameOnly(query: string): boolean {
    if (query.includes(";")) return false;
    try { decodeURIComponent(query.replace(/\+/g, " ")); } catch { return false; }
    const params = new URLSearchParams(query);
    return [...params.keys()].length === 1 && params.getAll("filename").length === 1 && Boolean(params.get("filename")) && !/[\p{Cc}]/u.test(params.get("filename") ?? "");
  }
  let content = raw;
  if (/^ipfs:\/\//i.test(raw)) content = raw.replace(/^ipfs:\/\/(ipfs\/)?/i, "");
  else if (/^ipfs\//i.test(raw)) content = raw.slice(5);
  else if (/^https?:\/\//i.test(raw)) {
    // Inspect the original path before URL parsing can collapse dot segments.
    const match = raw.match(/^https?:\/\/([^/?#]+)([^?#]*)(\?[^#]*)?(#.*)?$/i);
    if (!match || match[4]) return null;
    let url: URL;
    try { url = new URL(raw); } catch { return null; }
    if (url.username || url.password || url.port) return null;
    if (url.hostname === new URL(LEGACY_IPFS_GATEWAY).hostname && match[1].toLowerCase() !== url.hostname) return null;
    const hosts = new Set([...KNOWN_HOSTS, ...gateways.filter(validIpfsGateway).map(g => new URL(g).hostname)]);
    const subdomain = url.hostname.match(/^([^.]+)\.ipfs\.(.+)$/);
    if (subdomain && hosts.has(subdomain[2])) content = subdomain[1] + match[2];
    else if (hosts.has(url.hostname) && match[2].startsWith("/ipfs/")) content = match[2].slice(6);
    else return null;
    if (match[3]) {
      if (!filenameOnly(match[3])) return null;
    }
  }
  const query = content.indexOf("?");
  if (query >= 0) {
    if (!filenameOnly(content.slice(query))) return null;
    content = content.slice(0, query);
  }
  const slash = content.indexOf("/");
  const cid = slash < 0 ? content : content.slice(0, slash);
  const path = slash < 0 ? "" : content.slice(slash);
  return isValidIpfsCid(cid) && validateIpfsPath(path) ? { cid, path } : null;
}

export function ipfsGatewayUrl(ref: IpfsReference, gateway = DEFAULT_IPFS_GATEWAYS[0]): string {
  if (!validIpfsGateway(gateway) || !isValidIpfsCid(ref.cid) || !validateIpfsPath(ref.path)) throw new Error("Invalid IPFS delivery reference.");
  return `${gateway}${ref.cid}${ref.path}`;
}
