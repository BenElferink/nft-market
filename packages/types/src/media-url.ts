import { LEGACY_IPFS_GATEWAY, parseIpfsReference } from "./ipfs";

/** Stored form of IPFS media: a content reference (CID, optional path and ?filename=), never a gateway URL. */
const IPFS_REF = "ipfs://";

const IPFS_GATEWAY_HOSTS = new Set([
  "ipfs.io",
  "dweb.link",
  "nftstorage.link",
  "cloudflare-ipfs.com",
  "w3s.link",
  "gateway.pinata.cloud",
  new URL(LEGACY_IPFS_GATEWAY).hostname,
]);

/** Flatten CIP-25 chunked strings. */
export function joinMetadataText(value: unknown): string {
  if (typeof value === "string") return value;
  if (typeof value === "number" && Number.isFinite(value)) return String(value);
  if (Array.isArray(value)) return value.map(joinMetadataText).join("");
  return "";
}

function ipfsContentPath(raw: string): string | null {
  const lowered = raw.toLowerCase();
  if (lowered.startsWith("ipfs://ipfs/")) return raw.slice("ipfs://ipfs/".length);
  if (lowered.startsWith("ipfs://")) return raw.slice("ipfs://".length);
  if (lowered.startsWith("ipfs/")) return raw.slice("ipfs/".length);
  if (!/^https?:\/\//i.test(raw)) return null;
  try {
    const url = new URL(raw);
    if (!IPFS_GATEWAY_HOSTS.has(url.hostname.toLowerCase())) return null;
    // The retired host is recognized only to normalize safe stored references
    // to public delivery; malformed references must stay ineligible.
    if (url.hostname === new URL(LEGACY_IPFS_GATEWAY).hostname && !parseIpfsReference(raw)) return null;
    const marker = "/ipfs/";
    const idx = url.pathname.toLowerCase().indexOf(marker);
    if (idx < 0) return null;
    return `${url.pathname.slice(idx + marker.length)}${url.search}`;
  } catch {
    return null;
  }
}

/**
 * Normalizes CIP-25 `image` / `files[].src` the way the indexer stores it: IPFS
 * content (ipfs:// values, bare CIDs and known gateway URLs, including rows
 * stored before content references) becomes an `ipfs://` reference and is never
 * turned into a gateway URL. The result is a content reference, not a
 * browser-fetchable URL: render IPFS only by catalogue unit (`apiMediaUrl` / `apiFileUrl` in the storefront).
 * Arweave maps to its https URL; other http(s), relative and data values pass through.
 */
export function rewriteMediaUrl(src: string): string {
  const raw = joinMetadataText(src).trim();
  if (!raw) return "";
  const content = ipfsContentPath(raw);
  if (content) return `${IPFS_REF}${content.replace(/^\/+/, "")}`;
  // Unsafe retired-gateway references must never fall through to direct delivery.
  try {
    if (new URL(raw).hostname === new URL(LEGACY_IPFS_GATEWAY).hostname) return "";
  } catch { /* Relative paths and non-HTTP metadata retain their handling below. */ }
  const lowered = raw.toLowerCase();
  if (lowered.startsWith("ar://")) return `https://arweave.net/${raw.slice("ar://".length)}`;
  if (/^https?:\/\//i.test(raw) || raw.startsWith("/") || raw.startsWith("data:")) return raw;
  if (/^(Qm[1-9A-HJ-NP-Za-km-z]{44,}|bafy[a-z0-9]{50,}|bafk[a-z0-9]{50,})/i.test(raw)) {
    return `${IPFS_REF}${raw}`;
  }
  return raw;
}

const LEGACY_PINATA_PREFIX = "https://gateway.pinata.cloud/ipfs/";
const HEX = /^[0-9a-fA-F]{2}$/;

/**
 * Canonical ipfs:// form of a stored media string. A row written before content
 * references is the literal legacy prefix plus the raw content, so it converts by a
 * lossless prefix swap (rewriteMediaUrl would re-parse and re-escape the path).
 * Anything else goes through rewriteMediaUrl; a value it rejects is returned unchanged.
 * For display and comparison keys; the NFT-409 backfill swaps the prefix literally.
 */
export function canonicalMediaRef(src: string): string {
  if (src.startsWith(LEGACY_PINATA_PREFIX) && src.length > LEGACY_PINATA_PREFIX.length) return IPFS_REF + src.slice(LEGACY_PINATA_PREFIX.length);
  return rewriteMediaUrl(src) || src;
}

/**
 * Comparison key (the same equality as the Go indexer's MediaKey): for IPFS media
 * the CID, the percent-decoded path (tolerant: an invalid escape keeps its raw
 * text) and the raw query, as hex of the bytes; anything else keeps its value.
 */
export function mediaKey(src: string): string {
  const canonical = canonicalMediaRef(src);
  if (!canonical.startsWith(IPFS_REF)) return `raw:${canonical}`;
  const rest = canonical.slice(IPFS_REF.length);
  const q = rest.indexOf("?");
  const bytes = new TextEncoder().encode(q < 0 ? rest : rest.slice(0, q));
  const out: number[] = [];
  for (let i = 0; i < bytes.length; i++) {
    if (bytes[i] === 0x25 && i + 2 < bytes.length) {
      const pair = String.fromCharCode(bytes[i + 1]!, bytes[i + 2]!);
      if (HEX.test(pair)) { out.push(parseInt(pair, 16)); i += 2; continue; }
    }
    out.push(bytes[i]!);
  }
  const hex = (b: ArrayLike<number>) => Array.from(b, n => n.toString(16).padStart(2, "0")).join("");
  return `ipfs:${hex(out)}${q < 0 ? "" : `?${hex(new TextEncoder().encode(rest.slice(q + 1)))}`}`;
}

/** True when two stored media strings reference the same media, whichever IPFS form (gateway URL or ipfs://) each uses. */
export function sameMediaRef(a: string | undefined, b: string | undefined): boolean {
  if (a === b) return true;
  if (!a || !b) return false;
  return mediaKey(a) === mediaKey(b);
}
