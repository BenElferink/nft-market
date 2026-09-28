import { handleCallback, send } from "@vercel/queue";
import {
  MESSAGE_RETENTION_SECONDS,
  indexerHalted,
  indexerTopic,
  parseIndexerJob,
  processIndexerJob,
  type IndexerJob,
} from "@aggro/indexer";

export function consumeIndexer(label: string) {
  return handleCallback(
    async (payload: unknown) => {
      if (indexerHalted()) {
        console.info(`[queues/${label}] halted`);
        return;
      }
      const job = parseIndexerJob(payload);
      if (!job) {
        console.warn(`[queues/${label}] ignored payload`, payload);
        return;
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
    { visibilityTimeoutSeconds: 90 },
  );
}
