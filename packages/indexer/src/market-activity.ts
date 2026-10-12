import { formatAda, readAppNetwork, type NetworkId } from "@aggro/tx";
import { paymentKeyHashHex } from "@aggro/tx/scripts";
import {
  assetPath,
  collectionPath,
  resolveChain,
  resolveCollectionMedia,
  type ChainId,
  type Listing,
  type MarketEvent,
  type Offer,
  type Sale,
} from "@aggro/types";
import { formatAgo, type ActivityEvent } from "./activity.ts";

const SHELLEY: Record<NetworkId, { startSlot: number; startUnix: number }> = {
  mainnet: { startSlot: 4_492_800, startUnix: 1_596_059_091 },
  preprod: { startSlot: 0, startUnix: 1_654_041_600 },
  preview: { startSlot: 0, startUnix: 1_666_656_000 },
};

export function slotToIso(slot: number | undefined, network: NetworkId = readAppNetwork()): string | undefined {
  if (slot == null || !Number.isFinite(slot) || slot <= 0) return undefined;
  const era = SHELLEY[network];
  const unix = era.startUnix + (slot - era.startSlot);
  if (unix <= 0) return undefined;
  return new Date(unix * 1000).toISOString();
}

export type TxOutput = {
  address: string;
  lovelace: bigint;
  units: string[];
};

export type SpendObservation = {
  txHash: string;
  spentAt: string;
  watch: Set<string>;
  spentListings: Array<Listing & { postedAt?: string }>;
  spentOffers: Array<Offer & { postedAt?: string }>;
  createdListings: Listing[];
  createdOffers: Offer[];
  outputs: TxOutput[];
};

function positive(amount: string | undefined): boolean {
  try {
    return BigInt(amount ?? "0") > 0n;
  } catch {
    return false;
  }
}

function sameWallet(left: string, right: string): boolean {
  if (!left || !right) return false;
  if (left === right) return true;
  try {
    return paymentKeyHashHex(left) === paymentKeyHashHex(right);
  } catch {
    return false;
  }
}

function offerUnit(offer: Offer): string | undefined {
  if (offer.kind === "asset" && offer.assetName) return `${offer.policyId}${offer.assetName}`;
  return undefined;
}

function holdsTarget(output: TxOutput, offer: Offer): string | undefined {
  const unit = offerUnit(offer);
  if (unit) return output.units.includes(unit) ? unit : undefined;
  return output.units.find((item) => item.startsWith(offer.policyId) && item.length > offer.policyId.length);
}

function nftSentTo(outputs: TxOutput[], address: string, offer: Offer): string | undefined {
  for (const output of outputs) {
    if (!sameWallet(output.address, address)) continue;
    const unit = holdsTarget(output, offer);
    if (unit) return unit;
  }
  return undefined;
}

function adaReturned(outputs: TxOutput[], address: string): boolean {
  return outputs.some((output) => sameWallet(output.address, address) && output.lovelace > 0n);
}

function targetInOutputs(outputs: TxOutput[], offer: Offer): boolean {
  return outputs.some((output) => Boolean(holdsTarget(output, offer)));
}

function listEvent(listing: Listing, at: string | undefined): MarketEvent | null {
  if (!at || !positive(listing.priceLovelace) || !listing.seller) return null;
  return {
    id: `list:${listing.id}`,
    kind: "list",
    venue: listing.venue,
    chain: resolveChain(listing.chain),
    at,
    policyId: listing.collectionPolicyId,
    unit: listing.asset.unit,
    name: listing.name,
    image: listing.image || undefined,
    amountLovelace: listing.priceLovelace,
    listingId: listing.id,
    txHash: listing.utxo.txHash,
  };
}

function bidEvent(offer: Offer, at: string | undefined): MarketEvent | null {
  if (!at || !positive(offer.amountLovelace)) return null;
  const unit = offerUnit(offer);
  return {
    id: `bid:${offer.id}`,
    kind: "bid",
    venue: offer.venue,
    chain: resolveChain(offer.chain),
    at,
    policyId: offer.policyId,
    unit,
    offerKind: offer.kind,
    amountLovelace: offer.amountLovelace,
    txHash: offer.utxo.txHash,
  };
}

export function eventsFromOpen(input: {
  listings: Listing[];
  offers: Offer[];
  postedAt: (utxo: { txHash: string; index: number }) => string | undefined;
}): MarketEvent[] {
  const events: MarketEvent[] = [];
  for (const listing of input.listings) {
    const event = listEvent(listing, input.postedAt(listing.utxo));
    if (event) events.push(event);
  }
  for (const offer of input.offers) {
    const event = bidEvent(offer, input.postedAt(offer.utxo));
    if (event) events.push(event);
  }
  return events;
}

function paidOut(outputs: TxOutput[], watch: Set<string>, nftAddress: string): boolean {
  return outputs.some((output) => {
    if (watch.has(output.address) || output.address === nftAddress) return false;
    return output.lovelace >= 1_000_000n;
  });
}

