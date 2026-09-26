import type { ChainId } from "@aggro/types";
import { catalogAsset, type CatalogAsset } from "./catalog-asset.ts";
import { fetchAssetRecord } from "./firebase.ts";
import { getCatalog, loadCatalog, loadShellCatalog } from "./store.ts";
import type { Catalog } from "./seed.ts";

const globalMem = globalThis as typeof globalThis & { __aggroCatalog?: Catalog };

/** Point-read a unit without hydrating tens of thousands of asks. */
export async function loadAssetPage(
  unit: string,
  chain?: ChainId,
): Promise<{ catalog: Catalog; resolved: CatalogAsset | null }> {
  if (globalMem.__aggroCatalog) {
    const resolved = catalogAsset(getCatalog(), unit, chain);
    if (resolved) return { catalog: getCatalog(), resolved };
  }

  const [shell, record] = await Promise.all([loadShellCatalog(), fetchAssetRecord(unit)]);
  if (record) {
    const catalog: Catalog = {
      listings: record.listing ? [record.listing] : [],
      offers: record.offers,
      sales: record.sales,
      collections: shell.collections,
    };
    const resolved = catalogAsset(catalog, unit, chain);
    if (resolved) return { catalog, resolved };
  }
  const inShell = catalogAsset(shell, unit, chain);
  if (inShell) return { catalog: shell, resolved: inShell };

  const full = await loadCatalog();
  return { catalog: full, resolved: catalogAsset(full, unit, chain) };
}
