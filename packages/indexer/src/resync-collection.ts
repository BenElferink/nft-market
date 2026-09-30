import { resolveChain, type ChainId } from "@aggro/types";
import {
  canTriggerManualResync,
  manualResyncIncludesChain,
} from "./catalog-sync.ts";
import {
  beginCollectionResync,
  beginMarketResync,
  claimPolicySync,
  fetchChainRun,
  fetchCollection,
  fetchMarketRun,
  persistRun,
  type IndexRun,
} from "./firebase.ts";
import { CHAIN_QUEUE_GENERATION, MARKET_QUEUE_GENERATION, policyShard } from "./schedule.ts";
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

async function ensureMarketRunForResync(chain: ChainId): Promise<string | null> {
  const current = await fetchMarketRun(chain);
  const bound = pipelineRunId(current, MARKET_QUEUE_GENERATION) ?? current?.runId;
  if (bound) return bound;
  const now = Date.now();
  const runId = `${chain}-resync-market-${now}`;
  await persistRun(
    {
      runId,
      chain,
      phase: "listings",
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
      queueGeneration: `${MARKET_QUEUE_GENERATION}:${runId}`,
    },
    "market",
  );
  return runId;
}

/**
 * Validate and prepare a manual collection resync job for the queue.
 * Manual resync enqueues without `cronFlow`, so shared handlers skip
 * pipeline-owned index writes — see docs/deploy.md §5 (Manual collection resync).
 *
 * Complete + locked → market-indexer only.
 * Complete + open → chain-indexer then market-indexer.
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

  if (manualResyncIncludesChain(collection)) {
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

  const marketRunId = await ensureMarketRunForResync(desk);
  if (!marketRunId) return { ok: false, error: "market indexer unavailable", status: 503 };
  await beginMarketResync(local, desk);
  const job: IndexerJob = {
    type: "sync-market-policy",
    chain: desk,
    runId: marketRunId,
    policyId: local,
  };
  return {
    ok: true,
    job,
    idempotencyKey: `resync-market:${desk}:${local}:${Date.now()}`,
  };
}
