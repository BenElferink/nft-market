import { formatAda } from "@aggro/tx";
import type { ChainId, Venue } from "@aggro/types";
import {
  assetPath,
  collectionPath,
  latestMintImageFromAssets,
  listingHasAsk,
  resolveChain,
  resolveCollectionMedia,
  type MarketEventKind,
} from "@aggro/types";
import type { Catalog } from "./seed.ts";
import { usesSeedCatalog } from "./store.ts";

export type ActivityKind = MarketEventKind;

export type ActivityEvent = {
  id: string;
  label: string;
  venue: Venue;
  chain?: ChainId;
  href?: string;
  ago: string;
  at: number;
  kind: ActivityKind;
  policyId?: string;
  image?: string;
  unit?: string;
};

const MINUTE = 60_000;
const HOUR = 60 * MINUTE;
const DAY = 24 * HOUR;

export function formatAgo(at: number, now = Date.now()): string {
  const delta = Math.max(MINUTE, now - at);
  const mins = Math.round(delta / MINUTE);
  if (mins < 60) return `${mins}m ago`;
  const hours = Math.round(delta / HOUR);
  if (hours < 48) return `${hours}h ago`;
  const days = Math.round(delta / DAY);
  if (days < 60) return `${days}d ago`;
  const months = Math.max(1, Math.round(days / 30));
  if (months < 24) return `${months}mo ago`;
  const years = Math.max(1, Math.round(days / 365));
  return `${years}y ago`;
}

function stamp(id: string, fallback: number): number {
  const n = [...id].reduce((sum, ch) => sum + ch.charCodeAt(0), 0);
  return fallback - ((n % 180) + 1) * MINUTE;
}

function listingPostedAt(listing: Catalog["listings"][number], now: number): number {
  if (listing.listedAt) {
    const at = Date.parse(listing.listedAt);
    if (Number.isFinite(at)) return at;
  }
  return stamp(listing.id, now);
}

function withAgo(event: Omit<ActivityEvent, "ago">, now: number): ActivityEvent {
  return { ...event, ago: formatAgo(event.at, now) };
}

function listingImage(catalog: Catalog, unit?: string): string | undefined {
  if (!unit) return undefined;
  const listing = catalog.listings.find((item) => item.asset.unit === unit);
  if (listing?.image) return listing.image;
  const sale = catalog.sales?.find((item) => item.asset.unit === unit);
  return sale?.image || undefined;
}

function collectionImage(catalog: Catalog, policyId?: string): string | undefined {
  if (!policyId) return undefined;
  const collection = catalog.collections.find((item) => item.policyId === policyId);
  if (!collection) return undefined;
  const mint = latestMintImageFromAssets(
    catalog.listings
      .filter((item) => item.collectionPolicyId === policyId)
      .map((item) => ({
        unit: item.asset.unit,
        image: item.image,
        assetName: item.asset.assetName,
      })),
  );
  return resolveCollectionMedia(collection, mint).logo;
}

function liveEvents(catalog: Catalog, now: number): ActivityEvent[] {
  const events: Omit<ActivityEvent, "ago">[] = [
    // Collection desks include unlisted assets as seller-less rows priced at 0.
    ...catalog.listings.filter((listing) => listingHasAsk(listing)).map((listing) => ({
      id: listing.id,
      label: `Listed ${listing.name} at ${formatAda(listing.priceLovelace, listing.chain)}`,
      venue: listing.venue,
      chain: resolveChain(listing.chain),
      href: assetPath(listing.asset.unit, listing.chain),
      at: listingPostedAt(listing, now),
      kind: "list" as const,
      policyId: listing.collectionPolicyId,
      unit: listing.asset.unit,
      image: listing.image || undefined,
    })),
    ...catalog.offers.map((offer) => {
      const unit =
        offer.kind === "asset" && offer.assetName ? `${offer.policyId}${offer.assetName}` : undefined;
      return {
        id: offer.id,
        label: `${offer.kind === "collection" ? "Collection bid" : "Asset bid"} ${formatAda(offer.amountLovelace, offer.chain)}`,
        venue: offer.venue,
        chain: resolveChain(offer.chain),
        href: unit ? assetPath(unit, offer.chain) : collectionPath(offer.policyId, offer.chain),
        at: stamp(offer.id, now),
        kind: "bid" as const,
        policyId: offer.policyId,
        unit,
        image: unit ? listingImage(catalog, unit) : collectionImage(catalog, offer.policyId),
      };
    }),
    ...(catalog.sales ?? []).map((sale) => ({
      id: sale.id,
      label: `Sold ${sale.name} for ${formatAda(sale.priceLovelace, sale.chain)}`,
      venue: sale.venue,
      chain: resolveChain(sale.chain),
      href: assetPath(sale.asset.unit, sale.chain),
      at: Date.parse(sale.soldAt) || stamp(sale.id, now),
      kind: "sale" as const,
      policyId: sale.collectionPolicyId,
      unit: sale.asset.unit,
      image: sale.image || undefined,
    })),
  ];
  return events.map((event) => withAgo(event, now));
}

