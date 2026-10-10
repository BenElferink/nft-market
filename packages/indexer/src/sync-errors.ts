import type { ChainId, IndexSyncFailure, SyncEntityType, SyncErrorReason, SyncPipeline } from "@aggro/types";
import type { SyncAssetMatchRef } from "./catalog-sync.ts";
import { policyShard } from "./schedule.ts";

export type { IndexSyncFailure, SyncEntityType, SyncErrorReason, SyncPipeline };

/** Gap-fill stops blocking window advance after this many attempts. */
export const SYNC_FAILURE_MAX_ATTEMPTS = 5;

/** Per chain-start tick cap for asset retry enqueue. */
export const CHAIN_RETRY_FAILURES_CAP = 24;

/** Per market-start tick cap for market retry enqueue. */
export const MARKET_RETRY_FAILURES_CAP = 16;

/** Parked policy windows stay retryable, but not on every filler tick. */
export const PARKED_GAP_RETRY_MS = 30 * 60_000;

export type SyncFailureWindow = {
  createdAfter: number;
  createdBefore: number;
};

export type RecordSyncFailureInput = {
  chain: ChainId;
  pipeline: SyncPipeline;
  entityType: SyncEntityType;
  entityKey: string;
  reason: SyncErrorReason;
  /** Ignored — derived from `reason` via `syncErrorHint`. */
  retryable?: boolean;
  message?: string;
  policyId?: string;
  venueAddress?: string;
  runId?: string;
  window?: SyncFailureWindow;
  resumePage?: number;
  pipelineHint?: string;
  matchRef?: SyncAssetMatchRef;
  matchRefs?: SyncAssetMatchRef[];
  spendTx?: string;
};

export function syncFailureDocId(
  chain: ChainId,
  pipeline: SyncPipeline,
  entityType: SyncEntityType,
  entityKey: string,
): string {
  const key = entityKey.trim().toLowerCase();
  return `${chain}_${pipeline}_${entityType}_${key}`;
}

export function syncErrorHint(reason: SyncErrorReason): { retryable: boolean; pipelineHint: string } {
  switch (reason) {
    case "kupo_request_failed":
      return {
        retryable: true,
        pipelineHint: "Transient Kupo/Demeter failure or rate limit — safe to retry.",
      };
    case "unknown_kupo_failure":
      return {
        retryable: true,
        pipelineHint: "Kupo failed before detail logging — retry; check Kupo if still failing.",
      };
    case "kupo_no_quantity":
      return {
        retryable: false,
        pipelineHint:
          "No unspent match and no stored quantity — asset may be fully spent/burned; verify catalog-sync spent indexing.",
      };
    case "persist_failed":
      return {
        retryable: true,
        pipelineHint: "Database write failed — retry; check Postgres if persistent.",
      };
    case "policy_window_fetch_failed":
      return {
        retryable: true,
        pipelineHint: "Kupo policy window fetch failed — retry on next sync-policy pass.",
      };
    case "policy_window_parked":
      return {
        retryable: true,
        pipelineHint:
          "Kupo timed out at the minimum slot window. Cursor stays put; gap-fill retries this span.",
      };
    case "decode_failed":
      return {
        retryable: true,
        pipelineHint: "Market decode failed — retry; check datum/plutus if persistent.",
      };
    case "datum_resolution_failed":
      return {
        retryable: true,
        pipelineHint: "Datum resolution failed — retry; check Kupo datum endpoint if persistent.",
      };
    case "activity_decode_failed":
      return {
        retryable: true,
        pipelineHint: "Activity spend decode failed — retry on next market pass.",
      };
    default:
      return { retryable: false, pipelineHint: "Review manually." };
  }
}

export function classifyUnknownError(error: unknown): SyncErrorReason {
  const message = error instanceof Error ? error.message : String(error);
  if (/429|rate.?limit/i.test(message)) return "kupo_request_failed";
  if (/postgres|database|permission/i.test(message)) return "persist_failed";
  return "unknown_kupo_failure";
}

export function classifySyncError(error: unknown): { reason: SyncErrorReason; retryable: boolean; message: string } {
  const message = error instanceof Error ? error.message : String(error);
  const reason = classifyUnknownError(error);
  const { retryable } = syncErrorHint(reason);
  return { reason, retryable, message };
}

export function mergeSyncFailureRecord(
  existing: IndexSyncFailure | null,
  input: RecordSyncFailureInput,
  now = Date.now(),
): IndexSyncFailure {
  const hintFromReason = syncErrorHint(input.reason);
  const retryable = hintFromReason.retryable;
  const hint = input.pipelineHint ?? hintFromReason.pipelineHint;
  const attempts = (existing?.attempts ?? 0) + 1;
  const matchRef = input.matchRef ?? existing?.matchRef;
  const matchRefs = input.matchRefs?.length ? input.matchRefs : existing?.matchRefs;
  const spendTx = input.spendTx ?? existing?.spendTx;
  return {
    id: syncFailureDocId(input.chain, input.pipeline, input.entityType, input.entityKey),
    chain: input.chain,
    pipeline: input.pipeline,
    entityType: input.entityType,
    entityKey: input.entityKey.trim().toLowerCase(),
    reason: input.reason,
    retryable,
    attempts,
    firstFailedAt: existing?.firstFailedAt ?? now,
    lastFailedAt: now,
    ...(input.message ? { message: input.message } : {}),
    ...(input.policyId
      ? { policyId: input.policyId.toLowerCase(), policyShard: policyShard(input.policyId) }
      : {}),
    ...(input.venueAddress ? { venueAddress: input.venueAddress } : {}),
    ...(input.runId ? { runId: input.runId } : {}),
    ...(input.window ? { window: input.window } : {}),
    ...(input.resumePage != null ? { resumePage: input.resumePage } : existing?.resumePage != null ? { resumePage: existing.resumePage } : {}),
    ...(matchRef ? { matchRef } : {}),
    ...(matchRefs?.length ? { matchRefs } : {}),
    ...(spendTx ? { spendTx } : {}),
    pipelineHint: hint,
  };
}

export function failureBlocksWindowAdvance(failure: IndexSyncFailure, maxAttempts = SYNC_FAILURE_MAX_ATTEMPTS): boolean {
  if (!failure.retryable) return false;
  if (failure.reason === "policy_window_parked") return true;
  if (failure.pipeline === "market") return true;
  return failure.attempts < maxAttempts;
}

export function parkedGapReady(failure: IndexSyncFailure, now = Date.now()): boolean {
  return failure.reason === "policy_window_parked" && now - failure.lastFailedAt >= PARKED_GAP_RETRY_MS;
}

export function listingEntityKey(match: { transaction_id: string; output_index: number }): string {
  return `${match.transaction_id}:${match.output_index}`;
}

export function saleEntityKey(match: { transaction_id: string; output_index: number }): string {
  return `${match.transaction_id}:${match.output_index}`;
}

export function activityTxEntityKey(txHash: string): string {
  return txHash.toLowerCase();
}

export function policyWindowEntityKey(policyId: string, createdAfter: number, createdBefore: number): string {
  return `${policyId.toLowerCase()}:${createdAfter}:${createdBefore}`;
}

/** Placeholder slot range for gap-fill sync-asset jobs outside an active window. */
export const RETRY_SYNC_ASSET_WINDOW: SyncFailureWindow = {
  createdAfter: 1,
  createdBefore: 2_000_000_000,
};
