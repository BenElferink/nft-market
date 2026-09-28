import {
  CNFTIO_ADDRESSES,
  FLIPR_ADDRESSES,
  GENESISHOUSE_ADDRESSES,
  TOKHUN_ADDRESSES,
  venueFromAddress,
  type Listing,
  type Venue,
} from "@aggro/types";
import { readAppNetwork } from "@aggro/tx";
import { loadIndexerEnv } from "./load-env.ts";
import { indexerConfig } from "./config.ts";
import { slotToIso } from "./market-activity.ts";
import {
  applyCachedMetadata,
  bf,
  fetchBlockfrostDatumCbor,
  listingFromUtxo,
  mapPool,
  type BfAmount,
  type BfUtxo,
  type BlockfrostConfig,
} from "./blockfrost.ts";
import { applyAssetCache } from "./catalog-sync.ts";
import { buildHomeRollup } from "./home.ts";
import {
  fetchKupoDatum,
  fetchUnspentMatches,
  isRetryableKupoError,
  kupoConfig,
  matchesToUtxos,
  type KupoConfig,
} from "./kupo.ts";
import {
  countCollectionBids,
  countDocs,
  deleteListings,
  fetchAssetMetas,
  fetchCollections,
  fetchRecentListings,
  fetchRecentOffers,
  fetchRecentSales,
  fetchListingDocs,
  fetchRun,
  firebaseConfigured,
  listingDocFrom,
  listingFromDoc,
  persistHome,
  persistListings,
  type ListingDoc,
} from "./firebase.ts";
import { SHELL_LISTING_CAP, SHELL_SALE_CAP } from "./shell.ts";
import { resolveChain } from "@aggro/types";

loadIndexerEnv();

const REPAIR_VENUES: Venue[] = ["flipr", "cnftio", "genesishouse", "tokhun"];
const VENUE_ADDRESSES = [
  ...FLIPR_ADDRESSES,
  ...CNFTIO_ADDRESSES,
  ...GENESISHOUSE_ADDRESSES,
  ...TOKHUN_ADDRESSES,
] as const;
const SUSPECT_MAX_LOVELACE = 5_000_000n;

type BfOutput = {
  address: string;
  output_index: number;
  amount: BfAmount[];
  inline_datum?: string | null;
  data_hash?: string | null;
};

type BfTxUtxosFull = {
  inputs: BfUtxo[];
  outputs: BfOutput[];
};

type RepairResult = {
  id: string;
  venue: Venue;
  action: "updated" | "deleted" | "unchanged" | "failed" | "inserted";
  beforeAda?: number;
  afterAda?: number;
  error?: string;
};

function parseArgs(): { dryRun: boolean; allVenueRows: boolean; resyncOnly: boolean } {
  const dryRun = process.argv.includes("--dry-run");
  const allVenueRows = process.argv.includes("--all");
  const resyncOnly = !process.argv.includes("--repair-existing");
  return { dryRun, allVenueRows, resyncOnly };
}

function suspectPrice(doc: ListingDoc): boolean {
  try {
    return BigInt(doc.priceLovelace) < SUSPECT_MAX_LOVELACE;
  } catch {
    return true;
  }
}

function utxoKey(txHash: string, index: number): string {
  return `${txHash}#${index}`;
}

async function withKupoRetry<T>(fn: () => Promise<T>, attempts = 6): Promise<T> {
  let lastErr: unknown;
  for (let attempt = 0; attempt < attempts; attempt += 1) {
    try {
      return await fn();
    } catch (err) {
      lastErr = err;
      if (!isRetryableKupoError(err) || attempt + 1 >= attempts) throw err;
      await new Promise((resolve) => setTimeout(resolve, 2_000 * (attempt + 1)));
    }
  }
  throw lastErr instanceof Error ? lastErr : new Error("Kupo retry failed");
}

