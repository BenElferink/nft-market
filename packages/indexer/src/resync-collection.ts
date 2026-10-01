import { resolveChain, type ChainId } from "@aggro/types";
import { canTriggerManualResync } from "./catalog-sync.ts";
import {
  beginCollectionResync,
  claimPolicySync,
  fetchChainRun,
  fetchCollection,
  persistRun,
  type IndexRun,
} from "./firebase.ts";
import { CHAIN_QUEUE_GENERATION, policyShard } from "./schedule.ts";
import type { IndexerJob } from "./jobs.ts";

export type CollectionResyncResult =
  | { ok: true; job: IndexerJob; idempotencyKey: string }
  | { ok: false; error: string; status: number };

function pipelineRunId(run: IndexRun | null, generation: string): string | undefined {
  const value = run?.queueGeneration;
  const prefix = `${generation}:`;
  if (value?.startsWith(prefix)) {
    const id = value.slice(prefix.length);
    if (id) return id;
  }
  return run?.runId;
}

/** Bind or create a chain run so on-demand resync jobs are accepted by sync-policy. */
async function ensureChainRunForResync(chain: ChainId): Promise<string | null> {
  const current = await fetchChainRun(chain);
  const bound = pipelineRunId(current, CHAIN_QUEUE_GENERATION);
  if (bound) return bound;
  const now = Date.now();
  const runId = `${chain}-resync-${now}`;
  await persistRun(
    {
      runId,
      chain,
      phase: "catalog",
      catalogPending: 0,
      listingPending: 0,
      salesPending: 0,
      scanned: 0,
      listings: current?.listings ?? 0,
      offers: current?.offers ?? 0,
      sales: current?.sales ?? 0,
      assets: 0,
      startedAt: now,
      updatedAt: now,
      queueGeneration: `${CHAIN_QUEUE_GENERATION}:${runId}`,
    },
    "chain",
  );
  return runId;
}

/**
 * Validate and prepare a manual collection resync job for the queue.
 * Manual resync enqueues without `cronFlow`, so shared handlers skip
 * pipeline-owned index writes — see docs/deploy.md §5 (Manual collection resync).
 *
 * Marks the collection incomplete, clears policy sync failures, and enqueues chain policy sync
 * with `resyncMarket` so catalog completion hands off to per-policy market replay.
 */
export async function prepareCollectionResync(
  policyId: string,
  chain?: ChainId,
): Promise<CollectionResyncResult> {
  const desk = resolveChain(chain);
  const local = policyId.trim().toLowerCase();
  const collection = await fetchCollection(local, desk);
  if (!collection) return { ok: false, error: "collection not found", status: 404 };
  if (!canTriggerManualResync(collection)) {
    if (collection.assetsComplete !== true) {
      return { ok: false, error: "collection sync is not complete", status: 409 };
    }
    return { ok: false, error: "collection sync already in progress", status: 409 };
  }

  const runId = await ensureChainRunForResync(desk);
  if (!runId) return { ok: false, error: "chain indexer unavailable", status: 503 };
  const shard = policyShard(local);
  const claimed = await claimPolicySync(desk, shard, local, Date.now(), true);
  if (!claimed) {
    return { ok: false, error: "could not claim policy shard", status: 409 };
  }
  await beginCollectionResync(local, desk);
  const job: IndexerJob = {
    type: "sync-policy",
    chain: desk,
    runId,
    policyId: local,
    shard,
    createdAfter: 0,
    forceRefresh: true,
    resyncMarket: true,
  };
  return { ok: true, job, idempotencyKey: `resync:${desk}:${local}:${Date.now()}` };
}
