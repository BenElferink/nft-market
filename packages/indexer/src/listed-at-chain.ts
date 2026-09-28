import { readAppNetwork, type NetworkId } from "@aggro/tx";
import type { Listing } from "@aggro/types";
import type { QueryDocumentSnapshot } from "firebase-admin/firestore";
import { bf, type BlockfrostConfig } from "./blockfrost.ts";
import {
  listedAtFromDoc,
  patchListingListedAtTimestamps,
  type ListingDoc,
  type TimestampBackfillStats,
} from "./firebase.ts";
import { fetchMatches, type KupoConfig } from "./kupo.ts";
import { slotToIso } from "./market-activity.ts";

const LISTINGS = "listings";

export function utxoKey(txHash: string, index: number): string {
  return `${txHash}#${index}`;
}

type BfTxTime = { block_time?: number };

export function listedAtForListing(
  listing: Pick<Listing, "utxo">,
  kupoIndex: Map<string, string>,
): string | undefined {
  return kupoIndex.get(utxoKey(listing.utxo.txHash, listing.utxo.index));
}

async function listedAtFromTx(
  bfCfg: BlockfrostConfig,
  txHash: string,
  cache: Map<string, string | undefined>,
): Promise<string | undefined> {
  if (cache.has(txHash)) return cache.get(txHash);
  const tx = await bf<BfTxTime | null>(bfCfg, `/txs/${txHash}`, null);
  const listedAt = tx?.block_time
    ? new Date(tx.block_time * 1000).toISOString()
    : undefined;
  cache.set(txHash, listedAt);
  return listedAt;
}

async function listedAtFromListing(
  listing: ListingDoc,
  kupo: KupoConfig,
  bfCfg: BlockfrostConfig,
  network: NetworkId,
  txCache: Map<string, string | undefined>,
  kupoCache: Map<string, string | undefined>,
): Promise<{ listedAt?: string; source?: "kupo" | "tx" }> {
  const key = utxoKey(listing.utxo.txHash, listing.utxo.index);
  if (kupoCache.has(key)) {
    const listedAt = kupoCache.get(key);
    return listedAt ? { listedAt, source: "kupo" } : {};
  }

  try {
    const page = await fetchMatches(kupo, listing.utxo.txHash, {});
    const match = page.matches.find((row) => row.output_index === listing.utxo.index);
    const listedAt = slotToIso(match?.created_at?.slot_no, network);
    kupoCache.set(key, listedAt);
    if (listedAt) return { listedAt, source: "kupo" };
  } catch {
    kupoCache.set(key, undefined);
  }

  const listedAt = await listedAtFromTx(bfCfg, listing.utxo.txHash, txCache);
  kupoCache.set(key, listedAt);
  return listedAt ? { listedAt, source: "tx" } : {};
}

async function mapResults<T, R>(
  items: T[],
  concurrency: number,
  fn: (item: T) => Promise<R>,
): Promise<R[]> {
  const results: R[] = new Array(items.length);
  let index = 0;
  const workers = Array.from({ length: Math.min(concurrency, items.length) }, async () => {
    for (;;) {
      const current = index;
      index += 1;
      if (current >= items.length) return;
      results[current] = await fn(items[current]!);
    }
  });
  await Promise.all(workers);
  return results;
}

async function firestore() {
  const { getFirestore } = await import("firebase-admin/firestore");
  const { cert, getApps, initializeApp } = await import("firebase-admin/app");
  if (!getApps().length) {
    initializeApp({
      credential: cert({
        projectId: process.env.FIREBASE_PROJECT_ID,
        clientEmail: process.env.FIREBASE_CLIENT_EMAIL,
        privateKey: (process.env.FIREBASE_PRIVATE_KEY ?? "").replace(/\\n/g, "\n"),
      }),
    });
  }
  return getFirestore();
}

export async function backfillListingListedAtFromChain(opts: {
  dryRun: boolean;
  kupo: KupoConfig;
  bfCfg: BlockfrostConfig;
  network?: NetworkId;
}): Promise<TimestampBackfillStats & { kupoHits: number; txFallback: number; unchanged: number }> {
  const db = await firestore();
  const stats = {
    scanned: 0,
    updated: 0,
    skipped: 0,
    kupoHits: 0,
    txFallback: 0,
    unchanged: 0,
  };

  const network = opts.network ?? readAppNetwork();
  const txCache = new Map<string, string | undefined>();
  const kupoCache = new Map<string, string | undefined>();
  const pending: Array<{ ref: QueryDocumentSnapshot["ref"]; listedAt: string; listedAtMs: number }> = [];

  async function flush(): Promise<void> {
    if (pending.length === 0) return;
    const patches = pending.splice(0, pending.length);
    stats.updated += patches.length;
    if (opts.dryRun) return;
    await patchListingListedAtTimestamps(patches);
  }

  const pageSize = 200;
  let cursor: QueryDocumentSnapshot | undefined;
  while (true) {
    let query = db.collection(LISTINGS).orderBy("__name__").limit(pageSize);
    if (cursor) query = query.startAfter(cursor);
    const snap = await query.get();
    if (snap.empty) break;

    const resolved = await mapResults(snap.docs, 6, async (doc) => {
      const data = doc.data() as ListingDoc;
      const { listedAt, source } = await listedAtFromListing(
        data,
        opts.kupo,
        opts.bfCfg,
        network,
        txCache,
        kupoCache,
      );
      return { doc, data, listedAt, source };
    });

    for (const row of resolved) {
      stats.scanned += 1;
      if (!row.listedAt) {
        stats.skipped += 1;
        continue;
      }
      if (row.source === "kupo") stats.kupoHits += 1;
      if (row.source === "tx") stats.txFallback += 1;
      const listedAtMs = Date.parse(row.listedAt);
      if (!Number.isFinite(listedAtMs)) {
        stats.skipped += 1;
        continue;
      }
      const current = listedAtFromDoc(row.data);
      if (current === row.listedAt && row.data.listedAtMs === listedAtMs) {
        stats.unchanged += 1;
        continue;
      }
      pending.push({ ref: row.doc.ref, listedAt: row.listedAt, listedAtMs });
    }

    if (pending.length >= 400) await flush();
    console.error(
      JSON.stringify({
        phase: "backfill-listed-at",
        scanned: stats.scanned,
        updated: stats.updated,
        kupoHits: stats.kupoHits,
        txFallback: stats.txFallback,
      }),
    );

    if (snap.size < pageSize) break;
    cursor = snap.docs[snap.docs.length - 1];
  }

  await flush();
  return stats;
}
