import type { AssetMedia, AssetTrait } from "@aggro/types";
import { joinMetadataText, rewriteMediaUrl } from "@aggro/types";

export type AssetMetadata = {
  name?: string;
  image?: string;
  files?: AssetMedia[];
  description?: string;
  traits?: AssetTrait[];
  decimals?: number;
};

function asRecord(value: unknown): Record<string, unknown> | null {
  if (!value || typeof value !== "object" || Array.isArray(value)) return null;
  return value as Record<string, unknown>;
}

function imageFrom(meta: Record<string, unknown>): string {
  const image = rewriteMediaUrl(joinMetadataText(meta.image ?? meta.src ?? meta.logo));
  if (image) return image;
  const files = meta.files;
  if (!Array.isArray(files) || !files[0]) return "";
  const first = asRecord(files[0]);
  return rewriteMediaUrl(joinMetadataText(first?.src ?? first?.image ?? files[0]));
}

function filesFrom(meta: Record<string, unknown>, image: string): AssetMedia[] | undefined {
  const files = meta.files;
  const out: AssetMedia[] = [];
  if (image) out.push({ src: image, mime: joinMetadataText(meta.mediaType) || undefined });
  if (Array.isArray(files)) {
    for (const entry of files) {
      const row = asRecord(entry);
      const src = rewriteMediaUrl(joinMetadataText(row?.src ?? row?.image ?? entry));
      if (!src || out.some((file) => file.src === src)) continue;
      out.push({
        src,
        mime: joinMetadataText(row?.mediaType ?? row?.mime) || undefined,
        name: joinMetadataText(row?.name) || undefined,
      });
    }
  }
  return out.length ? out : undefined;
}

function traitsFrom(meta: Record<string, unknown>): AssetTrait[] | undefined {
  const traits: AssetTrait[] = [];
  const attributes = meta.attributes ?? meta.traits;
  if (Array.isArray(attributes)) {
    for (const entry of attributes) {
      const row = asRecord(entry);
      const trait = joinMetadataText(row?.trait_type ?? row?.trait ?? row?.key);
      const value = joinMetadataText(row?.value);
      if (trait && value) traits.push({ trait, value });
    }
  } else {
    const record = asRecord(attributes);
    if (record) {
      for (const [trait, raw] of Object.entries(record)) {
        const value = joinMetadataText(raw);
        if (trait && value) traits.push({ trait, value });
      }
    }
  }
  return traits.length ? traits : undefined;
}

function decimalsFrom(value: unknown): number | undefined {
  if (typeof value === "number" && Number.isInteger(value) && value >= 0) return value;
  if (typeof value === "string" && /^\d+$/.test(value.trim())) {
    const n = Number(value);
    if (Number.isInteger(n) && n >= 0) return n;
  }
  return undefined;
}

export function metadataFromOnchain(onchain: unknown): AssetMetadata {
  const meta = asRecord(onchain);
  if (!meta) return {};
  const image = imageFrom(meta);
  return {
    name: joinMetadataText(meta.name) || undefined,
    image: image || undefined,
    files: filesFrom(meta, image),
    description: joinMetadataText(meta.description) || undefined,
    traits: traitsFrom(meta),
    decimals: decimalsFrom(meta.decimals),
  };
}

export type BlockfrostAsset = {
  onchain_metadata?: unknown;
  metadata?: { name?: string } | null;
};

export function metadataFromAsset(asset: BlockfrostAsset): AssetMetadata {
  const onchain = metadataFromOnchain(asset.onchain_metadata);
  const registryName = asset.metadata?.name?.trim();
  if (!onchain.name && registryName) onchain.name = registryName;
  return onchain;
}

export function needsAssetMetadata(listing: {
  image?: string;
  files?: AssetMedia[];
}): boolean {
  return !listing.image && !(listing.files && listing.files.length > 0);
}
