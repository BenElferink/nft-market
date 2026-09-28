import {
  catalogLocalId,
  listingHasAsk,
  resolveChain,
  splitCardanoUnit,
  type ChainId,
  type CollectionRecord,
  type Listing,
  type MarketEvent,
  type Offer,
  type Sale,
} from "@aggro/types";
import type { ActivityEvent } from "./activity.ts";
import {
  fetchMarketEvents,
  fetchRecentMarketEvents,
  fetchRecentSales,
  fetchSalesByPolicy,
  fetchSalesByUnit,
} from "./firebase.ts";
import {
  eventsFromOpen,
  marketEventsToActivity,
  withCollectionLogos,
  withRecordedSales,
} from "./market-activity.ts";
import {
  loadCatalog,
  loadCollectionsByPolicyIds,
  loadLatestMintImages,
  usesSeedCatalog,
} from "./store.ts";

const MINUTE = 60_000;
const ACTIVITY_CAP = 1_000;

function seedOfferPostedAt(offer: Offer, now = Date.now()): string {
  const n = [...offer.id].reduce((sum, ch) => sum + ch.charCodeAt(0), 0);
  return new Date(now - ((n % 180) + 1) * MINUTE).toISOString();
}

function seedMarketEvents(
  listings: Listing[],
  offers: Offer[],
  sales: Sale[],
): MarketEvent[] {
  const live = listings.filter((item) => listingHasAsk(item));
  const opened = eventsFromOpen({
    listings: live,
    offers,
    postedAt: (utxo) => {
      const listing = live.find(
        (item) =>
          item.utxo.txHash === utxo.txHash && item.utxo.index === utxo.index,
      );
      if (listing?.listedAt) return listing.listedAt;
      const offer = offers.find(
        (item) =>
          item.utxo.txHash === utxo.txHash && item.utxo.index === utxo.index,
      );
      return offer ? seedOfferPostedAt(offer) : undefined;
    },
  });
  return withRecordedSales(opened, sales);
}

function collectionStub(policyId: string, chain?: ChainId): CollectionRecord {
  return {
    policyId,
    chain,
    title: "",
    description: "",
    logo: "",
    banner: "",
    socials: {},
    ownerAddress: "",
  };
}

async function attachCollectionLogos(
  events: MarketEvent[],
): Promise<MarketEvent[]> {
  const ids = [
    ...new Set(
      events
        .filter((event) => event.offerKind === "collection" && event.policyId)
        .map((event) => event.policyId),
    ),
  ];
  if (!ids.length) return events;
  const known = usesSeedCatalog()
    ? (await loadCatalog()).collections.filter((row) =>
        ids.includes(row.policyId),
      )
    : await loadCollectionsByPolicyIds(ids);
  const rows = ids.map((policyId) => {
    const event = events.find((item) => item.policyId === policyId);
    return (
      known.find((row) => row.policyId === policyId) ??
      collectionStub(policyId, event?.chain)
    );
  });
  const mints = await loadLatestMintImages(rows);
  return withCollectionLogos(events, rows, mints);
}

async function present(events: MarketEvent[]): Promise<ActivityEvent[]> {
  return marketEventsToActivity(await attachCollectionLogos(events));
}

/** Collection tape. Production reads recorded chain events. Seed uses authored lists, bids, and sales. */
export async function loadCollectionActivity(
  policyId: string,
  chain?: ChainId,
): Promise<ActivityEvent[]> {
  const desk = chain ? resolveChain(chain) : undefined;
  if (usesSeedCatalog()) {
    const catalog = await loadCatalog();
    const onDesk = (item: { chain?: ChainId }) =>
      !desk || resolveChain(item.chain) === desk;
    return present(
      seedMarketEvents(
        catalog.listings.filter(
          (item) => item.collectionPolicyId === policyId && onDesk(item),
        ),
        catalog.offers.filter(
          (item) => item.policyId === policyId && onDesk(item),
        ),
        (catalog.sales ?? []).filter(
          (item) => item.collectionPolicyId === policyId && onDesk(item),
        ),
      ),
    );
  }
  const [recorded, sales] = await Promise.all([
    fetchMarketEvents(policyId, ACTIVITY_CAP, chain),
    fetchSalesByPolicy(policyId, ACTIVITY_CAP, chain),
  ]);
  return present(withRecordedSales(recorded, sales));
}

function eventsForUnit(events: MarketEvent[], unit: string): MarketEvent[] {
  const local = catalogLocalId(unit);
  return events.filter(
    (event) => event.unit && catalogLocalId(event.unit) === local,
  );
}

/** Per-asset tape - same market events + sales pipeline as global/collection activity. */
export async function loadAssetActivity(
  unit: string,
  chain?: ChainId,
): Promise<ActivityEvent[]> {
  const { policyId } = splitCardanoUnit(unit);
  const desk = chain ? resolveChain(chain) : undefined;
  if (usesSeedCatalog()) {
    const catalog = await loadCatalog();
    const onDesk = (item: { chain?: ChainId }) =>
      !desk || resolveChain(item.chain) === desk;
    const local = catalogLocalId(unit);
    return present(
      eventsForUnit(
        seedMarketEvents(
          catalog.listings.filter(
            (item) =>
              item.collectionPolicyId === policyId &&
              catalogLocalId(item.asset.unit) === local &&
              onDesk(item),
          ),
          catalog.offers.filter(
            (item) =>
              item.policyId === policyId &&
              onDesk(item) &&
              item.kind === "asset" &&
              item.assetName &&
              catalogLocalId(`${item.policyId}${item.assetName}`) === local,
          ),
          (catalog.sales ?? []).filter(
            (item) =>
              item.collectionPolicyId === policyId &&
              catalogLocalId(item.asset.unit) === local &&
              onDesk(item),
          ),
        ),
        unit,
      ),
    );
  }
  const [recorded, sales] = await Promise.all([
    fetchMarketEvents(policyId, ACTIVITY_CAP, chain),
    fetchSalesByUnit(unit, chain),
  ]);
  return present(withRecordedSales(eventsForUnit(recorded, unit), sales));
}

/** Same event log as a collection tape, across every collection. */
export async function loadGlobalActivity(): Promise<ActivityEvent[]> {
  if (usesSeedCatalog()) {
    const catalog = await loadCatalog();
    return present(
      seedMarketEvents(catalog.listings, catalog.offers, catalog.sales ?? []),
    );
  }
  const [recorded, sales] = await Promise.all([
    fetchRecentMarketEvents(ACTIVITY_CAP),
    fetchRecentSales(ACTIVITY_CAP),
  ]);
  return present(withRecordedSales(recorded, sales));
}
