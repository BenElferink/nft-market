import { venueFromAddress, type Listing, type Venue } from "@aggro/types";
import { loadIndexerEnv } from "./load-env.ts";
import { indexerConfig } from "./config.ts";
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
import { fetchKupoDatum, kupoConfig } from "./kupo.ts";
import {
  countCollectionBids,
  countDocs,
  deleteListings,
  fetchAssetMetas,
  fetchCollections,
  fetchListingDocs,
  fetchRecentListings,
  fetchRecentOffers,
  fetchRecentSales,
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
  action: "updated" | "deleted" | "unchanged" | "failed";
  beforeAda?: number;
  afterAda?: number;
  error?: string;
};

function parseArgs(): { dryRun: boolean; allVenueRows: boolean } {
  const dryRun = process.argv.includes("--dry-run");
  const allVenueRows = process.argv.includes("--all");
  return { dryRun, allVenueRows };
}

function suspectPrice(doc: ListingDoc): boolean {
  try {
    return BigInt(doc.priceLovelace) < SUSPECT_MAX_LOVELACE;
  } catch {
    return true;
  }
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

async function outputStillUnspent(
  bfCfg: BlockfrostConfig,
  address: string,
  txHash: string,
  outputIndex: number,
): Promise<boolean> {
  const row = await bf<{ address?: string } | null>(
    bfCfg,
    `/addresses/${address}/utxos/${txHash}/${outputIndex}`,
    null,
  );
  return Boolean(row?.address);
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
      const { fetchBlockfrostDatumCbor } = await import("./blockfrost.ts");
      datum = await fetchBlockfrostDatumCbor(bfCfg, utxo.data_hash);
    }
  }
  const withDatum: BfUtxo = {
    ...utxo,
    ...(datum ? { inline_datum: datum } : {}),
  };
  const venue = venueFromAddress(utxo.address);
  if (!venue) return null;
  return listingFromUtxo(withDatum, utxo.address).listing ?? null;
}

async function repairOne(
  doc: ListingDoc,
  bfCfg: BlockfrostConfig,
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
    const live = await outputStillUnspent(bfCfg, utxo.address, txHash, index);
    if (!live) {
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
    const previous = new Map([[doc.id, doc]]);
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
  const [listingCount, offerCount, collectionBidCount, listings, offers, sales, collections] =
    await Promise.all([
      countDocs("listings", chain),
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
      listingCount,
      offerCount,
      collectionBidCount,
    }),
    chain,
  );
}

async function main() {
  if (!firebaseConfigured()) throw new Error("Firebase admin env is not configured");
  const bfCfg = indexerConfig();
  if (!bfCfg) throw new Error("BLOCKFROST_PROJECT_ID_* is not configured");
  const { dryRun, allVenueRows } = parseArgs();
  const run = await fetchRun("cardano");
  const runId = run?.runId ?? `repair-${Date.now()}`;
  const targets = await loadRepairTargets(allVenueRows);
  const cache = new Map<string, string | null>();
  const results: RepairResult[] = [];

  console.log(
    JSON.stringify(
      {
        dryRun,
        runId,
        targets: targets.length,
        venues: REPAIR_VENUES,
        suspectOnly: !allVenueRows,
      },
      null,
      2,
    ),
  );

  await mapPool(targets, 6, async (doc) => {
    results.push(await repairOne(doc, bfCfg, runId, cache, dryRun));
  });

  const summary = {
    updated: results.filter((row) => row.action === "updated").length,
    deleted: results.filter((row) => row.action === "deleted").length,
    unchanged: results.filter((row) => row.action === "unchanged").length,
    failed: results.filter((row) => row.action === "failed").length,
  };

  if (!dryRun && (summary.updated > 0 || summary.deleted > 0)) {
    await refreshHome();
  }

  console.log(
    JSON.stringify(
      {
        summary,
        samples: {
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
