import { resolveChain, type ChainId } from "@aggro/types";
import {
  beginCollectionResync,
  claimPolicySync,
  fetchChainRun,
  fetchCollection,
} from "./firebase.ts";
import { policyShard } from "./schedule.ts";
import type { IndexerJob } from "./jobs.ts";

export type CollectionResyncResult =
  | { ok: true; job: IndexerJob; idempotencyKey: string }
  | { ok: false; error: string; status: number };

/**
 * Validate and prepare a manual collection resync job for the queue.
 * Manual resync enqueues without `cronFlow`, so shared handlers skip
 * pipeline-owned index writes — see docs/deploy.md §5 (Manual collection resync).
 */
export async function prepareCollectionResync(
  policyId: string,
  chain?: ChainId,
): Promise<CollectionResyncResult> {
  const desk = resolveChain(chain);
  const local = policyId.trim().toLowerCase();
  const collection = await fetchCollection(local, desk);
  if (!collection) return { ok: false, error: "collection not found", status: 404 };
  if (collection.assetsComplete !== true) {
    return { ok: false, error: "collection sync is not complete", status: 409 };
  }
  if (collection.syncStatus === "queued" || collection.syncStatus === "processing") {
    return { ok: false, error: "collection sync already in progress", status: 409 };
  }
  const run = await fetchChainRun(desk);
  if (!run?.runId) return { ok: false, error: "chain indexer is not running", status: 503 };
  const shard = policyShard(local);
  const claimed = await claimPolicySync(desk, shard, local);
  if (!claimed) {
    return { ok: false, error: "another policy is syncing on this shard", status: 409 };
  }
  await beginCollectionResync(local, desk);
  const job: IndexerJob = {
    type: "sync-policy",
    chain: desk,
    runId: run.runId,
    policyId: local,
    shard,
    createdAfter: 0,
    forceRefresh: true,
    resyncMarket: true,
  };
  return { ok: true, job, idempotencyKey: `resync:${desk}:${local}:${Date.now()}` };
}