function relistsForListing(
  listing: Catalog["listings"][number],
  lastSaleAt: number | undefined,
  now: number,
): Omit<ActivityEvent, "ago">[] {
  const seed = [...listing.id].reduce((sum, ch) => sum + ch.charCodeAt(0), 0);
  const count = (seed % 4) + 1;
  const start = lastSaleAt && lastSaleAt < now ? lastSaleAt : now - 400 * DAY;
  const span = Math.max(HOUR, now - start);
  return Array.from({ length: count }, (_, tick) => {
    const at = start + Math.floor((span * (tick + 1)) / (count + 1));
    const bump = BigInt((tick + 1) * 1_000_000);
    const price = BigInt(listing.priceLovelace) + bump;
    return {
      id: `${listing.id}:relist:${tick}`,
      label: `Relisted ${listing.name} at ${formatAda(price, listing.chain)}`,
      venue: listing.venue,
      chain: resolveChain(listing.chain),
      href: assetPath(listing.asset.unit, listing.chain),
      at,
      kind: "list" as const,
      policyId: listing.collectionPolicyId,
      unit: listing.asset.unit,
      image: listing.image || undefined,
    };
  });
}

export function catalogActivity(catalog: Catalog, now = Date.now()): ActivityEvent[] {
  const live = liveEvents(catalog, now);
  const lastSaleAt = new Map<string, number>();
  for (const event of live) {
    if (event.kind === "sale" && event.unit) {
      const prev = lastSaleAt.get(event.unit) ?? 0;
      if (event.at > prev) lastSaleAt.set(event.unit, event.at);
    }
  }
  const relists = usesSeedCatalog()
    ? catalog.listings
        .filter((listing) => listingHasAsk(listing))
        .flatMap((listing) =>
          relistsForListing(listing, lastSaleAt.get(listing.asset.unit), now).map((event) => withAgo(event, now)),
        )
    : [];
  return [...live, ...relists].sort((a, b) => b.at - a.at);
}

export function activityForAsset(events: ActivityEvent[], unit: string): ActivityEvent[] {
  return events.filter((event) => event.unit === unit);
}

export function activityForCollection(
  events: ActivityEvent[],
  policyId: string,
  chain?: ChainId,
): ActivityEvent[] {
  const desk = chain ? resolveChain(chain) : undefined;
  return events.filter(
    (event) => event.policyId === policyId && (!desk || resolveChain(event.chain) === desk),
  );
}

export type AssetMarketStory = {
  events: ActivityEvent[];
  headline: string;
};

export function assetMarketStory(catalog: Catalog, unit: string, now = Date.now()): AssetMarketStory {
  const listing = catalog.listings.find((item) => item.asset.unit === unit);
  const offers = catalog.offers.filter(
    (item) => item.kind === "asset" && item.assetName && `${item.policyId}${item.assetName}` === unit,
  );
  const sales = [...(catalog.sales ?? [])]
    .filter((item) => item.asset.unit === unit)
    .sort((a, b) => Date.parse(b.soldAt) - Date.parse(a.soldAt));
  const scoped: Catalog = {
    listings: listing ? [listing] : [],
    offers,
    sales,
    collections: catalog.collections,
  };
  const events = activityForAsset(catalogActivity(scoped, now), unit);
  const lastSale = sales[0];
  const lastSaleAt = lastSale ? Date.parse(lastSale.soldAt) : 0;
  const relists = events.filter(
    (event) => event.kind === "list" && event.at > lastSaleAt,
  );
  const offerCount = events.filter((event) => event.kind === "bid").length;
  const ask =
    listing && listingHasAsk(listing) ? formatAda(listing.priceLovelace, listing.chain) : null;
  const lastPrice = lastSale ? formatAda(lastSale.priceLovelace, lastSale.chain) : null;
  const lastAgo = lastSale ? formatAgo(Date.parse(lastSale.soldAt), now) : null;

  let headline: string;
  if (lastAgo && lastPrice && relists.length > 0 && ask) {
    const times = relists.length === 1 ? "once" : `${relists.length} times`;
    headline = `Last sold ${lastAgo} for ${lastPrice}. Relisted ${times} since, with no completed sale on the current ${ask} ask.`;
  } else if (lastAgo && lastPrice && ask) {
    headline = `Last sold ${lastAgo} for ${lastPrice}. Now listed at ${ask}${offerCount ? ` with ${offerCount} open offer${offerCount === 1 ? "" : "s"}` : ""}.`;
  } else if (lastAgo && lastPrice) {
    headline = `Last sold ${lastAgo} for ${lastPrice}. No live ask.`;
  } else if (ask) {
    headline = `No recorded sale. Listed at ${ask}${offerCount ? ` with ${offerCount} open offer${offerCount === 1 ? "" : "s"}` : ""}.`;
  } else {
    headline = "No recorded market activity yet.";
  }

  return { events, headline };
}
