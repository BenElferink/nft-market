import {
  DEFAULT_COLLECTION_OWNER,
  DEFAULT_COLLECTION_TWITTER,
  type CollectionRecord,
  type Listing,
  type Sale,
} from "@aggro/types";
import type { Catalog } from "./seed.ts";

function cmsFields(record: CollectionRecord): Pick<
  CollectionRecord,
  "title" | "description" | "logo" | "banner" | "socials" | "ownerAddress" | "royaltyBps"
> {
  return {
    title: record.title,
    description: record.description,
    logo: record.logo,
    banner: record.banner,
    socials: record.socials,
    ownerAddress: record.ownerAddress,
    royaltyBps: record.royaltyBps,
  };
}

function titleFromNames(names: string[], policyId: string): string {
  const stripped = names
    .map((name) => name.replace(/\s*#\d+\s*$/u, "").trim())
    .filter((name) => name.length >= 3 && !/^[0-9a-f]+$/i.test(name));
  const counts = new Map<string, number>();
  for (const name of stripped) counts.set(name, (counts.get(name) ?? 0) + 1);
  const best = [...counts.entries()].sort((left, right) => right[1] - left[1])[0];
  if (best && best[1] >= 1) return best[0];
  return `Policy ${policyId.slice(0, 8)}`;
}

function floorOf(listings: Listing[]): string | undefined {
  let floor: bigint | undefined;
  for (const listing of listings) {
    try {
      const price = BigInt(listing.priceLovelace);
      if (price <= 0n) continue;
      if (floor == null || price < floor) floor = price;
    } catch {
      // skip bad prices
    }
  }
  return floor?.toString();
}

function bestBidOf(catalog: Catalog, policyId: string): string | undefined {
  let best: bigint | undefined;
  for (const offer of catalog.offers) {
    if (offer.policyId !== policyId) continue;
    try {
      const amount = BigInt(offer.amountLovelace);
      if (best == null || amount > best) best = amount;
    } catch {
      // skip
    }
  }
  return best?.toString();
}

/** Build collection rows from live asks + sales. CMS fields on existing rows win. */
export function synthesizeCollections(catalog: Catalog): CollectionRecord[] {
  const existing = new Map(catalog.collections.map((row) => [row.policyId, row]));
  const listingsByPolicy = new Map<string, Listing[]>();
  for (const listing of catalog.listings) {
    const list = listingsByPolicy.get(listing.collectionPolicyId) ?? [];
    list.push(listing);
    listingsByPolicy.set(listing.collectionPolicyId, list);
  }
  const salesByPolicy = new Map<string, Sale[]>();
  for (const sale of catalog.sales ?? []) {
    const list = salesByPolicy.get(sale.collectionPolicyId) ?? [];
    list.push(sale);
    salesByPolicy.set(sale.collectionPolicyId, list);
  }
  const policies = new Set([...listingsByPolicy.keys(), ...salesByPolicy.keys(), ...existing.keys()]);
  const out: CollectionRecord[] = [];
  for (const policyId of policies) {
    const listings = listingsByPolicy.get(policyId) ?? [];
    const sales = salesByPolicy.get(policyId) ?? [];
    const prev = existing.get(policyId);
    const names = [
      ...listings.map((row) => row.name),
      ...sales.map((row) => row.name),
    ];
    const logo =
      prev?.logo ||
      listings.find((row) => row.image)?.image ||
      sales.find((row) => row.image)?.image ||
      `/api/art/${encodeURIComponent(policyId)}?kind=logo`;
    const generated: CollectionRecord = {
      policyId,
      chain: listings[0]?.chain ?? sales[0]?.chain ?? prev?.chain ?? "cardano",
      title: titleFromNames(names, policyId),
      description: "",
      logo,
      banner: prev?.banner || `/api/art/${encodeURIComponent(`${policyId}-banner`)}?kind=banner`,
      socials: prev?.socials ?? { twitter: DEFAULT_COLLECTION_TWITTER },
      ownerAddress: prev?.ownerAddress ?? DEFAULT_COLLECTION_OWNER,
      floorLovelace: floorOf(listings),
      bestBidLovelace: bestBidOf(catalog, policyId),
    };
    if (prev) {
      out.push({
        ...generated,
        ...cmsFields(prev),
        logo: prev.logo || generated.logo,
        banner: prev.banner || generated.banner,
        floorLovelace: generated.floorLovelace ?? prev.floorLovelace,
        bestBidLovelace: generated.bestBidLovelace ?? prev.bestBidLovelace,
      });
    } else {
      out.push(generated);
    }
  }
  return out;
}
