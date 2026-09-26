import { adapters, type RawUtxo } from "@aggro/adapters";
import { defaultWatchAddresses, venueFromAddress, type Listing, type Offer, type Sale, type Venue } from "@aggro/types";
import { rewriteMediaUrl } from "@aggro/types";
import { synthesizeCollections } from "./collections.ts";
import {
  emptyIndexCursor,
  fetchIndexCursor,
  persistAssetRecords,
  persistIndexCursor,
  type AssetRecord,
  type IndexCursor,
} from "./firebase.ts";
import { metadataFromAsset, needsAssetMetadata, type BlockfrostAsset } from "./metadata.ts";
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
const META_CONCURRENCY = 8;

async function bf<T>(cfg: BlockfrostConfig, path: string, empty: T): Promise<T> {
  const res = await fetch(`${cfg.baseUrl}${path}`, {
    headers: { project_id: cfg.projectId },
    cache: "no-store",
    signal: AbortSignal.timeout(BF_TIMEOUT_MS),
  });
  if (res.status === 404) return empty;
  if (res.status === 429) throw new Error(`Blockfrost ${path} 429`);
  if (!res.ok) {
    throw new Error(`Blockfrost ${path} ${res.status}`);
  }
  return res.json() as Promise<T>;
}

type BfAmount = { unit: string; quantity: string };

type BfUtxo = {
  tx_hash: string;
  output_index: number;
  address: string;
  amount: BfAmount[];
  inline_datum?: string;
  data_hash?: string;
};

type BfTxListed = {
  tx_hash: string;
  block_time?: number;
};

