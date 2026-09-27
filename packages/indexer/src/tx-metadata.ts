import { decodeAssetName } from "@aggro/types";
import { metadataFromOnchain, needsAssetMetadata, type AssetMetadata } from "./metadata.ts";

function asRecord(value: unknown): Record<string, unknown> | null {
  if (!value || typeof value !== "object" || Array.isArray(value)) return null;
  return value as Record<string, unknown>;
}

/** Keep the record that already has media. Fill gaps from the other. */
export function preferMetadata(current: AssetMetadata, incoming: AssetMetadata): AssetMetadata {
  if (!needsAssetMetadata(current)) return current;
  if (!needsAssetMetadata(incoming)) {
    return {
      ...incoming,
      name: current.name || incoming.name,
      description: current.description || incoming.description,
      traits: current.traits?.length ? current.traits : incoming.traits,
    };
  }
  return {
    name: current.name || incoming.name,
    image: current.image || incoming.image,
    files: current.files?.length ? current.files : incoming.files,
    description: current.description || incoming.description,
    traits: current.traits?.length ? current.traits : incoming.traits,
  };
}

function lookupAsset(assets: Record<string, unknown>, names: string[]): unknown {
  for (const name of names) {
    if (name && Object.prototype.hasOwnProperty.call(assets, name)) return assets[name];
  }
  const wanted = new Set(names.filter(Boolean).map((name) => name.toLowerCase()));
  if (!wanted.size) return undefined;
  for (const [key, value] of Object.entries(assets)) {
    if (key.toLowerCase() === "version") continue;
    if (wanted.has(key.toLowerCase())) return value;
  }
  return undefined;
}

/** CIP-25 label 721: policy id → asset name → name/image/files. */
export function metadataFrom721(
  root: unknown,
  policyId: string,
  assetNameHex: string,
): AssetMetadata {
  const json = asRecord(root);
  const label = asRecord(json?.["721"]);
  if (!label) return {};
  const policy = asRecord(label[policyId] ?? label[policyId.toLowerCase()]);
  if (!policy) return {};
  const decoded = decodeAssetName(assetNameHex);
  const entry = lookupAsset(policy, [decoded, assetNameHex, assetNameHex.toLowerCase()]);
  return metadataFromOnchain(entry);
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
  token_registry_metadata?: { name?: string } | null;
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
  return merged;
}
