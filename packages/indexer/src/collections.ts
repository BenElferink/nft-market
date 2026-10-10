import {
  cip67Label,
  SERVICE_ADDRESS,
  SERVICE_STAKE_KEY,
  DEFAULT_COLLECTION_TWITTER,
  collectionMediaLocked,
  defaultCollectionTitle,
  latestMintImageFromAssets,
  resolveChain,
  storedCollectionMedia,
  type CollectionRecord,
  listingHasAsk,
  type Listing,
  type MintImageSource,
  type Sale,
} from "@aggro/types";
import type { Catalog } from "./seed.ts";
import { sellerStakeOf } from "./stake.ts";

export function cmsFields(record: CollectionRecord): Pick<
  CollectionRecord,
  "title" | "description" | "logo" | "banner" | "socials" | "ownerStakeKey" | "ownerAddress" | "royaltyBps"
> {
  return {
    title: record.title,
    description: record.description,
    logo: storedCollectionMedia(record.logo),
    banner: storedCollectionMedia(record.banner),
    socials: record.socials,
    ownerStakeKey: record.ownerStakeKey ?? sellerStakeOf(record.ownerAddress) ?? SERVICE_STAKE_KEY,
    ownerAddress: record.ownerAddress,
    royaltyBps: record.royaltyBps,
  };
}

/** Owner CMS write: keep indexer floor, volume, and counts from the live collection row. */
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
    titleOwnerSet: cms.titleOwnerSet || existing?.titleOwnerSet || undefined,
    mediaOwnerSet: cms.mediaOwnerSet || existing?.mediaOwnerSet || undefined,
    logo: storedCollectionMedia(cms.logo) || storedCollectionMedia(existing?.logo),
    banner: storedCollectionMedia(cms.banner) || storedCollectionMedia(existing?.banner),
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
    ownerAddress: SERVICE_ADDRESS,
    ownerStakeKey: SERVICE_STAKE_KEY,
    floorLovelace: listing ? floorOf([listing]) : undefined,
  };
}

export type CollectionDerived = Pick<
  CollectionRecord,
  | "floorLovelace"
  | "bestBidLovelace"
  | "volumeLovelace"
  | "assetCount"
  | "nftCount"
  | "onChainAssetCount"
  | "metadataStandard"
  | "firstMintAt"
  | "lastMintAt"
  | "policyLocked"
  | "assetsComplete"
  | "catalogEtag"
  | "catalogCursorSlot"
  | "lastSyncedAt"
  | "syncStatus"
  | "catalogRetryableErrors"
>;

export function mergeCollectionDerived(
  existing: CollectionRecord,
  derived: Partial<CollectionDerived> & { logo?: string; banner?: string },
): CollectionRecord {
  const locked = collectionMediaLocked(existing);
  const logo = locked
    ? storedCollectionMedia(existing.logo)
    : "logo" in derived
      ? storedCollectionMedia(derived.logo)
      : storedCollectionMedia(existing.logo);
  const banner = locked
    ? storedCollectionMedia(existing.banner)
    : "banner" in derived
      ? storedCollectionMedia(derived.banner)
      : storedCollectionMedia(existing.banner);
  return {
    ...existing,
    floorLovelace: "floorLovelace" in derived ? derived.floorLovelace || undefined : existing.floorLovelace,
    bestBidLovelace: "bestBidLovelace" in derived ? derived.bestBidLovelace || undefined : existing.bestBidLovelace,
    volumeLovelace: derived.volumeLovelace ?? existing.volumeLovelace,
    assetCount: derived.assetCount ?? existing.assetCount,
    nftCount: derived.nftCount ?? existing.nftCount,
    onChainAssetCount: derived.onChainAssetCount ?? existing.onChainAssetCount,
    metadataStandard: derived.metadataStandard ?? existing.metadataStandard,
    firstMintAt: derived.firstMintAt ?? existing.firstMintAt,
    lastMintAt: derived.lastMintAt ?? existing.lastMintAt,
    policyLocked: derived.policyLocked ?? existing.policyLocked,
    assetsComplete: derived.assetsComplete ?? existing.assetsComplete,
    catalogEtag: derived.catalogEtag ?? existing.catalogEtag,
    catalogCursorSlot: forwardCatalogCursor(existing.catalogCursorSlot, derived),
    lastSyncedAt: derived.lastSyncedAt ?? existing.lastSyncedAt,
    syncStatus: "syncStatus" in derived ? derived.syncStatus : existing.syncStatus,
    catalogRetryableErrors:
      "catalogRetryableErrors" in derived
        ? derived.catalogRetryableErrors
        : existing.catalogRetryableErrors,
    logo,
    banner,
    mediaOwnerSet: locked || undefined,
  };
}

/**
 * Catalog windows can finish out of order. A later write of an older window
 * start must not rewind the slot. Equal or higher still applies. Manual resync
 * resets the slot with a direct write, not through this merge.
 */