async function firestore() {
  const { initializeApp, cert, getApps } = await import("firebase-admin/app");
  const { getFirestore } = await import("firebase-admin/firestore");
  if (!getApps().length) {
    initializeApp({
      credential: cert({
        projectId: process.env.FIREBASE_PROJECT_ID!,
        clientEmail: process.env.FIREBASE_CLIENT_EMAIL!,
        privateKey: process.env.FIREBASE_PRIVATE_KEY!.replace(/\\n/g, "\n"),
      }),
    });
  }
  return getFirestore();
}

async function loadRepairTargets(allVenueRows: boolean): Promise<ListingDoc[]> {
  const db = await firestore();
  const out: ListingDoc[] = [];
  for (const venue of REPAIR_VENUES) {
    const snap = await db.collection("listings").where("venue", "==", venue).get();
    for (const doc of snap.docs) {
      const data = doc.data() as ListingDoc;
      if (allVenueRows || suspectPrice(data)) out.push(data);
    }
  }
  return out;
}

async function unspentKeysForAddress(kupo: KupoConfig, address: string): Promise<Set<string>> {
  const matches = await fetchUnspentMatches(kupo, address);
  return new Set(matches.map((match) => utxoKey(match.transaction_id, match.output_index)));
}

async function fetchListingUtxo(
  bfCfg: BlockfrostConfig,
  txHash: string,
  outputIndex: number,
): Promise<(BfUtxo & { address: string }) | null> {
  const utxos = await bf<BfTxUtxosFull | null>(bfCfg, `/txs/${txHash}/utxos`, null);
  if (!utxos) return null;
  const output = utxos.outputs.find((row) => row.output_index === outputIndex);
  if (!output) return null;
  return {
    tx_hash: txHash,
    output_index: outputIndex,
    address: output.address,
    amount: output.amount,
    inline_datum: output.inline_datum ?? undefined,
    data_hash: output.data_hash ?? undefined,
  };
}

async function decodeListingAtUtxo(
  bfCfg: BlockfrostConfig,
  utxo: BfUtxo & { address: string },
  cache: Map<string, string | null>,
): Promise<Listing | null> {
  const kupo = kupoConfig();
  let datum = utxo.inline_datum ?? null;
  if (!datum && utxo.data_hash) {
    if (kupo) {
      datum = await fetchKupoDatum(kupo, utxo.data_hash, cache, bfCfg);
    } else {
      datum = await fetchBlockfrostDatumCbor(bfCfg, utxo.data_hash);
    }
  }
  const withDatum: BfUtxo = {
    ...utxo,
    ...(datum ? { inline_datum: datum } : {}),
  };
  if (!venueFromAddress(utxo.address)) return null;
  return listingFromUtxo(withDatum, utxo.address).listing ?? null;
}

async function persistDecodedListings(
  listings: Listing[],
  runId: string,
  dryRun: boolean,
): Promise<number> {
  if (dryRun || listings.length === 0) return listings.length;
  const chain = "cardano" as const;
  const previous = await fetchListingDocs(listings.map((listing) => listing.id), chain);
  const metas = await fetchAssetMetas(listings.map((listing) => listing.asset.unit), chain);
  const docs = listings.map((listing) => {
    const prev = previous.get(listing.id);
    const cached = metas.get(listing.asset.unit.toLowerCase());
    const withMeta = applyAssetCache(listing, cached);
    const withTime = {
      ...withMeta,
      listedAt: prev?.listedAt ?? withMeta.listedAt,
    };
    const doc = listingDocFrom(withTime, runId, !cached?.complete);
    if (!doc.listedAt && prev?.listedAtMs) return { ...doc, listedAtMs: prev.listedAtMs };
    return doc;
  });
  await persistListings(docs);
  return docs.length;
}

