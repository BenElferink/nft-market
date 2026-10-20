import { VENUE_FILTER_ORDER, type Venue } from "@aggro/types";
import type { AssetSort, SortDir } from "./catalog-sort";

export type CollectionFilters = {
  query: string;
  sort: AssetSort;
  dir: SortDir;
  venue?: Venue;
  traits: Record<string, string>;
};

export type CollectionDiscovery = {
  filters: CollectionFilters;
  onChange: (filters: CollectionFilters) => void;
};

export function defaultCollectionFilters(): CollectionFilters {
  return { query: "", sort: "price", dir: "asc", traits: {} };
}

// Match the public browse API's bounds, including its UTF-8 byte limits.
const bytes = (value: string) => new TextEncoder().encode(value).length;
const validTraitText = (value: unknown): value is string =>
  typeof value === "string" && value.length > 0 && !value.includes("\0") && bytes(value) <= 512;

/** Reject an unrepresentable new selection without discarding existing filters. */
export function collectionTraitsError(traits: Record<string, string>): string | undefined {
  const entries = Object.entries(traits);
  if (entries.length > 20) return "Choose at most 20 attributes. Remove one before adding another.";
  if (entries.some(([trait, value]) => !validTraitText(trait) || !validTraitText(value))) {
    return "This attribute is too long to filter. Your current filters have been kept.";
  }
  const raw = JSON.stringify(entries.map(([trait, value]) => ({ trait, value })));
  // Leave room for the path and other filters in a reasonably sized shareable URL.
  if (bytes(raw) > 16000 || encodeURIComponent(raw).length > 6000) {
    return "These attributes are too long to save in the address. Remove an attribute first.";
  }
}

/** URL data is untrusted. Never restore prices, pagination or wallet state. */
export function parseCollectionFilters(params: Pick<URLSearchParams, "get">): CollectionFilters {
  const filters = defaultCollectionFilters();
  const query = params.get("q") ?? "";
  if (query.length <= 200 && !query.includes("\0")) filters.query = query;
  if (params.get("sort") === "name") filters.sort = "name";
  if (params.get("dir") === "desc") filters.dir = "desc";
  const venue = params.get("venue");
  filters.venue = VENUE_FILTER_ORDER.find((item) => item === venue || (item === "jpg-v3" && venue === "jpg-v2"));
  const raw = params.get("traits");
  if (!raw || raw.length > 16000 || bytes(raw) > 16000) return filters;
  try {
    const rows: unknown = JSON.parse(raw);
    if (!Array.isArray(rows) || rows.length > 20) return filters;
    const entries: [string, string][] = [];
    for (const row of rows) {
      if (!row || typeof row !== "object" || Array.isArray(row) || Object.keys(row).length !== 2 ||
        !("trait" in row) || !("value" in row) || !validTraitText(row.trait) || !validTraitText(row.value)) return filters;
      // Conflicting duplicate keys cannot be represented by the single-choice UI.
      if (entries.some(([key]) => key === row.trait)) return filters;
      entries.push([row.trait, row.value]);
    }
    // __proto__, constructor and toString are ordinary metadata labels.
    filters.traits = Object.fromEntries(entries);
  } catch { /* Malformed saved filters use the default empty selection. */ }
  return filters;
}

/** Replace only discovery parameters; retain unrelated query values and hashes. */
export function collectionFiltersURL(current: URL, filters: CollectionFilters): string {
  const url = new URL(current);
  for (const key of ["q", "sort", "dir", "venue", "traits"]) url.searchParams.delete(key);
  if (filters.query) url.searchParams.set("q", filters.query);
  if (filters.sort !== "price") url.searchParams.set("sort", filters.sort);
  if (filters.dir !== "asc") url.searchParams.set("dir", filters.dir);
  if (filters.venue) url.searchParams.set("venue", filters.venue);
  const traits = Object.entries(filters.traits).map(([trait, value]) => ({ trait, value }));
  if (traits.length) url.searchParams.set("traits", JSON.stringify(traits));
  return `${url.pathname}${url.search}${url.hash}`;
}
