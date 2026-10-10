import type { ChainId, IndexSyncFailure, SyncEntityType, SyncPipeline } from "@aggro/types";
import { resolveChain } from "@aggro/types";
import {
  failureBlocksWindowAdvance,
  mergeSyncFailureRecord,
  parkedGapReady,
  SYNC_FAILURE_MAX_ATTEMPTS,
  syncFailureDocId,
  type RecordSyncFailureInput,
} from "../sync-errors.ts";
import { policyShard, type PolicyShard } from "../schedule.ts";
import { asNumber, databaseConfigured, query, withTx, type SqlClient } from "./pool.ts";
import { jsonClone, syncFailureFromBody } from "./types.ts";

export type FetchRetryableFailuresOpts = {
  entityType?: SyncEntityType;
  policyShard?: PolicyShard;
  policyShards?: PolicyShard[];
  venueAddresses?: string[];
  resumeFirst?: boolean;
  cursor?: string;
  maxAttempts?: number;
};

export type SyncFailureShardAudit = {
  total: number;
  missingPolicyShard: number;
  missingPolicyId: number;
  samples: Array<{ id: string; policyId?: string }>;
};

type FailureRow = { id: string; body: Record<string, unknown> };

function rowToFailure(row: FailureRow): IndexSyncFailure | null {
  return syncFailureFromBody(row.id, row.body);
}

async function writeFailure(failure: IndexSyncFailure, client?: SqlClient): Promise<void> {
  const body = jsonClone(failure);
  await query(
    `INSERT INTO index_sync_failures (
       id, chain, pipeline, entity_type, entity_key, reason, retryable, attempts,
       first_failed_at, last_failed_at, policy_id, policy_shard, venue_address, body
     ) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14::jsonb)
     ON CONFLICT (id) DO UPDATE SET
       chain = EXCLUDED.chain,
       pipeline = EXCLUDED.pipeline,
       entity_type = EXCLUDED.entity_type,
       entity_key = EXCLUDED.entity_key,
       reason = EXCLUDED.reason,
       retryable = EXCLUDED.retryable,
       attempts = EXCLUDED.attempts,
       first_failed_at = EXCLUDED.first_failed_at,
       last_failed_at = EXCLUDED.last_failed_at,
       policy_id = EXCLUDED.policy_id,
       policy_shard = EXCLUDED.policy_shard,
       venue_address = EXCLUDED.venue_address,
       body = EXCLUDED.body`,
    [
      failure.id,
      failure.chain,
      failure.pipeline,
      failure.entityType,
      failure.entityKey,
      failure.reason,
      failure.retryable,
      failure.attempts,
      failure.firstFailedAt,
      failure.lastFailedAt,
      failure.policyId ?? null,
      failure.policyShard ?? null,
      failure.venueAddress ?? null,
      JSON.stringify(body),
    ],
    client,
  );
}

async function refreshPolicySyncFailureCounter(policyId: string, chain?: ChainId): Promise<void> {
  const count = await countRetryableFailuresForPolicy(policyId, chain);
  const desk = resolveChain(chain);
  const local = policyId.toLowerCase();
  const now = Date.now();
  if (count > 0) {
    await query(
      `UPDATE collections SET
         catalog_retryable_errors = $3,
         assets_complete = false,
         updated_at = $4,
         body = jsonb_set(
           jsonb_set(body, '{catalogRetryableErrors}', to_jsonb($3::int), true),
           '{assetsComplete}', 'false'::jsonb, true
         )
       WHERE chain = $1 AND policy_id = $2`,
      [desk, local, count, now],
    );
    return;
  }
  await query(
    `UPDATE collections SET
       catalog_retryable_errors = NULL,
       catalog_gap_parked = NULL,
       updated_at = $3,
       body = (body - 'catalogRetryableErrors') - 'catalogGapParked'
     WHERE chain = $1 AND policy_id = $2`,
    [desk, local, now],
  );
}

export async function recordSyncFailure(input: RecordSyncFailureInput): Promise<void> {
  if (!databaseConfigured()) return;
  const id = syncFailureDocId(input.chain, input.pipeline, input.entityType, input.entityKey);
  await withTx(async (client) => {
    const existing = await client.query<FailureRow>(
      `SELECT id, body FROM index_sync_failures WHERE id = $1 FOR UPDATE`,
      [id],
    );
    const previous = existing.rows[0] ? rowToFailure(existing.rows[0]) : null;
    const next = mergeSyncFailureRecord(previous, input);
    await writeFailure(next, client);
  });
  if (input.pipeline === "chain" && input.policyId && (input.entityType === "asset" || input.entityType === "policy_window")) {
    await refreshPolicySyncFailureCounter(input.policyId, input.chain);
  }
}