async function resyncVenueListings(
  kupo: KupoConfig,
  bfCfg: BlockfrostConfig,
  runId: string,
  dryRun: boolean,
): Promise<RepairResult[]> {
  const results: RepairResult[] = [];
  const network = readAppNetwork(process.env.NEXT_PUBLIC_NETWORK);
  for (const address of VENUE_ADDRESSES) {
    const venue = venueFromAddress(address);
    if (!venue || !REPAIR_VENUES.includes(venue)) continue;
    const matches = await withKupoRetry(() => fetchUnspentMatches(kupo, address));
    const batchSize = 200;
    let decodedCount = 0;
    for (let offset = 0; offset < matches.length; offset += batchSize) {
      const slice = matches.slice(offset, offset + batchSize);
      const utxos = await withKupoRetry(() => matchesToUtxos(kupo, slice, bfCfg, 3));
      const listings: Listing[] = [];
      for (let i = 0; i < utxos.length; i += 1) {
        const utxo = utxos[i]!;
        const match = slice[i];
        const decoded = listingFromUtxo(utxo, address);
        const listedAt = slotToIso(match?.created_at?.slot_no, network);
        if (decoded.listing) {
          listings.push({
            ...decoded.listing,
            chain: "cardano",
            ...(listedAt ? { listedAt } : {}),
          });
        }
      }
      decodedCount += listings.length;
      if (!dryRun && listings.length) {
        await persistDecodedListings(listings, runId, false);
      }
      for (const listing of listings) {
        results.push({
          id: listing.id,
          venue: listing.venue,
          action: "inserted",
          afterAda: Number(listing.priceLovelace) / 1e6,
        });
      }
      console.log(
        JSON.stringify({
          phase: "resync",
          address: address.slice(0, 24),
          venue,
          progress: `${Math.min(offset + batchSize, matches.length)}/${matches.length}`,
          batchDecoded: listings.length,
        }),
      );
      await new Promise((resolve) => setTimeout(resolve, 500));
    }
    console.log(
      JSON.stringify({
        phase: "resync",
        address: address.slice(0, 24),
        venue,
        unspent: matches.length,
        decoded: decodedCount,
      }),
    );
  }
  return results;
}

async function repairOne(
  doc: ListingDoc,
  bfCfg: BlockfrostConfig,
  kupo: KupoConfig,
  unspentByAddress: Map<string, Set<string>>,
  runId: string,
  cache: Map<string, string | null>,
  dryRun: boolean,
): Promise<RepairResult> {
  const beforeAda = Number(doc.priceLovelace) / 1e6;
  const { txHash, index } = doc.utxo;
  try {
    const utxo = await fetchListingUtxo(bfCfg, txHash, index);
    if (!utxo) {
      if (!dryRun) await deleteListings([doc.id], doc.chain);
      return { id: doc.id, venue: doc.venue, action: "deleted", beforeAda, error: "output missing" };
    }
    let live = unspentByAddress.get(utxo.address);
    if (!live) {
      live = await unspentKeysForAddress(kupo, utxo.address);
      unspentByAddress.set(utxo.address, live);
    }
    if (!live.has(utxoKey(txHash, index))) {
      if (!dryRun) await deleteListings([doc.id], doc.chain);
      return { id: doc.id, venue: doc.venue, action: "deleted", beforeAda, error: "utxo spent" };
    }
    const decoded = await decodeListingAtUtxo(bfCfg, utxo, cache);
    if (!decoded) {
      if (!dryRun) await deleteListings([doc.id], doc.chain);
      return { id: doc.id, venue: doc.venue, action: "deleted", beforeAda, error: "no price in datum" };
    }
    const afterAda = Number(decoded.priceLovelace) / 1e6;
    if (decoded.priceLovelace === doc.priceLovelace && decoded.seller === doc.seller) {
      return { id: doc.id, venue: doc.venue, action: "unchanged", beforeAda, afterAda };
    }
    if (dryRun) {
      return { id: doc.id, venue: doc.venue, action: "updated", beforeAda, afterAda };
    }
    const metas = await fetchAssetMetas([decoded.asset.unit], doc.chain);
    const merged = applyAssetCache(
      applyCachedMetadata(decoded, listingFromDoc(doc), metas.get(decoded.asset.unit.toLowerCase())),
      metas.get(decoded.asset.unit.toLowerCase()),
    );
    const withTime: Listing = {
      ...merged,
      chain: doc.chain,
      listedAt: doc.listedAt ?? merged.listedAt,
    };
    await persistListings([
      listingDocFrom(
        withTime,
        runId,
        Boolean(doc.needsMeta) && !metas.get(decoded.asset.unit.toLowerCase())?.complete,
      ),
    ]);
    return { id: doc.id, venue: doc.venue, action: "updated", beforeAda, afterAda };
  } catch (err) {
    return {
      id: doc.id,
      venue: doc.venue,
      action: "failed",
      beforeAda,
      error: err instanceof Error ? err.message : String(err),
    };
  }
}

