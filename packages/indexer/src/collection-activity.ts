import type { ChainId } from "@aggro/types";
import { resolveChain } from "@aggro/types";
import { activityForCollection, catalogActivity } from "./activity.ts";
import type { ActivityEvent } from "./activity.ts";
import { fetchMarketEvents, fetchSalesByPolicy } from "./firebase.ts";
import { marketEventsToActivity, withRecordedSales } from "./market-activity.ts";
import { loadCatalog, usesSeedCatalog } from "./store.ts";

/** Collection tape. Production reads recorded chain events. Seed keeps the demo catalog. */
export async function loadCollectionActivity(policyId: string, chain?: ChainId): Promise<ActivityEvent[]> {
  const desk = chain ? resolveChain(chain) : undefined;
  if (usesSeedCatalog()) {
    const catalog = await loadCatalog();
    const onDesk = (item: { chain?: ChainId }) => !desk || resolveChain(item.chain) === desk;
    return activityForCollection(
      catalogActivity({
        listings: catalog.listings.filter((item) => item.collectionPolicyId === policyId && onDesk(item)),
        offers: catalog.offers.filter((item) => item.policyId === policyId && onDesk(item)),
        sales: (catalog.sales ?? []).filter((item) => item.collectionPolicyId === policyId && onDesk(item)),
        collections: catalog.collections.filter((item) => item.policyId === policyId && onDesk(item)),
      }),
      policyId,
      chain,
    );
  }
  const [recorded, sales] = await Promise.all([
    fetchMarketEvents(policyId, 1_000, chain),
    fetchSalesByPolicy(policyId, 1_000, chain),
  ]);
  return marketEventsToActivity(withRecordedSales(recorded, sales));
}
