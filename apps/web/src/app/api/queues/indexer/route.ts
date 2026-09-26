import { handleCallback } from "@vercel/queue";
import { send } from "@vercel/queue";
import { INDEXER_TOPIC, parseIndexerJob, processIndexerJob, type IndexerJob } from "@aggro/indexer";

export const runtime = "nodejs";
export const maxDuration = 60;

export const POST = handleCallback(
  async (payload: unknown) => {
    const job = parseIndexerJob(payload);
    if (!job) {
      console.warn("[queues/indexer] ignored payload", payload);
      return;
    }
    const result = await processIndexerJob(job, async (next, opts) => {
      await send<IndexerJob>(INDEXER_TOPIC, next, { idempotencyKey: opts?.idempotencyKey });
    });
    console.info("[queues/indexer]", result);
  },
  { visibilityTimeoutSeconds: 90 },
);
