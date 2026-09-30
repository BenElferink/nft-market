import { decodeAssetName, joinMetadataText, tokenDecimalsOrDefault } from "@aggro/types";
import { metadataFromOnchain, needsAssetMetadata, type AssetMetadata } from "./metadata.ts";

function asRecord(value: unknown): Record<string, unknown> | null {
  if (!value || typeof value !== "object" || Array.isArray(value)) return null;
  return value as Record<string, unknown>;
}

/** Keep the record that already has media. Fill gaps from the other. */
export function preferMetadata(current: AssetMetadata, incoming: AssetMetadata): AssetMetadata {
  if (!needsAssetMetadata(current)) {
    return {
      ...current,
      decimals: current.decimals ?? incoming.decimals,
    };
  }
  if (!needsAssetMetadata(incoming)) {
    return {
      ...incoming,
      name: current.name || incoming.name,
      description: current.description || incoming.description,
      traits: current.traits?.length ? current.traits : incoming.traits,
      decimals: incoming.decimals ?? current.decimals,
    };
  }
  return {
    name: current.name || incoming.name,
    image: current.image || incoming.image,
    files: current.files?.length ? current.files : incoming.files,
    description: current.description || incoming.description,
    traits: current.traits?.length ? current.traits : incoming.traits,
    decimals: current.decimals ?? incoming.decimals,
  };
}

function assetNameCandidates(assetNameHex: string): string[] {
  const decoded = decodeAssetName(assetNameHex);
  const hashed = decoded.replace(/(\D)(\d+)$/, "$1#$2");
  return [...new Set([decoded, hashed, assetNameHex, assetNameHex.toLowerCase()].filter(Boolean))];
}

function lookupAsset(assets: Record<string, unknown>, names: string[]): unknown {
  for (const name of names) {
    if (name && Object.prototype.hasOwnProperty.call(assets, name)) return assets[name];
  }
  const wanted = new Set(names.filter(Boolean).map((name) => name.toLowerCase()));
  const compact = new Set([...wanted].map((name) => name.replaceAll("#", "")));
  for (const [key, value] of Object.entries(assets)) {
    if (key.toLowerCase() === "version") continue;
    const lowered = key.toLowerCase();
    if (wanted.has(lowered) || compact.has(lowered.replaceAll("#", ""))) return value;
  }
  const only = Object.keys(assets).filter((key) => key.toLowerCase() !== "version");
  if (only.length === 1) return assets[only[0]!];
  return undefined;
}

function normalizeEntry(entry: unknown): unknown {
  const row = asRecord(entry);
  if (!row) return entry;
  const arweave = joinMetadataText(row.ArweaveID ?? row.arweaveId).trim();
  return {
    ...row,
    name: row.name ?? row.Name ?? row.assetName,
    image: row.image ?? row.Image ?? row.src ?? (arweave ? `ar://${arweave}` : undefined),
    description: row.description ?? row.Description ?? row.assetDescription,
  };
}

/** CIP-25 label 721: policy id → asset name → name/image/files. */
export function metadataFrom721(
  root: unknown,
  policyId: string,
  assetNameHex: string,
): AssetMetadata {
  const json = asRecord(root);
  if (!json) return {};
  const from721 = metadataFromLabel(asRecord(json["721"]), policyId, assetNameHex);
  if (!needsAssetMetadata(from721)) return from721;
  return preferMetadata(from721, metadataFromLabel(asRecord(json["0"]), policyId, assetNameHex));
}

function metadataFromLabel(
  label: Record<string, unknown> | null,
  policyId: string,
  assetNameHex: string,
): AssetMetadata {
  if (!label) return {};
  const policy = asRecord(label[policyId] ?? label[policyId.toLowerCase()]);
  const nested = policy
    ? metadataFromOnchain(normalizeEntry(lookupAsset(policy, assetNameCandidates(assetNameHex))))
    : {};
  if (!needsAssetMetadata(nested)) return nested;
  return preferMetadata(nested, metadataFromCnft(label, policyId, assetNameHex));
}

function cnftMediaSrc(entry: Record<string, unknown>): string {
  const direct = joinMetadataText(entry.image ?? entry.src).trim();
  if (direct) return direct;
  const ipfs = joinMetadataText(entry.ipfs).trim().replace(/^\//, "");
  if (/^https?:\/\//i.test(ipfs) || ipfs.startsWith("ipfs://")) return ipfs;
  const url = joinMetadataText(entry.url).trim();
  if (ipfs && url) {
    const base = url.endsWith("/") ? url : `${url}/`;
    return `${base}${ipfs}`;
  }
  return ipfs;
}

/** CNFT format 0.01 keeps one `asset` object beside a `tokens` name map. */
function metadataFromCnft(label: Record<string, unknown>, policyId: string, assetNameHex: string): AssetMetadata {
  const declared = typeof label.policyId === "string" ? label.policyId.toLowerCase() : "";
  if (declared && declared !== policyId.toLowerCase()) return {};
  const asset = asRecord(label.asset);
  if (!asset) return {};
  const tokens = asRecord(label.tokens);
  const tokenName = tokens ? lookupAsset(tokens, assetNameCandidates(assetNameHex)) : undefined;
  if (!declared && !joinMetadataText(tokenName)) return {};
  const gallery = Array.isArray(asset.gallery) ? asset.gallery : [];
  const files = gallery
    .map((item) => {
      const row = asRecord(item);
      if (!row) return joinMetadataText(item);
      return {
        src: cnftMediaSrc(row),
        mediaType: joinMetadataText(row.mimeType ?? row.mediaType) || undefined,
        name: joinMetadataText(row.name) || undefined,
      };
    })
    .filter((item) => (typeof item === "string" ? item : item.src));
  const attributes = asRecord(asset.attributes)
    ?? (Array.isArray(asset.attributes) && asset.attributes.every((item) => asRecord(item)) ? asset.attributes : undefined);
  return metadataFromOnchain({
    name: joinMetadataText(tokenName) || joinMetadataText(asset.assetName) || joinMetadataText(asset.name),
    image: cnftMediaSrc(asset),
    mediaType: joinMetadataText(asset.mimeType ?? asset.mediaType),
    description: asset.longDescription ?? asset.assetDescription ?? asset.description,
    files,
    attributes,
  });
}

function metadataFromCip68(value: unknown): AssetMetadata {
  const record = asRecord(value);
  if (!record) return {};
  const direct = metadataFromOnchain(record);
  if (!needsAssetMetadata(direct)) return direct;
  return metadataFromOnchain(record.metadata);
}

export type KoiosAssetRow = {
  policy_id?: string;
  asset_name?: string;
  minting_tx_metadata?: unknown;
  cip68_metadata?: unknown;
  token_registry_metadata?: { name?: string; decimals?: number; ticker?: string } | null;
};

/** Mint-transaction 721, then CIP-68 datum JSON, from one Koios `asset_info` row. */
export function metadataFromKoiosRow(row: KoiosAssetRow): AssetMetadata {
  const policyId = row.policy_id?.toLowerCase() ?? "";
  const assetName = row.asset_name?.toLowerCase() ?? "";
  const from68 = metadataFromCip68(row.cip68_metadata);
  const from721 = metadataFrom721(row.minting_tx_metadata, policyId, assetName);
  const merged = preferMetadata(from68, from721);
  const registry = row.token_registry_metadata?.name?.trim();
  if (!merged.name && registry) merged.name = registry;
  if (merged.decimals == null && row.token_registry_metadata?.decimals != null) {
    merged.decimals = tokenDecimalsOrDefault(row.token_registry_metadata.decimals);
  }
  return merged;
}
