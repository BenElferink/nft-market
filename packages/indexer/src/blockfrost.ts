import { adapters, type RawUtxo } from "@aggro/adapters";
import { paymentKeyHashHex } from "@aggro/tx/scripts";
import { venueFromAddress, type Listing, type Offer, type Sale, type Venue } from "@aggro/types";
import type { IndexCursor } from "./db/index.ts";

export type BlockfrostConfig = {
  projectId: string;
  baseUrl: string;
  extraAddresses?: string[];
  extraVenueMap?: Partial<Record<Venue, string[]>>;
};

const BF_TIMEOUT_MS = 8_000;

type BfDatumCbor = { cbor?: string };

/** Datum CBOR by hash when Kupo has not indexed the body yet. */
export async function fetchBlockfrostDatumCbor(
  cfg: BlockfrostConfig,
  hash: string,
): Promise<string | null> {
  const body = await bf<BfDatumCbor | null>(cfg, `/scripts/datum/${hash}/cbor`, null);
  const cbor = body?.cbor?.trim();
  return cbor || null;
}

type BfPolicyAsset = { asset?: string; quantity?: string };

/** One page (100) of assets under a policy. Used only for a parked Kupo gap. */
export async function fetchBlockfrostPolicyAssets(
  cfg: BlockfrostConfig,
  policyId: string,
  page = 1,
): Promise<Array<{ unit: string; quantity: string }>> {
  const rows = await bf<BfPolicyAsset[]>(
    cfg,
    `/assets/policy/${policyId}?page=${page}&count=100&order=asc`,
    [],
  );
  const out: Array<{ unit: string; quantity: string }> = [];
  for (const row of rows) {
    const unit = row.asset?.trim().toLowerCase();
    if (!unit) continue;
    out.push({ unit, quantity: row.quantity ?? "1" });
  }
  return out;
}

export async function bf<T>(cfg: BlockfrostConfig, path: string, empty: T): Promise<T> {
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

export type BfAmount = { unit: string; quantity: string };

export type BfUtxo = {
  tx_hash: string;
  output_index: number;
  address: string;
  amount: BfAmount[];
  inline_datum?: string;
  data_hash?: string;
};

export type BfTxListed = {
  tx_hash: string;
  block_time?: number;
};

export type BfTxUtxos = {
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

export function listingFromUtxo(
  u: BfUtxo,
  address: string,
  extraVenueMap?: BlockfrostConfig["extraVenueMap"],
): { listing?: Listing; offer?: Offer } {
  const raw = toRaw(u);
  const venue = venueFromAddress(address, extraVenueMap);
  const adapter = venue ? adapters[venue] : adapters.aggro;
  return {
    listing: adapter.decodeListing(raw) ?? undefined,
    offer: adapter.decodeOffer(raw) ?? undefined,
  };
}

export function applyCachedMetadata(
  listing: Listing,
  previous: Listing | undefined,
  cached?: {
    name?: string;
    image?: string;
    files?: Listing["files"];
    description?: string;
    traits?: Listing["traits"];
    decimals?: number;
    quantity?: string;
  },
): Listing {
  const fromCache = cached?.image || cached?.files?.length ? cached : undefined;
  const fromPrev = previous?.image || previous?.files?.length ? previous : undefined;
  const meta = fromCache ?? fromPrev;
  const asset =
    cached?.decimals != null
      ? {
          ...listing.asset,
          decimals: cached.decimals,
        }
      : listing.asset;
  if (!meta && !previous) return { ...listing, asset };
  return {
    ...listing,
    asset,
    name:
      (cached?.name && cached.name !== listing.asset.assetName ? cached.name : undefined) ||
      (previous?.name && previous.name !== previous.asset.assetName ? previous.name : listing.name),
    image: listing.image || cached?.image || previous?.image || "",
    files: listing.files?.length ? listing.files : cached?.files?.length ? cached.files : previous?.files,
    description: listing.description || cached?.description || previous?.description,
    traits: listing.traits?.length ? listing.traits : cached?.traits?.length ? cached.traits : previous?.traits,
  };
}

function samePayment(left: string, right: string): boolean {
  if (!left || !right) return false;
  if (left === right) return true;
  try {
    return paymentKeyHashHex(left) === paymentKeyHashHex(right);
  } catch {
    return false;
  }
}

export function classifySpend(
  tx: BfTxUtxos,
  watch: Set<string>,
  listing: Listing,
): "sale" | "unlist" | "other" {
  const nft = listing.asset.unit;
  const nftOut = tx.outputs.find((output) => output.amount.some((row) => row.unit === nft));
  if (!nftOut) return "other";
  if (watch.has(nftOut.address)) return "other";
  if (listing.seller && listing.seller !== "unknown" && samePayment(nftOut.address, listing.seller)) {
    return "unlist";
  }
  return "sale";
}

export function saleFromListing(listing: Listing, txHash: string, soldAt: string): Sale {
  return {
    id: `sale:${txHash}:${listing.asset.unit}`,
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

export async function classifyVanished(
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

export async function scanUtxoPage(
  cfg: BlockfrostConfig,
  address: string,
  page: number,
): Promise<BfUtxo[]> {
  return bf<BfUtxo[]>(cfg, `/addresses/${address}/utxos?count=100&page=${page}`, []);
}

export type HistoricPageResult = {
  sales: Sale[];
  txs: number;
  complete: boolean;
  more: boolean;
};

export async function scanHistoricPage(
  cfg: BlockfrostConfig,
  address: string,
  watch: Set<string>,
  cursor: IndexCursor,
  txBudget: number,
): Promise<HistoricPageResult> {
  const state = cursor.addressTx[address] ?? { page: 1, lastHash: "" };
  if (state.done) return { sales: [], txs: 0, complete: true, more: false };
  const batch = await bf<BfTxListed[]>(
    cfg,
    `/addresses/${address}/transactions?count=100&page=${state.page}&order=asc`,
    [],
  );
  if (batch.length === 0) {
    cursor.addressTx[address] = { ...state, done: true };
    return { sales: [], txs: 0, complete: true, more: false };
  }
  const sales: Sale[] = [];
  let skip = Boolean(state.lastHash);
  let txs = 0;
  for (const row of batch) {
    if (txs >= txBudget) {
      cursor.addressTx[address] = { page: state.page, lastHash: state.lastHash };
      return { sales, txs, complete: false, more: true };
    }
    if (skip) {
      if (row.tx_hash === state.lastHash) skip = false;
      continue;
    }
    txs += 1;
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
  if (batch.length < 100) {
    cursor.addressTx[address] = {
      page: state.page,
      lastHash: batch.at(-1)?.tx_hash ?? state.lastHash,
      done: true,
    };
    return { sales, txs, complete: true, more: false };
  }
  if (skip) {
    return { sales, txs, complete: false, more: true };
  }
  cursor.addressTx[address] = { page: state.page + 1, lastHash: "" };
  return { sales, txs, complete: false, more: true };
}

export async function mapPool<T>(
  items: T[],
  concurrency: number,
  fn: (item: T) => Promise<void>,
): Promise<void> {
  let index = 0;
  const workers = Array.from({ length: Math.min(concurrency, items.length) }, async () => {
    for (;;) {
      const current = index;
      index += 1;
      if (current >= items.length) return;
      await fn(items[current]!);
    }
  });
  await Promise.all(workers);
}
