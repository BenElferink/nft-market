import { handleCallback, send } from "@vercel/queue";
import {
  MESSAGE_RETENTION_SECONDS,
  indexerTopic,
  parseIndexerJob,
  processIndexerJob,
  type IndexerJob,
} from "@aggro/indexer";

export function consumeIndexer(label: string, visibilityTimeoutSeconds = 90) {
  return handleCallback(
    async (payload: unknown) => {
      const job = parseIndexerJob(payload);
      if (!job) {
        console.error(`[queues/${label}] invalid payload`, payload);
        throw new Error(`[queues/${label}] invalid indexer job payload`);
      }
      const result = await processIndexerJob(job, async (next, opts) => {
        await send<IndexerJob>(indexerTopic(next.type), next, {
          idempotencyKey: opts?.idempotencyKey,
          retentionSeconds: MESSAGE_RETENTION_SECONDS,
          delaySeconds: opts?.delaySeconds,
        });
      });
      console.info(`[queues/${label}]`, result);
    },
    { visibilityTimeoutSeconds },
  );
}
