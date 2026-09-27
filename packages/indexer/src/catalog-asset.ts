import type { ChainId, Listing } from "@aggro/types";
import { resolveChain, splitCardanoUnit } from "@aggro/types";
import type { Catalog } from "./seed.ts";
import { withListingMetadata } from "./seed.ts";
import { listingsFromSales } from "./top-sold.ts";
import { usesSeedCatalog } from "./store.ts";

export type CatalogAsset = {
  listing: Listing;
  /** False after a buy consumed the ask - offers can still fill. */
  listed: boolean;
};

function onDesk(
  chain: ChainId | undefined,
  item: { chain?: ChainId },
): boolean {
  return !chain || resolveChain(item.chain) === chain;
}

function unitFromOffer(
  policyId: string,
  assetName?: string,
): string | undefined {
  if (!assetName) return undefined;
  return `${policyId}${assetName}`;
}

/**
 * Live ask if listed. After a sale the NFT sits in the buyer’s wallet, not on
 * a script - keep the desk so remaining bids can still be accepted.
 */
export function catalogAsset(
  catalog: Catalog,
  unit: string,
  chain?: ChainId,
): CatalogAsset | null {
  const live = catalog.listings.find(
    (item) => item.asset.unit === unit && onDesk(chain, item) && item.priceLovelace !== "0",
  );
  if (live) {
    return {
      listing: usesSeedCatalog() ? withListingMetadata(live) : live,
      listed: true,
    };
  }

  const held = catalog.listings.find(
    (item) => item.asset.unit === unit && onDesk(chain, item),
  );
  if (held) {
    return {
      listing: usesSeedCatalog() ? withListingMetadata(held) : held,
      listed: false,
    };
  }

  const sale = [...(catalog.sales ?? [])]
    .filter((item) => item.asset.unit === unit && onDesk(chain, item))
    .sort((a, b) => Date.parse(b.soldAt) - Date.parse(a.soldAt))[0];
  const offer = catalog.offers.find(
    (item) =>
      item.kind === "asset" &&
      unitFromOffer(item.policyId, item.assetName) === unit &&
      onDesk(chain, item),
  );
  if (!sale && !offer) return null;

  const stub: Listing = sale
    ? {
        ...listingsFromSales([sale], [])[0]!,
        venue: "aggro",
        seller: "",
        priceLovelace: "0",
      }
    : {
        id: offer!.id,
        venue: "aggro",
        chain: offer!.chain,
        utxo: offer!.utxo,
        asset: {
          policyId: splitCardanoUnit(unit).policyId,
          assetName: splitCardanoUnit(unit).assetName,
          unit,
        },
        name: unit.slice(-16),
        image: "",
        priceLovelace: "0",
        seller: "",
        collectionPolicyId: splitCardanoUnit(unit).policyId,
      };

  return {
    listing: usesSeedCatalog() ? withListingMetadata(stub) : stub,
    listed: false,
  };
}