function forwardCatalogCursor(
  stored: number | undefined,
  derived: Partial<Pick<CollectionDerived, "catalogCursorSlot">>,
): number | undefined {
  if (!("catalogCursorSlot" in derived)) return stored;
  const next = derived.catalogCursorSlot;
  if (next == null || !Number.isFinite(next)) return stored;
  if (stored == null || !Number.isFinite(stored)) return next;
  return next < stored ? stored : next;
}

/**
 * Last-mint image for both logo and banner. Skipped once the owner has
 * changed either file, and never writes the purple stock placeholder.
 * Returns undefined when there is nothing new to store.
 */
export function derivedCollectionMedia(
  existing: Pick<CollectionRecord, "logo" | "banner" | "mediaOwnerSet">,
  rows: MintImageSource[],
): { logo: string; banner: string } | undefined {
  if (collectionMediaLocked(existing)) return undefined;
  const image = storedCollectionMedia(latestMintImageFromAssets(rows));
  if (!image) return undefined;
  if (storedCollectionMedia(existing.logo) === image && storedCollectionMedia(existing.banner) === image) {
    return undefined;
  }
  return { logo: image, banner: image };
}

/**
 * Drop the per-asset suffix so every token in a collection can share one title.
 * `#12` and `Name #004 NFT` lose the edition. Zero-padded indexes (`001`, `001.0850`,
 * `BabyAlien08122`), print fractions (`6/10`), and land coordinates (`PAVIA -218 -178`,
 * `PAVIA 6 17`) come off too. A plain trailing number such as `1949` or `Page 1` stays,
 * because those are part of the shared name once the `#` edition is gone.
 */
export function assetNameStem(name: string): string {
  const hadEdition = /#\s*\d/u.test(name);
  let stem = name.trim().replace(/\s+/gu, " ");
  for (let pass = 0; pass < 8 && stem; pass += 1) {
    const next = peelAssetSuffix(stem, hadEdition);
    if (next === stem) break;
    stem = next;
  }
  return stem;
}

function peelAssetSuffix(stem: string, hadEdition: boolean): string {
  const rules: RegExp[] = [
    /\s*#\s*\d+\s*\/\s*\d+\b/u,
    /\s*\[\s*#\s*\d+\s*\]/u,
    /\s*\[\s*\]\s*$/u,
    /\s*#\s*\d+\b/u,
    /\s+\d+\s*\/\s*\d+\s*$/u,
    /\s+[+-]?\d+\s*[, ]\s*[+-]?\d+\s*$/u,
    /\s+\d+\.\d+\s*$/u,
    /\s+0\d+\s*$/u,
    /(?<=\p{L})0\d+\s*$/u,
    /[_-]0\d+\s*$/u,
    /_\d+\s*$/u,
    /\s+variant\s*\d+\s*$/iu,
  ];
  if (hadEdition) rules.push(/\s+c?nft\s*$/iu);
  for (const rule of rules) {
    if (!rule.test(stem)) continue;
    const stripped = stem.replace(rule, "").trim();
    if (stripped) return stripped;
  }
  return stem;
}

/**
 * Collection title from asset names. Blank names are ignored, and every remaining
 * name must share one stem. A missing name does not block the title. Any stem that
 * differs falls back to `Policy` + 8 hex chars.
 */
export function collectionTitleFromAssetNames(names: string[], policyId: string): string {
  const fallback = defaultCollectionTitle(policyId);
  const stems = names.map((name) => assetNameStem(name)).filter((stem) => stem.length > 0);
  const first = stems[0] ?? "";
  if (!first || stems.some((stem) => stem !== first)) return fallback;
  return first;
}

/** Names used for the shared title. CIP-68 reference tokens are not their own NFTs. */
export function namesForCollectionTitle(rows: Array<{ assetName?: string; name?: string }>): string[] {
  return rows
    .filter((row) => cip67Label(row.assetName ?? "") !== 100)
    .map((row) => row.name?.trim() ?? "");
}

export function derivedCollectionTitle(
  existing: Pick<CollectionRecord, "policyId" | "titleOwnerSet">,
  names: string[],
): string | undefined {
  if (existing.titleOwnerSet) return undefined;
  return collectionTitleFromAssetNames(names, existing.policyId);
}

function titleFromNames(names: string[], policyId: string): string {
  return collectionTitleFromAssetNames(names, policyId);
}

function floorOf(listings: Listing[]): string | undefined {
  let floor: bigint | undefined;
  for (const listing of listings) {
    if (!listingHasAsk(listing)) continue;
    try {
      const price = BigInt(listing.priceLovelace);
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
      ownerAddress: prev?.ownerAddress ?? SERVICE_ADDRESS,
      ownerStakeKey: prev?.ownerStakeKey ?? SERVICE_STAKE_KEY,
      floorLovelace: floorOf(listings),
      bestBidLovelace: bestBidOf(catalog, policyId),
    };
    if (prev) {
      out.push({
        ...generated,
        ...cmsFields(prev),
        floorLovelace: generated.floorLovelace,
        bestBidLovelace: generated.bestBidLovelace,
      });
    } else {
      out.push(generated);
    }
  }
  return out;
}
