import { databaseConfigured, query, withTx } from "./pool.ts";

export const QUEUE_MAX_ATTEMPTS = 6;
export const QUEUE_RETRY_SECONDS = 30;

const VISIBILITY_SECONDS: Record<string, number> = {
  "chain-indexer-discover": 180,
  "chain-indexer-policy": 180,
  "market-indexer": 180,
  "chain-indexer-asset": 90,
  "market-indexer-item": 90,
};

export function queueVisibilitySeconds(queue: string): number {
  return VISIBILITY_SECONDS[queue] ?? 90;
}

export type ClaimedJob = {
  id: string;
  queue: string;
  payload: unknown;
  attempts: number;
};

export async function enqueueIndexerJob(
  queue: string,
  payload: unknown,
  opts?: { idempotencyKey?: string; delaySeconds?: number },
): Promise<void> {
  if (!databaseConfigured()) throw new Error("DATABASE_URL is not set");
  const delay = opts?.delaySeconds ?? 0;
  await query(
    `INSERT INTO indexer_jobs (queue, payload, idempotency_key, run_at, max_attempts)
     VALUES ($1, $2::jsonb, $3, now() + make_interval(secs => $4), $5)
     ON CONFLICT (idempotency_key) WHERE idempotency_key IS NOT NULL AND finished_at IS NULL
     DO NOTHING`,
    [queue, JSON.stringify(payload), opts?.idempotencyKey ?? null, delay, QUEUE_MAX_ATTEMPTS],
  );
}

export async function claimIndexerJob(queue: string): Promise<ClaimedJob | null> {
  if (!databaseConfigured()) return null;
  const visibility = queueVisibilitySeconds(queue);
  return withTx(async (client) => {
    const result = await client.query<{ id: string; queue: string; payload: unknown; attempts: number }>(
      `WITH picked AS (
         SELECT id FROM indexer_jobs
         WHERE queue = $1
           AND finished_at IS NULL
           AND run_at <= now()
           AND (locked_until IS NULL OR locked_until <= now())
           AND attempts < max_attempts
         ORDER BY run_at, id
         FOR UPDATE SKIP LOCKED
         LIMIT 1
       )
       UPDATE indexer_jobs AS job
       SET locked_until = now() + make_interval(secs => $2::int),
           attempts = job.attempts + 1
       FROM picked
       WHERE job.id = picked.id
       RETURNING job.id, job.queue, job.payload, job.attempts`,
      [queue, visibility],
    );
    const row = result.rows[0];
    if (!row) return null;
    return { id: row.id, queue: row.queue, payload: row.payload, attempts: row.attempts };
  });
}

export async function renewIndexerJob(id: string, queue: string): Promise<void> {
  const visibility = queueVisibilitySeconds(queue);
  await query(
    `UPDATE indexer_jobs
     SET locked_until = now() + make_interval(secs => $2::int)
     WHERE id = $1 AND finished_at IS NULL`,
    [id, visibility],
  );
}

export async function completeIndexerJob(id: string): Promise<void> {
  await query(
    `UPDATE indexer_jobs SET finished_at = now(), locked_until = NULL WHERE id = $1 AND finished_at IS NULL`,
    [id],
  );
}

export async function failIndexerJob(id: string, error: unknown): Promise<void> {
  const message = error instanceof Error ? error.message : String(error);
  await query(
    `UPDATE indexer_jobs SET
       locked_until = NULL,
       last_error = $2,
       run_at = now() + make_interval(secs => $3::int),
       finished_at = CASE WHEN attempts >= max_attempts THEN now() ELSE NULL END
     WHERE id = $1 AND finished_at IS NULL`,
    [id, message.slice(0, 2_000), QUEUE_RETRY_SECONDS],
  );
}
