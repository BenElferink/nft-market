const IPFS_GATEWAY = "https://ipfs.io/ipfs/";

/** Flatten CIP-25 chunked strings. */
export function joinMetadataText(value: unknown): string {
  if (typeof value === "string") return value;
  if (typeof value === "number" && Number.isFinite(value)) return String(value);
  if (Array.isArray(value)) return value.map(joinMetadataText).join("");
  return "";
}

/** Browser-safe URL for CIP-25 `image` / `files[].src` (ipfs, arweave, http). */
export function rewriteMediaUrl(src: string): string {
  const raw = joinMetadataText(src).trim();
  if (!raw) return "";
  const lowered = raw.toLowerCase();
  if (lowered.startsWith("ipfs://ipfs/")) return `${IPFS_GATEWAY}${raw.slice("ipfs://ipfs/".length)}`;
  if (lowered.startsWith("ipfs://")) return `${IPFS_GATEWAY}${raw.slice("ipfs://".length)}`;
  if (lowered.startsWith("ipfs/")) return `${IPFS_GATEWAY}${raw.slice("ipfs/".length)}`;
  if (lowered.startsWith("ar://")) return `https://arweave.net/${raw.slice("ar://".length)}`;
  if (/^https?:\/\//i.test(raw) || raw.startsWith("/") || raw.startsWith("data:")) return raw;
  if (/^(Qm[1-9A-HJ-NP-Za-km-z]{44,}|bafy[a-z0-9]{50,}|bafk[a-z0-9]{50,})/i.test(raw)) {
    return `${IPFS_GATEWAY}${raw}`;
  }
  return raw;
}
