import { createServer } from "node:http";
import {
  claimIndexerJob,
  completeIndexerJob,
  enqueueIndexerJob,
  failIndexerJob,
  renewIndexerJob,
  indexerTopic,
  parseIndexerJob,
  processIndexerJob,
  TOPICS,
  assertIndexerNetwork,
} from "@aggro/indexer";

const DEFAULT_CONCURRENCY: Record<string, number> = {
  [TOPICS.chainDiscover]: 1,
  [TOPICS.chainPolicy]: 2,
  [TOPICS.market]: 2,
  [TOPICS.chainAsset]: 4,
  [TOPICS.marketItem]: 4,
};

function selectedQueues(): string[] {
  const raw = process.env.INDEXER_QUEUES?.split(",").map((part) => part.trim()).filter(Boolean);
  if (raw && raw.length > 0) return raw;
  return Object.values(TOPICS);
}

function concurrencyFor(queue: string): number {
  const override = Number(process.env.INDEXER_CONCURRENCY ?? "");
  if (Number.isFinite(override) && override > 0) return override;
  return DEFAULT_CONCURRENCY[queue] ?? 2;
}

function sleep(ms: number): Promise<void> {
  return new Promise((resolve) => {
    setTimeout(resolve, ms);
  });
}

async function runQueue(queue: string, shouldStop: () => boolean): Promise<void> {
  while (!shouldStop()) {
    let claimed: Awaited<ReturnType<typeof claimIndexerJob>>;
    try {
      claimed = await claimIndexerJob(queue);
    } catch (error) {
      console.error(`[indexer/${queue}] claim failed`, error);
      await sleep(2_000);
      continue;
    }
    if (!claimed) {
      await sleep(500);
      continue;
    }
    const renew = setInterval(() => {
      void renewIndexerJob(claimed.id, queue).catch((error: unknown) => {
        console.error(`[indexer/${queue}] lease renew failed`, error);
      });
    }, 30_000);
    try {
      const job = parseIndexerJob(claimed.payload);
      if (!job) throw new Error(`[indexer/${queue}] invalid job payload`);
      const result = await processIndexerJob(job, async (next, opts) => {
        await enqueueIndexerJob(indexerTopic(next.type), next, opts);
      });
      console.info(`[indexer/${queue}]`, result);
      await completeIndexerJob(claimed.id);
    } catch (error) {
      console.error(`[indexer/${queue}]`, error);
      await failIndexerJob(claimed.id, error);
    } finally {
      clearInterval(renew);
    }
  }
}

function startHealthServer(): void {
  const port = Number(process.env.INDEXER_HEALTH_PORT ?? "8080");
  if (!Number.isFinite(port) || port <= 0) return;
  const server = createServer((req, res) => {
    if (req.url === "/healthz" || req.url === "/readyz") {
      res.writeHead(200, { "content-type": "text/plain" });
      res.end("ok");
      return;
    }
    res.writeHead(404);
    res.end();
  });
  server.listen(port, "0.0.0.0");
}

async function main(): Promise<void> {
  assertIndexerNetwork();
  startHealthServer();
  let stop = false;
  const requestStop = () => {
    stop = true;
  };
  process.on("SIGTERM", requestStop);
  process.on("SIGINT", requestStop);
  const queues = selectedQueues();
  console.info(`[indexer] queues=${queues.join(",")} `);
  await Promise.all(
    queues.flatMap((queue) =>
      Array.from({ length: concurrencyFor(queue) }, () => runQueue(queue, () => stop)),
    ),
  );
}

main().catch((error: unknown) => {
  console.error(error);
  process.exit(1);
});
