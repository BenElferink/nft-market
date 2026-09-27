import type { ChainId } from "@aggro/types";
import { resolveChain, splitCardanoUnit } from "@aggro/types";
import { catalogAsset, type CatalogAsset } from "./catalog-asset.ts";
import {
  fetchAssetMeta,
  fetchCollection,
  fetchListingsByUnit,
  fetchOffersByUnit,
  fetchSalesByUnit,
} from "./firebase.ts";
import { listingStubFromAsset } from "./catalog-sync.ts";
import { getCatalog, loadCatalog, loadShellCatalog, usesSeedCatalog } from "./store.ts";
import type { Catalog } from "./seed.ts";

const globalMem = globalThis as typeof globalThis & { __aggroCatalog?: Catalog };

/** Point-read a unit without hydrating tens of thousands of asks. */
export async function loadAssetPage(
  unit: string,
  chain?: ChainId,
): Promise<{ catalog: Catalog; resolved: CatalogAsset | null }> {
  if (usesSeedCatalog()) {
    if (globalMem.__aggroCatalog) {
      const resolved = catalogAsset(getCatalog(), unit, chain);
      if (resolved) return { catalog: getCatalog(), resolved };
    }
    const catalog = await loadCatalog();
    return { catalog, resolved: catalogAsset(catalog, unit, chain) };
  }

  const desk = resolveChain(chain);
  const [listings, offers, sales, shell, stored] = await Promise.all([
    fetchListingsByUnit(unit, desk),
    fetchOffersByUnit(unit, desk),
    fetchSalesByUnit(unit, desk),
    loadShellCatalog(),
    fetchAssetMeta(unit, desk),
  ]);
  const policyId =
    listings[0]?.collectionPolicyId ??
    sales[0]?.collectionPolicyId ??
    stored?.policyId ??
    (desk === "cardano" ? splitCardanoUnit(unit).policyId : "");
  const collection =
    (policyId ? await fetchCollection(policyId, desk) : null) ??
    shell.collections.find((row) => row.policyId === policyId && resolveChain(row.chain) === desk);
  const catalog: Catalog = {
    listings: listings.length ? listings : stored ? [listingStubFromAsset(stored)] : [],
    offers,
    sales,
    collections: collection ? [collection] : shell.collections,
  };
  const resolved = catalogAsset(catalog, unit, chain);
  if (resolved) return { catalog, resolved };
  const inShell = catalogAsset(shell, unit, chain);
  if (inShell) return { catalog: shell, resolved: inShell };
  return { catalog, resolved: null };
}
