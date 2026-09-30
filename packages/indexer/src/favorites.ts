import {
  displayAssetName,
  isCatalogNft,
  listingHasAsk,
  parseChainParam,
  resolveChain,
  splitCardanoUnit,
  type ChainId,
  type Listing,
} from "@aggro/types";
import { listingStubFromAsset } from "./catalog-sync.ts";
import { fetchAssetMetas, fetchListingsByUnits, type AssetMetaDoc } from "./firebase.ts";
import { getCatalog, usesSeedCatalog } from "./store.ts";

export const FAVORITE_LIMIT = 100;

export type FavoriteRef = {
  chain: ChainId;
  unit: string;
};

export function dedupeFavorites(refs: readonly FavoriteRef[]): FavoriteRef[] {
  const seen = new Set<string>();
  const out: FavoriteRef[] = [];
  for (const ref of refs) {
    const chain = parseChainParam(ref.chain);
    const unit = ref.unit?.trim().toLowerCase() ?? "";
    if (!chain || !/^[0-9a-f]{8,256}$/.test(unit)) continue;
    const key = `${chain}:${unit}`;
    if (seen.has(key)) continue;
    seen.add(key);
    out.push({ chain, unit });
    if (out.length >= FAVORITE_LIMIT) break;
  }
  return out;
}

function priceOf(listing: Listing): bigint | null {
  try {
    const price = BigInt(listing.priceLovelace);
    return price > 0n ? price : null;
  } catch {
    return null;
  }
}

function unnamedFavorite(ref: FavoriteRef): Listing {
  const chain = resolveChain(ref.chain);
  const parts = chain === "cardano" ? splitCardanoUnit(ref.unit) : { policyId: "", assetName: ref.unit };
  return {
    id: `asset:${ref.unit}`,
    venue: "aggro",
    chain,
    utxo: { txHash: "0".repeat(64), index: 0 },
    asset: { policyId: parts.policyId, assetName: parts.assetName, unit: ref.unit },
    name: displayAssetName(parts.assetName, ref.unit.slice(0, 8)),
    image: "",
    priceLovelace: "0",
    seller: "",
    collectionPolicyId: parts.policyId,
  };
}

/** Cheapest live ask for this unit. Otherwise the stored asset, then a name-only stub. */
export function chooseFavoriteListing(
  ref: FavoriteRef,
  listings: readonly Listing[],
  meta?: AssetMetaDoc,
): Listing {
  const chain = resolveChain(ref.chain);
  const unit = ref.unit.toLowerCase();
  const asks = listings
    .filter(
      (listing) =>
        resolveChain(listing.chain) === chain &&
        listing.asset.unit.toLowerCase() === unit &&
        listingHasAsk(listing),
    )
    .sort((left, right) => {
      const a = priceOf(left);
      const b = priceOf(right);
      if (a == null || b == null || a === b) return left.id.localeCompare(right.id);
      return a < b ? -1 : 1;
    });
  if (asks[0]) return asks[0];
  if (meta && meta.unit.toLowerCase() === unit) return listingStubFromAsset({ ...meta, chain });
  return unnamedFavorite({ chain, unit });
}

export async function loadFavoriteAssets(refs: readonly FavoriteRef[]): Promise<Listing[]> {
  const unique = dedupeFavorites(refs);
  if (!unique.length) return [];
  if (usesSeedCatalog()) {
    const catalog = getCatalog();
    return unique.map((ref) => chooseFavoriteListing(ref, catalog.listings));
  }
  const byChain = new Map<ChainId, string[]>();
  for (const ref of unique) {
    const units = byChain.get(ref.chain) ?? [];
    units.push(ref.unit);
    byChain.set(ref.chain, units);
  }
  const listings: Listing[] = [];
  const metas = new Map<string, AssetMetaDoc>();
  await Promise.all(
    [...byChain.entries()].map(async ([chain, units]) => {
      const [found, meta] = await Promise.all([
        fetchListingsByUnits(units, chain),
        fetchAssetMetas(units, chain),
      ]);
      listings.push(...found);
      for (const [unit, doc] of meta) metas.set(`${chain}:${unit}`, doc);
    }),
  );
  return unique
    .map((ref) =>
      chooseFavoriteListing(ref, listings, metas.get(`${ref.chain}:${ref.unit.toLowerCase()}`)),
    )
    .filter((listing) => isCatalogNft(listing.asset));
}