export async function resolveSyncFailure(
  chain: ChainId,
  pipeline: SyncPipeline,
  entityType: SyncEntityType,
  entityKey: string,
  policyId?: string,
): Promise<void> {
  if (!databaseConfigured()) return;
  const id = syncFailureDocId(chain, pipeline, entityType, entityKey);
  const removed = await query(`DELETE FROM index_sync_failures WHERE id = $1`, [id]);
  if ((removed.rowCount ?? 0) === 0) return;
  if (pipeline === "chain" && policyId && (entityType === "asset" || entityType === "policy_window")) {
    await refreshPolicySyncFailureCounter(policyId, chain);
  }
}

export async function fetchRetryableFailures(
  chain: ChainId,
  pipeline: SyncPipeline,
  limit: number,
  opts: FetchRetryableFailuresOpts = {},
): Promise<IndexSyncFailure[]> {
  if (!databaseConfigured() || limit <= 0) return [];
  const maxAttempts = opts.maxAttempts ?? SYNC_FAILURE_MAX_ATTEMPTS;
  const params: unknown[] = [chain, pipeline, Math.max(limit * 4, limit)];
  let sql = `SELECT id, body FROM index_sync_failures
    WHERE chain = $1 AND pipeline = $2 AND retryable = true`;
  if (opts.entityType) {
    params.push(opts.entityType);
    sql += ` AND entity_type = $${params.length}`;
  }
  if (opts.policyShard != null) {
    params.push(opts.policyShard);
    sql += ` AND policy_shard = $${params.length}`;
  }
  if (opts.cursor) {
    const cursor = await query<FailureRow>(`SELECT id, body FROM index_sync_failures WHERE id = $1`, [opts.cursor]);
    const cursorRow = cursor.rows[0] ? rowToFailure(cursor.rows[0]) : null;
    if (cursorRow) {
      params.push(cursorRow.lastFailedAt, cursorRow.id);
      sql += ` AND (last_failed_at, id) > ($${params.length - 1}::bigint, $${params.length})`;
    }
  }
  sql += ` ORDER BY last_failed_at ASC, id ASC LIMIT $3`;
  const snap = await query<FailureRow>(sql, params);
  const venueSet = opts.venueAddresses?.length ? new Set(opts.venueAddresses) : null;
  const shardFilter = opts.policyShards?.length ? new Set<number>(opts.policyShards) : null;
  const rows: IndexSyncFailure[] = [];
  const deferred: IndexSyncFailure[] = [];
  for (const doc of snap.rows) {
    const row = rowToFailure(doc);
    if (!row?.retryable) continue;
    if (row.reason === "policy_window_parked") {
      if (!parkedGapReady(row)) continue;
    } else if (row.pipeline !== "market" && row.attempts >= maxAttempts) continue;
    if (shardFilter && row.policyId && !shardFilter.has(policyShard(row.policyId))) continue;
    if (venueSet) {
      if (row.venueAddress && venueSet.has(row.venueAddress)) rows.push(row);
      else if (opts.resumeFirst) deferred.push(row);
      else if (!row.venueAddress) rows.push(row);
      continue;
    }
    rows.push(row);
  }
  if (venueSet && opts.resumeFirst && rows.length < limit) {
    rows.push(...deferred.slice(0, limit - rows.length));
  }
  if (opts.policyShard != null && rows.length < limit) {
    const legacy = await fetchRetryableFailures(chain, pipeline, limit - rows.length, {
      entityType: opts.entityType,
      policyShards: [opts.policyShard],
      venueAddresses: opts.venueAddresses,
      resumeFirst: opts.resumeFirst,
      cursor: opts.cursor,
      maxAttempts: opts.maxAttempts,
    });
    const seen = new Set(rows.map((row) => row.id));
    for (const row of legacy) {
      if (!seen.has(row.id)) rows.push(row);
    }
  }
  return rows.slice(0, limit);
}

export async function auditSyncFailurePolicyShards(chain: ChainId): Promise<SyncFailureShardAudit> {
  const empty: SyncFailureShardAudit = { total: 0, missingPolicyShard: 0, missingPolicyId: 0, samples: [] };
  if (!databaseConfigured()) return empty;
  const snap = await query<FailureRow>(`SELECT id, body FROM index_sync_failures WHERE chain = $1`, [chain]);
  const audit: SyncFailureShardAudit = { ...empty, total: snap.rows.length };
  for (const doc of snap.rows) {
    const data = doc.body;
    if (typeof data.policyShard === "number") continue;
    if (typeof data.policyId !== "string") {
      audit.missingPolicyId += 1;
      continue;
    }
    audit.missingPolicyShard += 1;
    if (audit.samples.length < 10) audit.samples.push({ id: doc.id, policyId: data.policyId });
  }
  return audit;
}

