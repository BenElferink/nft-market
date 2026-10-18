import { LEGACY_IPFS_GATEWAY, PUBLIC_IPFS_GATEWAY, parseIpfsReference } from "./ipfs";

const IPFS_GATEWAY = PUBLIC_IPFS_GATEWAY;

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

/** Browser-safe URL for CIP-25 `image` / `files[].src` (ipfs, arweave, http). */
export function rewriteMediaUrl(src: string): string {
  const raw = joinMetadataText(src).trim();
  if (!raw) return "";
  const content = ipfsContentPath(raw);
  if (content) return `${IPFS_GATEWAY}${content.replace(/^\/+/, "")}`;
  // Unsafe retired-gateway references must never fall through to direct delivery.
  try {
    if (new URL(raw).hostname === new URL(LEGACY_IPFS_GATEWAY).hostname) return "";
  } catch { /* Relative paths and non-HTTP metadata retain their handling below. */ }
  const lowered = raw.toLowerCase();
  if (lowered.startsWith("ar://")) return `https://arweave.net/${raw.slice("ar://".length)}`;
  if (/^https?:\/\//i.test(raw) || raw.startsWith("/") || raw.startsWith("data:")) return raw;
  if (/^(Qm[1-9A-HJ-NP-Za-km-z]{44,}|bafy[a-z0-9]{50,}|bafk[a-z0-9]{50,})/i.test(raw)) {
    return `${IPFS_GATEWAY}${raw}`;
  }
  return raw;
}
