import { UnavailableState } from "@/components/ui/unavailable-state";
import { CHAIN_ORDER, VENUE_FILTER_ORDER } from "@aggro/types";
import { loadActivityFirstPage, loadCollectionsByPolicyIds, loadLatestMintImages, loadShellCatalog } from "@/lib/catalog-loaders";
import { HomeMarket } from "@/components/home-market";
import { HomeActivityGrid } from "@/components/home-activity-grid";
import { ACTIVITY_PAGE_SIZE, activityQueryKey } from "@/lib/home-activity";
import { defaultHomeRange } from "@/lib/home-range";
import { HomePageFeeds } from "@/components/home-page-feeds";

export const dynamic = "force-dynamic";

type Search = Record<string, string | string[] | undefined>;
const one = (value: string | string[] | undefined) => (Array.isArray(value) ? value[0] : value);

export default async function HomePage({ searchParams }: { searchParams?: Promise<Search> }) {
  const search = (await searchParams) ?? {};
  // The same reading of the address as the feed's filters, so the server's rows answer the client's first key.
  const chain = CHAIN_ORDER.find(known => known === one(search.chain));
  const venue = VENUE_FILTER_ORDER.find(known => known === one(search.venue));
  const catalog = await loadShellCatalog();
  if (catalog.loadError) return <UnavailableState title="The market could not be loaded" />;
  const collectionWindows = catalog.topCollections ?? { 1: [], 7: [], 30: [], 90: [] };
  const salesWindows = catalog.topSold ?? { 1: [], 7: [], 30: [], 90: [] };
  const soldPolicies = Object.values(salesWindows).flatMap(rows => rows.map(sale => sale.collectionPolicyId || sale.asset.policyId)).filter(Boolean);
  const [mintImages, activity, soldCollections] = await Promise.all([
    loadLatestMintImages(Object.values(collectionWindows).flatMap(rows => rows.map(row => row.collection))),
    loadActivityFirstPage(chain, venue, ACTIVITY_PAGE_SIZE),
    // Names only decorate the cards: a failed read falls back to the policy.
    soldPolicies.length ? loadCollectionsByPolicyIds(soldPolicies).catch(() => []) : [],
  ]);

  return (
    <div className="space-y-8">
      <HomePageFeeds initialRange={defaultHomeRange(salesWindows, collectionWindows)}>
        <HomeMarket salesWindows={salesWindows} collectionTitles={Object.fromEntries(soldCollections.map(row => [row.policyId, row.title]))} windows={collectionWindows} mintImages={mintImages}
          stats={{ volume24hLovelace: catalog.volume24hLovelace ?? null, offerTvlLovelace: catalog.offerTvlLovelace ?? null,
            listingCount: catalog.listingCount ?? null, collectionCount: catalog.collectionCount ?? null, lastSaleAt: catalog.lastSaleAt ?? null }} />
        <HomeActivityGrid initial={activity ? { queryKey: activityQueryKey(chain, venue), page: activity } : undefined} />
      </HomePageFeeds>
    </div>
  );
}
