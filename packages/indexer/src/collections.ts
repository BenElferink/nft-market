import {
  DEFAULT_COLLECTION_OWNER,
  DEFAULT_COLLECTION_TWITTER,
  ownerCollectionMedia,
  resolveChain,
  type CollectionRecord,
  type Listing,
  type Sale,
} from "@aggro/types";
import type { Catalog } from "./seed.ts";

export function cmsFields(record: CollectionRecord): Pick<
  CollectionRecord,
  "title" | "description" | "logo" | "banner" | "socials" | "ownerAddress" | "royaltyBps"
> {
  return {
    title: record.title,
    description: record.description,
    logo: ownerCollectionMedia(record.logo),
    banner: ownerCollectionMedia(record.banner),
    socials: record.socials,
    ownerAddress: record.ownerAddress,
    royaltyBps: record.royaltyBps,
  };
}

/** Owner CMS write: keep indexer floor/volume/counts from the live collection doc. */
export function mergeCollectionCms(
  existing: CollectionRecord | undefined,
  cms: CollectionRecord,
): CollectionRecord {
  const base = existing ?? cms;
  return {
    ...base,
    ...cmsFields(cms),
    chain: cms.chain ?? existing?.chain ?? "cardano",
    policyId: cms.policyId,
    floorLovelace: existing?.floorLovelace ?? cms.floorLovelace,
    bestBidLovelace: existing?.bestBidLovelace ?? cms.bestBidLovelace,
    assetCount: existing?.assetCount ?? cms.assetCount,
    onChainAssetCount: existing?.onChainAssetCount ?? cms.onChainAssetCount,
    metadataStandard: existing?.metadataStandard ?? cms.metadataStandard,
    firstMintAt: existing?.firstMintAt ?? cms.firstMintAt,
    lastMintAt: existing?.lastMintAt ?? cms.lastMintAt,
    policyLocked: existing?.policyLocked ?? cms.policyLocked,
    assetsComplete: existing?.assetsComplete ?? cms.assetsComplete,
    catalogEtag: existing?.catalogEtag ?? cms.catalogEtag,
    catalogCursorSlot: existing?.catalogCursorSlot ?? cms.catalogCursorSlot,
    volumeLovelace: existing?.volumeLovelace ?? cms.volumeLovelace,
  };
}

export function collectionStub(policyId: string, listing?: Listing, sale?: Sale): CollectionRecord {
  const names = [listing?.name, sale?.name].filter((name): name is string => Boolean(name));
  return {
    policyId,
    chain: listing?.chain ?? sale?.chain ?? "cardano",
    title: titleFromNames(names, policyId),
    description: "",
    logo: "",
    banner: "",
    socials: { twitter: DEFAULT_COLLECTION_TWITTER },
    ownerAddress: DEFAULT_COLLECTION_OWNER,
    floorLovelace: listing ? floorOf([listing]) : undefined,
  };
}

export type CollectionDerived = Pick<
  CollectionRecord,
  | "floorLovelace"
  | "bestBidLovelace"
  | "volumeLovelace"
  | "assetCount"
  | "onChainAssetCount"
  | "metadataStandard"
  | "firstMintAt"
  | "lastMintAt"
  | "policyLocked"
  | "assetsComplete"
  | "catalogEtag"
  | "catalogCursorSlot"
>;

export function mergeCollectionDerived(
  existing: CollectionRecord,
  derived: Partial<CollectionDerived>,
): CollectionRecord {
  return {
    ...existing,
    floorLovelace: "floorLovelace" in derived ? derived.floorLovelace || undefined : existing.floorLovelace,
    bestBidLovelace: "bestBidLovelace" in derived ? derived.bestBidLovelace || undefined : existing.bestBidLovelace,
    volumeLovelace: derived.volumeLovelace ?? existing.volumeLovelace,
    assetCount: derived.assetCount ?? existing.assetCount,
    onChainAssetCount: derived.onChainAssetCount ?? existing.onChainAssetCount,
    metadataStandard: derived.metadataStandard ?? existing.metadataStandard,
    firstMintAt: derived.firstMintAt ?? existing.firstMintAt,
    lastMintAt: derived.lastMintAt ?? existing.lastMintAt,
    policyLocked: derived.policyLocked ?? existing.policyLocked,
    assetsComplete: derived.assetsComplete ?? existing.assetsComplete,
    catalogEtag: derived.catalogEtag ?? existing.catalogEtag,
    catalogCursorSlot:
      "catalogCursorSlot" in derived ? derived.catalogCursorSlot : existing.catalogCursorSlot,
    logo: ownerCollectionMedia(existing.logo),
    banner: ownerCollectionMedia(existing.banner),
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
  const existing = new Map(
    catalog.collections.map((row) => [`${resolveChain(row.chain)}:${row.policyId}`, row]),
  );
  const listingsByPolicy = new Map<string, Listing[]>();
  for (const listing of catalog.listings) {
    const key = `${resolveChain(listing.chain)}:${listing.collectionPolicyId}`;
    const list = listingsByPolicy.get(key) ?? [];
    list.push(listing);
    listingsByPolicy.set(key, list);
  }
  const salesByPolicy = new Map<string, Sale[]>();
  for (const sale of catalog.sales ?? []) {
    const key = `${resolveChain(sale.chain)}:${sale.collectionPolicyId}`;
    const list = salesByPolicy.get(key) ?? [];
    list.push(sale);
    salesByPolicy.set(key, list);
  }
  const policies = new Set([...listingsByPolicy.keys(), ...salesByPolicy.keys(), ...existing.keys()]);
  const out: CollectionRecord[] = [];
  for (const key of policies) {
    const listings = listingsByPolicy.get(key) ?? [];
    const sales = salesByPolicy.get(key) ?? [];
    const prev = existing.get(key);
    const policyId = listings[0]?.collectionPolicyId ?? sales[0]?.collectionPolicyId ?? prev?.policyId ?? key;
    const names = [
      ...listings.map((row) => row.name),
      ...sales.map((row) => row.name),
    ];
    const generated: CollectionRecord = {
      policyId,
      chain: listings[0]?.chain ?? sales[0]?.chain ?? prev?.chain ?? "cardano",
      title: titleFromNames(names, policyId),
      description: "",
      logo: "",
      banner: "",
      socials: prev?.socials ?? { twitter: DEFAULT_COLLECTION_TWITTER },
      ownerAddress: prev?.ownerAddress ?? DEFAULT_COLLECTION_OWNER,
      floorLovelace: floorOf(listings),
      bestBidLovelace: bestBidOf(catalog, policyId),
    };
    if (prev) {
      out.push({
        ...generated,
        ...cmsFields(prev),
        floorLovelace: generated.floorLovelace ?? prev.floorLovelace,
        bestBidLovelace: generated.bestBidLovelace ?? prev.bestBidLovelace,
      });
    } else {
      out.push(generated);
    }
  }
  return out;
}
