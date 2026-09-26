import { adapters, type RawUtxo } from "@aggro/adapters";
import { defaultWatchAddresses, venueFromAddress, type Listing, type Offer, type Venue } from "@aggro/types";
import { getCatalog, saveChainSnapshot } from "./store.ts";

export type BlockfrostConfig = {
  projectId: string;
  baseUrl: string;
  extraAddresses?: string[];
  extraVenueMap?: Partial<Record<Venue, string[]>>;
};

/** Leave headroom under the cron `maxDuration` of 300s. */
const INDEX_BUDGET_MS = 270_000;
const BF_TIMEOUT_MS = 8_000;

async function bf<T>(cfg: BlockfrostConfig, path: string): Promise<T> {
  const res = await fetch(`${cfg.baseUrl}${path}`, {
    headers: { project_id: cfg.projectId },
    cache: "no-store",
    signal: AbortSignal.timeout(BF_TIMEOUT_MS),
  });
  // Unused script addresses 404 until the first UTxO lands.
  if (res.status === 404) return [] as T;
  if (!res.ok) {
    throw new Error(`Blockfrost ${path} ${res.status}`);
  }
  return res.json() as Promise<T>;
}

type BfUtxo = {
  tx_hash: string;
  output_index: number;
  address: string;
  amount: Array<{ unit: string; quantity: string }>;
  inline_datum?: string;
  data_hash?: string;
};

function toRaw(u: BfUtxo): RawUtxo {
  const lovelace = u.amount.find((a) => a.unit === "lovelace")?.quantity ?? "0";
  return {
    address: u.address,
    txHash: u.tx_hash,
    index: u.output_index,
    lovelace,
    assets: u.amount.filter((a) => a.unit !== "lovelace"),
    datum: u.inline_datum,
  };
}

function mergeById<T extends { id: string }>(current: T[], incoming: T[]): T[] {
  const map = new Map(current.map((item) => [item.id, item]));
  for (const item of incoming) map.set(item.id, item);
  return [...map.values()];
}

/** Pull UTxOs at marketplace scripts. Cron-only — page requests must not call this. */
export async function indexOnce(cfg: BlockfrostConfig): Promise<{ scanned: number; listings: number }> {
  const addresses = defaultWatchAddresses(cfg.extraAddresses);
  const catalog = getCatalog();
  const listings: Listing[] = [];
  const offers: Offer[] = [];
  const listingAt = new Map(catalog.listings.map((row) => [row.id, row.listedAt]));
  let scanned = 0;
  let complete = true;
  const deadline = Date.now() + INDEX_BUDGET_MS;

  for (const address of addresses) {
    if (Date.now() > deadline) {
      complete = false;
      break;
    }
    try {
      let page = 1;
      for (;;) {
        if (Date.now() > deadline) {
          complete = false;
          break;
        }
        const batch = await bf<BfUtxo[]>(
          cfg,
          `/addresses/${address}/utxos?count=100&page=${page}`,
        );
        if (batch.length === 0) break;
        for (const u of batch) {
          scanned += 1;
          const raw = toRaw(u);
          const venue = venueFromAddress(address, cfg.extraVenueMap);
          const adapter = venue ? adapters[venue] : adapters.aggro;
          const listing = adapter.decodeListing(raw);
          if (listing) {
            listings.push({
              ...listing,
              listedAt: listingAt.get(listing.id) ?? listing.listedAt ?? new Date().toISOString(),
            });
          }
          const offer = adapter.decodeOffer(raw);
          if (offer && offer.policyId) {
            offers.push(offer);
          }
        }
        if (batch.length < 100) break;
        page += 1;
      }
    } catch {
      complete = false;
    }
  }

  if (complete) {
    catalog.listings = listings;
    catalog.offers = offers;
  } else {
    catalog.listings = mergeById(catalog.listings, listings);
    catalog.offers = mergeById(catalog.offers, offers);
  }
  await saveChainSnapshot(catalog);
  return { scanned, listings: catalog.listings.length };
}