/** Listing and offer rows whose UTxO was spent. Independent of whether an activity event was emitted. */
export function spentOutputRemovals(tx: Pick<SpendObservation, "spentListings" | "spentOffers">): {
  listingIds: string[];
  offerIds: string[];
} {
  return {
    listingIds: tx.spentListings.map((listing) => listing.id),
    offerIds: tx.spentOffers.map((offer) => offer.id),
  };
}

export function eventsFromSpend(tx: SpendObservation): MarketEvent[] {
  const events: MarketEvent[] = [];
  const continuations = new Set<string>();

  for (const offer of tx.spentOffers) {
    const posted = bidEvent(offer, offer.postedAt);
    if (posted) events.push(posted);
    const moved = nftSentTo(tx.outputs, offer.offeror, offer);
    const unit = moved ?? offerUnit(offer);
    const name = unit ? unit.slice(-12) : undefined;
    const shared = {
      venue: offer.venue,
      chain: resolveChain(offer.chain),
      at: tx.spentAt,
      policyId: offer.policyId,
      unit,
      name,
      offerKind: offer.kind,
      amountLovelace: offer.amountLovelace,
      txHash: tx.txHash,
    };
    if (moved) {
      events.push({ ...shared, id: `accept:${tx.txHash}:${offer.id}`, kind: "accept" });
      continue;
    }
    const samePriceRepost = tx.spentListings.some((listing) => {
      const matches = offer.kind === "asset" ? listing.asset.unit === offerUnit(offer) : listing.collectionPolicyId === offer.policyId;
      if (!matches) return false;
      return tx.createdListings.some(
        (next) => next.asset.unit === listing.asset.unit && next.priceLovelace === listing.priceLovelace,
      );
    });
    if (adaReturned(tx.outputs, offer.offeror) && (targetInOutputs(tx.outputs, offer) || samePriceRepost)) {
      const suppressed = tx.createdListings
        .filter((next) =>
          tx.spentListings.some(
            (listing) => listing.asset.unit === next.asset.unit && listing.priceLovelace === next.priceLovelace,
          ),
        )
        .map((next) => next.id);
      for (const id of suppressed) continuations.add(id);
      events.push({
        ...shared,
        id: `reject:${tx.txHash}:${offer.id}`,
        kind: "reject",
        suppressListingIds: suppressed,
      });
      continue;
    }
    events.push({ ...shared, id: `cancel:${tx.txHash}:${offer.id}`, kind: "cancel" });
  }

  for (const listing of tx.spentListings) {
    const posted = listEvent(listing, listing.postedAt);
    if (posted) events.push(posted);
    const successor = tx.createdListings.find((next) => next.asset.unit === listing.asset.unit);
    if (successor && successor.priceLovelace !== listing.priceLovelace && positive(successor.priceLovelace)) {
      continuations.add(successor.id);
      events.push({
        id: `price:${tx.txHash}:${listing.asset.unit}`,
        kind: "update-price",
        venue: successor.venue,
        chain: resolveChain(listing.chain),
        at: tx.spentAt,
        policyId: listing.collectionPolicyId,
        unit: listing.asset.unit,
        name: listing.name || successor.name,
        image: successor.image || listing.image || undefined,
        amountLovelace: successor.priceLovelace,
        previousAmountLovelace: listing.priceLovelace,
        txHash: tx.txHash,
        suppressListingIds: [successor.id],
      });
      continue;
    }
    if (successor && successor.priceLovelace === listing.priceLovelace) {
      if (successor.venue === listing.venue) continuations.add(successor.id);
      continue;
    }
    const dest = tx.outputs.find((output) => output.units.includes(listing.asset.unit));
    if (!dest || tx.watch.has(dest.address)) continue;
    const chain = resolveChain(listing.chain);
    const shared = {
      venue: listing.venue,
      chain,
      at: tx.spentAt,
      policyId: listing.collectionPolicyId,
      unit: listing.asset.unit,
      name: listing.name,
      image: listing.image || undefined,
      amountLovelace: listing.priceLovelace,
      txHash: tx.txHash,
    };
    if (sameWallet(dest.address, listing.seller)) {
      events.push({ ...shared, id: `unlist:${tx.txHash}:${listing.asset.unit}`, kind: "unlist" });
    } else {
      // A payout under 1 ADA is still a sale. The threshold only marks a priced leg.
      void paidOut(tx.outputs, tx.watch, dest.address);
      events.push({ ...shared, id: `sale:${tx.txHash}:${listing.asset.unit}`, kind: "sale" });
    }
  }

  for (const listing of tx.createdListings) {
    if (continuations.has(listing.id)) continue;
    if (tx.spentListings.some((spent) => spent.asset.unit === listing.asset.unit)) continue;
    const event = listEvent(listing, tx.spentAt);
    if (event) events.push(event);
  }
  for (const offer of tx.createdOffers) {
    if (tx.spentOffers.some((spent) => spent.id === offer.id)) continue;
    const event = bidEvent(offer, tx.spentAt);
    if (event) events.push(event);
  }
  return events;
}