async function refreshHome(): Promise<void> {
  const chain = "cardano" as const;
  const [offerCount, collectionBidCount, listings, offers, sales, collections] =
    await Promise.all([
      countDocs("offers", chain),
      countCollectionBids(chain),
      fetchRecentListings(SHELL_LISTING_CAP, chain),
      fetchRecentOffers(SHELL_LISTING_CAP, chain),
      fetchRecentSales(SHELL_SALE_CAP, chain),
      fetchCollections(),
    ]);
  await persistHome(
    buildHomeRollup({
      listings,
      offers,
      sales,
      collections: collections.filter((row) => resolveChain(row.chain) === chain),
      offerCount,
      collectionBidCount,
    }),
    chain,
  );
}

async function main() {
  if (!firebaseConfigured()) throw new Error("Firebase admin env is not configured");
  const kupo = kupoConfig();
  if (!kupo) throw new Error("KUPO_URL is not configured");
  const bfCfg = indexerConfig();
  if (!bfCfg) throw new Error("BLOCKFROST_PROJECT_ID_* is not configured");
  const { dryRun, allVenueRows, resyncOnly } = parseArgs();
  const run = await fetchRun("cardano");
  const runId = run?.runId ?? `repair-${Date.now()}`;
  const cache = new Map<string, string | null>();
  const results: RepairResult[] = [];

  console.log(
    JSON.stringify(
      {
        dryRun,
        runId,
        mode: resyncOnly ? "resync" : "resync+repair-existing",
        venues: REPAIR_VENUES,
      },
      null,
      2,
    ),
  );

  results.push(...(await resyncVenueListings(kupo, bfCfg, runId, dryRun)));

  if (!resyncOnly) {
    const targets = await loadRepairTargets(allVenueRows);
    const unspentByAddress = new Map<string, Set<string>>();
    await mapPool(targets, 4, async (doc) => {
      results.push(
        await repairOne(doc, bfCfg, kupo, unspentByAddress, runId, cache, dryRun),
      );
    });
  }

  const summary = {
    inserted: results.filter((row) => row.action === "inserted").length,
    updated: results.filter((row) => row.action === "updated").length,
    deleted: results.filter((row) => row.action === "deleted").length,
    unchanged: results.filter((row) => row.action === "unchanged").length,
    failed: results.filter((row) => row.action === "failed").length,
  };

  if (!dryRun && (summary.inserted > 0 || summary.updated > 0 || summary.deleted > 0)) {
    await refreshHome();
  }

  console.log(
    JSON.stringify(
      {
        summary,
        samples: {
          inserted: results.filter((row) => row.action === "inserted").slice(0, 10),
          updated: results.filter((row) => row.action === "updated").slice(0, 10),
          deleted: results.filter((row) => row.action === "deleted").slice(0, 10),
          failed: results.filter((row) => row.action === "failed").slice(0, 10),
        },
      },
      null,
      2,
    ),
  );
}

main().catch((error) => {
  console.error(error);
  process.exit(1);
});