export async function backfillSyncFailurePolicyShards(
  chain: ChainId,
  apply = false,
): Promise<{ updated: number; audit: SyncFailureShardAudit }> {
  const audit = await auditSyncFailurePolicyShards(chain);
  if (!apply || audit.missingPolicyShard === 0 || !databaseConfigured()) return { updated: 0, audit };
  const snap = await query<FailureRow>(`SELECT id, body FROM index_sync_failures WHERE chain = $1`, [chain]);
  let updated = 0;
  for (const doc of snap.rows) {
    const data = doc.body;
    if (typeof data.policyShard === "number" || typeof data.policyId !== "string") continue;
    const shard = policyShard(data.policyId);
    const body = { ...data, policyShard: shard };
    await query(
      `UPDATE index_sync_failures SET policy_shard = $2, body = $3::jsonb WHERE id = $1`,
      [doc.id, shard, JSON.stringify(body)],
    );
    updated += 1;
  }
  return { updated, audit };
}

export async function fetchSyncFailuresByKeys(
  chain: ChainId,
  pipeline: SyncPipeline,
  entityType: SyncEntityType,
  entityKeys: string[],
): Promise<Map<string, IndexSyncFailure>> {
  const out = new Map<string, IndexSyncFailure>();
  if (!databaseConfigured() || entityKeys.length === 0) return out;
  const ids = [...new Set(entityKeys.map((key) => syncFailureDocId(chain, pipeline, entityType, key)))];
  const snap = await query<FailureRow>(
    `SELECT id, body FROM index_sync_failures WHERE id = ANY($1::text[])`,
    [ids],
  );
  for (const doc of snap.rows) {
    const row = rowToFailure(doc);
    if (row) out.set(row.entityKey, row);
  }
  return out;
}

export async function countSyncFailuresByReason(
  chain: ChainId,
): Promise<{ chain: Record<string, number>; market: Record<string, number>; retryableTotal: number }> {
  const empty = { chain: {}, market: {}, retryableTotal: 0 };
  if (!databaseConfigured()) return empty;
  const snap = await query<FailureRow>(`SELECT id, body FROM index_sync_failures WHERE chain = $1`, [chain]);
  const chainCounts: Record<string, number> = {};
  const marketCounts: Record<string, number> = {};
  let retryableTotal = 0;
  for (const doc of snap.rows) {
    const row = rowToFailure(doc);
    if (!row || !failureBlocksWindowAdvance(row)) continue;
    retryableTotal += 1;
    const bucket = row.pipeline === "market" ? marketCounts : chainCounts;
    bucket[row.reason] = (bucket[row.reason] ?? 0) + 1;
  }
  return { chain: chainCounts, market: marketCounts, retryableTotal };
}

export async function countRetryableFailuresForPolicy(policyId: string, chain?: ChainId): Promise<number> {
  if (!databaseConfigured()) return 0;
  const desk = resolveChain(chain);
  const snap = await query<FailureRow>(
    `SELECT id, body FROM index_sync_failures
     WHERE chain = $1 AND pipeline = 'chain' AND entity_type = 'asset' AND policy_id = $2 AND retryable = true`,
    [desk, policyId.toLowerCase()],
  );
  let count = 0;
  for (const doc of snap.rows) {
    const row = rowToFailure(doc);
    if (row && failureBlocksWindowAdvance(row)) count += 1;
  }
  return count;
}

export async function clearSyncFailuresForPolicy(policyId: string, chain?: ChainId): Promise<void> {
  if (!databaseConfigured()) return;
  const desk = resolveChain(chain);
  const local = policyId.toLowerCase();
  await query(
    `DELETE FROM index_sync_failures WHERE chain = $1 AND policy_id = $2 AND pipeline = 'chain'`,
    [desk, local],
  );
  await refreshPolicySyncFailureCounter(local, desk);
}

export async function countBlockingMarketWindowFailures(
  chain: ChainId,
  venueAddress: string,
  window: { createdAfter: number; createdBefore: number },
  maxAttempts = SYNC_FAILURE_MAX_ATTEMPTS,
): Promise<number> {
  if (!databaseConfigured()) return 0;
  const snap = await query<FailureRow>(
    `SELECT id, body FROM index_sync_failures
     WHERE chain = $1 AND pipeline = 'market' AND venue_address = $2 AND retryable = true`,
    [chain, venueAddress],
  );
  let count = 0;
  for (const doc of snap.rows) {
    const row = rowToFailure(doc);
    if (!row || !failureBlocksWindowAdvance(row, maxAttempts)) continue;
    if (row.window?.createdAfter === window.createdAfter && row.window?.createdBefore === window.createdBefore) {
      count += 1;
    }
  }
  return count;
}

export async function countFailureRows(chain?: ChainId): Promise<number> {
  if (!databaseConfigured()) return 0;
  const result = chain
    ? await query<{ count: string }>(`SELECT count(*)::text AS count FROM index_sync_failures WHERE chain = $1`, [chain])
    : await query<{ count: string }>(`SELECT count(*)::text AS count FROM index_sync_failures`);
  return asNumber(result.rows[0]?.count);
}