type BfTxUtxos = {
  hash?: string;
  inputs: BfUtxo[];
  outputs: Array<{ address: string; amount: BfAmount[] }>;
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

function applyCachedMetadata(listing: Listing, previous: Listing | undefined, sale?: Sale): Listing {
  const cached = previous?.image || sale?.image ? previous ?? sale : undefined;
  if (!cached) return listing;
  return {
    ...listing,
    name: previous?.name && previous.name !== previous.asset.assetName ? previous.name : listing.name,
    image: listing.image || previous?.image || sale?.image || "",
    files: listing.files?.length ? listing.files : previous?.files,
    description: listing.description || previous?.description,
    traits: listing.traits?.length ? listing.traits : previous?.traits,
  };
}

async function mapPool<T>(
  items: T[],
  concurrency: number,
  fn: (item: T) => Promise<void>,
  stopped: () => boolean,
): Promise<void> {
  let index = 0;
  const workers = Array.from({ length: Math.min(concurrency, items.length) }, async () => {
    for (;;) {
      if (stopped()) return;
      const current = index;
      index += 1;
      if (current >= items.length) return;
      await fn(items[current]!);
    }
  });
  await Promise.all(workers);
}

function listingFromUtxo(
  u: BfUtxo,
  address: string,
  extraVenueMap: BlockfrostConfig["extraVenueMap"],
): { listing?: Listing; offer?: Offer } {
  const raw = toRaw(u);
  const venue = venueFromAddress(address, extraVenueMap);
  const adapter = venue ? adapters[venue] : adapters.aggro;
  return {
    listing: adapter.decodeListing(raw) ?? undefined,
    offer: adapter.decodeOffer(raw) ?? undefined,
  };
}

export type IndexOnceResult = {
  scanned: number;
  listings: number;
  offers: number;
  sales: number;
  metaFetched: number;
  historicTxs: number;
  complete: boolean;
};

/** Pull UTxOs at marketplace scripts. Cron-only — page requests must not call this. */
export async function indexOnce(cfg: BlockfrostConfig): Promise<IndexOnceResult> {
  const addresses = defaultWatchAddresses(cfg.extraAddresses);
  const watch = new Set(addresses);
  const catalog = getCatalog();
  const cursor = (await fetchIndexCursor()) ?? emptyIndexCursor();
  const previousListings = catalog.listings;
  const previousById = new Map(previousListings.map((row) => [row.id, row]));
  const previousByUnit = new Map(previousListings.map((row) => [row.asset.unit, row]));
  const saleByUnit = new Map((catalog.sales ?? []).map((row) => [row.asset.unit, row]));
  const listings: Listing[] = [];
  const offers: Offer[] = [];
  let scanned = 0;
  let complete = true;
  let metaFetched = 0;
  let historicTxs = 0;
  const deadline = Date.now() + INDEX_BUDGET_MS;
  const stopped = () => Date.now() > deadline;

  for (const address of addresses) {
    if (stopped()) {
      complete = false;
      break;
    }
    try {
      let page = 1;
      for (;;) {
        if (stopped()) {
          complete = false;
          break;
        }
        const batch = await bf<BfUtxo[]>(cfg, `/addresses/${address}/utxos?count=100&page=${page}`, []);
        if (batch.length === 0) break;
        for (const u of batch) {
          scanned += 1;
          const decoded = listingFromUtxo(u, address, cfg.extraVenueMap);
          if (decoded.listing) {
            const prev = previousById.get(decoded.listing.id) ?? previousByUnit.get(decoded.listing.asset.unit);
            listings.push({
              ...applyCachedMetadata(decoded.listing, prev, saleByUnit.get(decoded.listing.asset.unit)),
              listedAt: prev?.listedAt ?? decoded.listing.listedAt ?? new Date().toISOString(),
            });
          }
          if (decoded.offer?.policyId) offers.push(decoded.offer);
        }
        if (batch.length < 100) break;
        page += 1;
      }
    } catch {
      complete = false;
    }
  }

  const pendingMeta = listings.filter(
    (listing) => needsAssetMetadata(listing) && !cursor.metaUnits[listing.asset.unit],
  );
  await mapPool(
    pendingMeta,
    META_CONCURRENCY,
    async (listing) => {
      if (stopped()) return;
      try {
        const asset = await bf<BlockfrostAsset | Record<string, never>>(
          cfg,
          `/assets/${listing.asset.unit}`,
          {},
        );
        const meta = metadataFromAsset(asset);
        if (meta.name) listing.name = meta.name;
        if (meta.image) listing.image = rewriteMediaUrl(meta.image);
        if (meta.files?.length) listing.files = meta.files;
        if (meta.description) listing.description = meta.description;
        if (meta.traits?.length) listing.traits = meta.traits;
        cursor.metaUnits[listing.asset.unit] = true;
        metaFetched += 1;
      } catch {
        complete = false;
      }
    },
    stopped,
  );

  const newSales: Sale[] = [];
  if (!stopped()) {
    const liveIds = new Set(listings.map((row) => row.id));
    const vanished = complete ? previousListings.filter((row) => !liveIds.has(row.id)) : [];
    for (const listing of vanished) {
      if (stopped()) {
        complete = false;
        break;
      }
      try {
        const sale = await classifyVanished(cfg, listing, watch);
        historicTxs += 1;
        if (sale) newSales.push(sale);
      } catch {
        complete = false;
        break;
      }
    }
  }

  if (!stopped()) {
    try {
      const historic = await scanHistoricTxs(cfg, addresses, watch, cursor, stopped, () => {
        historicTxs += 1;
      });
      newSales.push(...historic.sales);
      if (!historic.complete) complete = false;
    } catch {
      complete = false;
    }
  } else {
    complete = false;
  }

  if (complete) {
    catalog.listings = listings;
    catalog.offers = offers;
  } else {
    catalog.listings = mergeById(catalog.listings, listings);
    catalog.offers = mergeById(catalog.offers, offers);
  }
  catalog.sales = mergeById(catalog.sales ?? [], newSales);
  catalog.collections = synthesizeCollections(catalog);
  catalog.listingCount = catalog.listings.length;
  catalog.offerCount = catalog.offers.length;

  await persistIndexCursor(cursor);
  await saveChainSnapshot(catalog);
  try {
    await persistAssetRecords(assetRecordsFromCatalog(catalog, previousByUnit));
  } catch (error) {
    console.error("[indexer] persistAssetRecords failed", error);
  }

  return {
    scanned,
    listings: catalog.listings.length,
    offers: catalog.offers.length,
    sales: catalog.sales.length,
    metaFetched,
    historicTxs,
    complete,
  };
}

function assetRecordsFromCatalog(
  catalog: ReturnType<typeof getCatalog>,
  previousByUnit: Map<string, Listing>,
): Map<string, AssetRecord> {
  const records = new Map<string, AssetRecord>();
  const offersByUnit = new Map<string, Offer[]>();
  for (const offer of catalog.offers) {
    if (offer.kind !== "asset" || !offer.assetName) continue;
    const unit = `${offer.policyId}${offer.assetName}`;
    const list = offersByUnit.get(unit) ?? [];
    list.push(offer);
    offersByUnit.set(unit, list);
  }
  const salesByUnit = new Map<string, Sale[]>();
  for (const sale of catalog.sales ?? []) {
    const list = salesByUnit.get(sale.asset.unit) ?? [];
    list.push(sale);
    salesByUnit.set(sale.asset.unit, list);
  }
  for (const listing of catalog.listings) {
    records.set(listing.asset.unit, {
      listing,
      offers: offersByUnit.get(listing.asset.unit) ?? [],
      sales: salesByUnit.get(listing.asset.unit) ?? [],
    });
  }
  for (const unit of previousByUnit.keys()) {
    if (records.has(unit)) continue;
    records.set(unit, {
      listing: null,
      offers: offersByUnit.get(unit) ?? [],
      sales: salesByUnit.get(unit) ?? [],
    });
  }
  for (const [unit, sales] of salesByUnit) {
    if (records.has(unit)) continue;
    records.set(unit, { listing: null, offers: offersByUnit.get(unit) ?? [], sales });
  }
  return records;
}

function classifySpend(
  tx: BfTxUtxos,
  watch: Set<string>,
  listing: Listing,
): "sale" | "unlist" | "other" {
  const nft = listing.asset.unit;
  const nftOut = tx.outputs.find((output) => output.amount.some((row) => row.unit === nft));
  if (!nftOut) return "other";
  if (watch.has(nftOut.address)) return "other";
  if (listing.seller && listing.seller !== "unknown" && nftOut.address === listing.seller) {
    return "unlist";
  }
  const paid = tx.outputs.some((output) => {
    if (watch.has(output.address) || output.address === nftOut.address) return false;
    const ada = BigInt(output.amount.find((row) => row.unit === "lovelace")?.quantity ?? "0");
    return ada >= 1_000_000n;
  });
  return paid ? "sale" : "unlist";
}

function saleFromListing(listing: Listing, txHash: string, soldAt: string): Sale {
  return {
    id: `sale:${txHash}`,
    venue: listing.venue,
    chain: listing.chain,
    asset: listing.asset,
    name: listing.name,
    image: listing.image,
    priceLovelace: listing.priceLovelace,
    soldAt,
    collectionPolicyId: listing.collectionPolicyId,
  };
}

async function classifyVanished(
  cfg: BlockfrostConfig,
  listing: Listing,
  watch: Set<string>,
): Promise<Sale | null> {
  const txs = await bf<BfTxListed[]>(
    cfg,
    `/assets/${listing.asset.unit}/transactions?count=20&order=desc`,
    [],
  );
  for (const row of txs) {
    if (row.tx_hash === listing.utxo.txHash) continue;
    const utxos = await bf<BfTxUtxos | null>(cfg, `/txs/${row.tx_hash}/utxos`, null);
    if (!utxos) continue;
    const spent = utxos.inputs.some(
      (input) => input.tx_hash === listing.utxo.txHash && input.output_index === listing.utxo.index,
    );
    if (!spent) continue;
    if (classifySpend(utxos, watch, listing) !== "sale") return null;
    const soldAt = row.block_time
      ? new Date(row.block_time * 1000).toISOString()
      : new Date().toISOString();
    return saleFromListing(listing, row.tx_hash, soldAt);
  }
  return null;
}

async function scanHistoricTxs(
  cfg: BlockfrostConfig,
  addresses: string[],
  watch: Set<string>,
  cursor: IndexCursor,
  stopped: () => boolean,
  onTx: () => void,
): Promise<{ sales: Sale[]; complete: boolean }> {
  const sales: Sale[] = [];
  let complete = true;
  for (const address of addresses) {
    if (stopped()) {
      complete = false;
      break;
    }
    const state = cursor.addressTx[address] ?? { page: 1, lastHash: "" };
    if (state.done) continue;
    try {
      const batch = await bf<BfTxListed[]>(
        cfg,
        `/addresses/${address}/transactions?count=100&page=${state.page}&order=asc`,
        [],
      );
      if (batch.length === 0) {
        cursor.addressTx[address] = { ...state, done: true };
        continue;
      }
      let skip = Boolean(state.lastHash);
      for (const row of batch) {
        if (stopped()) {
          complete = false;
          break;
        }
        if (skip) {
          if (row.tx_hash === state.lastHash) skip = false;
          continue;
        }
        onTx();
        const utxos = await bf<BfTxUtxos | null>(cfg, `/txs/${row.tx_hash}/utxos`, null);
        cursor.addressTx[address] = { page: state.page, lastHash: row.tx_hash };
        if (!utxos) continue;
        for (const input of utxos.inputs) {
          if (!watch.has(input.address)) continue;
          const decoded = listingFromUtxo(input, input.address, cfg.extraVenueMap);
          if (!decoded.listing) continue;
          if (classifySpend(utxos, watch, decoded.listing) !== "sale") continue;
          const soldAt = row.block_time
            ? new Date(row.block_time * 1000).toISOString()
            : new Date().toISOString();
          sales.push(saleFromListing(decoded.listing, row.tx_hash, soldAt));
        }
      }
      if (stopped()) {
        complete = false;
        break;
      }
      if (batch.length < 100) {
        cursor.addressTx[address] = { page: state.page, lastHash: batch.at(-1)?.tx_hash ?? state.lastHash, done: true };
      } else if (!skip) {
        cursor.addressTx[address] = { page: state.page + 1, lastHash: "" };
        complete = false;
      }
    } catch {
      complete = false;
      break;
    }
  }
  return { sales, complete };
}