export function withRecordedSales(events: MarketEvent[], sales: Sale[]): MarketEvent[] {
  const seen = new Set(
    events.filter((event) => event.kind === "sale").map((event) => `${event.txHash ?? ""}:${event.unit ?? ""}`),
  );
  const extra: MarketEvent[] = [];
  for (const sale of sales) {
    if (!positive(sale.priceLovelace)) continue;
    const txHash = sale.id.startsWith("sale:") ? sale.id.slice("sale:".length) : sale.id;
    const key = `${txHash}:${sale.asset.unit}`;
    if (seen.has(key)) continue;
    seen.add(key);
    extra.push({
      id: `sale:${txHash}:${sale.asset.unit}`,
      kind: "sale",
      venue: sale.venue,
      chain: resolveChain(sale.chain),
      at: sale.soldAt,
      policyId: sale.collectionPolicyId,
      unit: sale.asset.unit,
      name: sale.name,
      image: sale.image || undefined,
      amountLovelace: sale.priceLovelace,
      txHash,
    });
  }
  return [...events, ...extra];
}

export function presentMarketEvents(events: MarketEvent[]): MarketEvent[] {
  const hide = new Set(events.flatMap((event) => event.suppressListingIds ?? []));
  const accepted = new Set(
    events
      .filter((event) => event.kind === "accept" && event.txHash && event.unit)
      .map((event) => `${event.txHash}:${event.unit}`),
  );
  const seen = new Set<string>();
  const visible: MarketEvent[] = [];
  for (const event of events) {
    if (event.kind === "list" && event.listingId && hide.has(event.listingId)) continue;
    if (event.kind === "sale" && event.txHash && event.unit && accepted.has(`${event.txHash}:${event.unit}`)) continue;
    if (seen.has(event.id)) continue;
    seen.add(event.id);
    visible.push(event);
  }
  return visible;
}

function eventLabel(event: MarketEvent): string {
  const price = event.amountLovelace ? formatAda(event.amountLovelace, event.chain) : "";
  const previous = event.previousAmountLovelace ? formatAda(event.previousAmountLovelace, event.chain) : "";
  const name = event.name || "asset";
  const bid = event.offerKind === "collection" ? "collection bid" : `bid on ${name}`;
  switch (event.kind) {
    case "list":
      return `Listed ${name} at ${price}`;
    case "unlist":
      return `Unlisted ${name}`;
    case "update-price":
      return previous ? `Updated ${name} from ${previous} to ${price}` : `Updated ${name} to ${price}`;
    case "sale":
      return `Sold ${name} for ${price}`;
    case "bid":
      return event.offerKind === "collection" ? `Collection bid ${price}` : `Asset bid ${price}`;
    case "accept":
      return `Accepted ${bid} for ${price}`;
    case "reject":
      return `Rejected ${bid} for ${price}`;
    case "cancel":
      return `Undid ${bid} for ${price}`;
  }
}

/** Collection bids and their accept, reject, and undo rows use the collection logo. */
export function withCollectionLogos(
  events: MarketEvent[],
  collections: Array<{
    policyId: string;
    chain?: ChainId;
    logo?: string;
    banner?: string;
    mediaOwnerSet?: boolean;
  }>,
  mintByPolicy: Record<string, string> = {},
): MarketEvent[] {
  return events.map((event) => {
    if (event.offerKind !== "collection" || !event.policyId) return event;
    const collection = collections.find(
      (row) =>
        row.policyId === event.policyId &&
        (!event.chain || !row.chain || resolveChain(row.chain) === resolveChain(event.chain)),
    );
    return {
      ...event,
      image: resolveCollectionMedia(
        {
          logo: collection?.logo,
          banner: collection?.banner,
          mediaOwnerSet: collection?.mediaOwnerSet,
        },
        mintByPolicy[event.policyId],
      ).logo,
    };
  });
}

export function marketEventsToActivity(events: MarketEvent[], now = Date.now()): ActivityEvent[] {
  return presentMarketEvents(events)
    .map((event) => {
      const at = Date.parse(event.at);
      const href = event.unit
        ? assetPath(event.unit, event.chain)
        : event.policyId
          ? collectionPath(event.policyId, event.chain)
          : undefined;
      return {
        id: event.id,
        label: eventLabel(event),
        venue: event.venue,
        chain: resolveChain(event.chain),
        href,
        at: Number.isFinite(at) ? at : now,
        ago: formatAgo(Number.isFinite(at) ? at : now, now),
        kind: event.kind,
        policyId: event.policyId,
        image: event.image,
        unit: event.unit,
      };
    })
    .sort((left, right) => right.at - left.at);
}
