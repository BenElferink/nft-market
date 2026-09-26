import type { ChainId } from "@aggro/types";
import { catalogAsset, type CatalogAsset } from "./catalog-asset.ts";
import {
  fetchCollection,
  fetchListingsByUnit,
  fetchOffersByUnit,
  fetchSalesByUnit,
} from "./firebase.ts";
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

  const [listings, offers, sales, shell] = await Promise.all([
    fetchListingsByUnit(unit),
    fetchOffersByUnit(unit),
    fetchSalesByUnit(unit),
    loadShellCatalog(),
  ]);
  const policyId = listings[0]?.collectionPolicyId ?? sales[0]?.collectionPolicyId ?? unit.slice(0, 56);
  const collection = (await fetchCollection(policyId)) ?? shell.collections.find((row) => row.policyId === policyId);
  const catalog: Catalog = {
    listings,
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
