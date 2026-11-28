import type { AssetTrait } from "@aggro/types";
import { apiIpfsUrl } from "@/lib/api-media";

/** Values that carry no information for a collector. */
const EMPTY_VALUES = new Set(["", "none", "null", "undefined"]);

export function isEmptyTraitValue(value: string | null | undefined): boolean {
  return EMPTY_VALUES.has((value ?? "").trim().toLowerCase());
}

/**
 * Indexed metadata arrives flattened as a path ("traits[0].alien", "links[0].discord").
 * Collectors need the leaf name, not the path: drop array indexes and parent segments,
 * split snake/kebab/camel case and title-case the words.
 */
export function traitLabel(key: string): string {
  const raw = key.trim();
  const segments = raw.split(".").map((segment) => segment.replace(/\[\d*\]/g, "").trim()).filter(Boolean);
  const leaf = segments.at(-1);
  if (!leaf) return raw;
  const shout = leaf === leaf.toUpperCase();
  const words = leaf
    .replace(/([a-z0-9])([A-Z])/g, "$1 $2")
    .split(/[\s_-]+/)
    .filter(Boolean)
    .map((word) => (shout ? word.toLowerCase() : word))
    .map((word) => word.charAt(0).toUpperCase() + word.slice(1));
  return words.join(" ") || raw;
}

export type TraitRow = { key: string; label: string; value: string; display?: string };

/** Only web and IPFS values become links; every other scheme stays plain text. */
export function metadataHref(value: string): string | undefined {
  if (/\s/.test(value)) return undefined;
  const ipfs = /^ipfs:\/\/(?:ipfs\/)?([A-Za-z0-9][^?#]*)/i.exec(value);
  if (ipfs) return apiIpfsUrl(ipfs[1]!);
  return /^https?:\/\/[^/]/i.test(value) ? value : undefined;
}

/** Display rows: path prefixes stripped, empty values dropped, repeats collapsed. */
export function traitRows(traits: readonly AssetTrait[] | undefined): TraitRow[] {
  const seen = new Set<string>();
  const rows: TraitRow[] = [];
  for (const trait of traits ?? []) {
    if (isEmptyTraitValue(trait.value)) continue;
    const label = traitLabel(trait.trait);
    const value = trait.value.trim();
    const id = JSON.stringify([label, value]);
    if (seen.has(id)) continue;
    seen.add(id);
    rows.push({ key: trait.trait.trim(), label, value });
  }
  return rows;
}
