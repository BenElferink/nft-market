import { appendFileSync, mkdirSync, readFileSync, unlinkSync, writeFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";
import {
  assetKindFromQuantity,
  CIP67_LABEL,
  cip67Label,
  countCatalogNfts,
  resolveChain,
  tokenDecimalsOrDefault,
} from "@aggro/types";
import { indexerConfig } from "./config.ts";
import { loadIndexerEnv } from "./load-env.ts";
import {
  findCip68ReferenceMatch,
  findMatchForUnit,
  metadataFromKupoDatum,
} from "./catalog-sync.ts";
import {
  fetchAssetsByPolicy,
  fetchCollection,
  fetchCollectionsWithIndexedAssets,
  firebaseConfigured,
  persistAssetMeta,
  refreshStoredCollectionCounts,
  type AssetMetaDoc,
} from "./firebase.ts";
import { fetchKoiosMetadata } from "./koios.ts";
import {
  fetchMatches,
  kupoAssetKey,
  kupoConfig,
  maxQuantityFromMatches,
  resolveMatchDatum,
  type KupoMatch,
} from "./kupo.ts";
import { preferMetadata } from "./tx-metadata.ts";
import type { AssetMetadata } from "./metadata.ts";
import type { BlockfrostConfig } from "./blockfrost.ts";

loadIndexerEnv();

const CONCURRENCY = 6;
const PASS2_CONCURRENCY = Math.max(1, Number(process.env.PASS2_CONCURRENCY) || 2);
const PASS2_INTER_BATCH_MS = Math.max(0, Number(process.env.PASS2_INTER_BATCH_MS) || 250);
const GAPS_CONCURRENCY = 12;
const ASSET_LIMIT = 10_000;
const repoRoot = resolve(dirname(fileURLToPath(import.meta.url)), "../../..");
const CHECKPOINT_PATH = resolve(repoRoot, ".monitor/backfill-assets.json");
const LOG_PATH = resolve(repoRoot, ".monitor/backfill-assets.log");
const ERRORS_PATH = resolve(repoRoot, ".monitor/backfill-assets-errors.jsonl");
const UPDATED_PATH = resolve(repoRoot, ".monitor/backfill-assets-updated.jsonl");
const PASS1_SUMMARY_PATH = resolve(repoRoot, ".monitor/backfill-pass1-summary.json");
const PASS2_PROGRESS_PATH = resolve(repoRoot, ".monitor/backfill-pass2-progress.json");
const PASS2_ERRORS_PATH = resolve(repoRoot, ".monitor/backfill-pass2-errors.jsonl");
const PASS2_SKIPPED_PATH = resolve(repoRoot, ".monitor/backfill-pass2-skipped.jsonl");
const PASS2_SUMMARY_PATH = resolve(repoRoot, ".monitor/backfill-pass2-summary.json");

export type AssetPass2Status = "complete" | "error" | "skipped";

export type PolicyPass2Progress = {
  policyIndex: number;
  status: "pending" | "in_progress" | "complete";
  assetsTotal: number;
  complete: string[];
  error: string[];
  skipped: string[];
};

export type Pass2Progress = {
  startedAt: number;
  updatedAt: number;
  policiesTotal: number;
  policiesComplete: number;
  stats: BackfillStats;
  collections: Record<string, PolicyPass2Progress>;
};

export type BackfillUnitLogEntry = {
  unit: string;
  policyId: string;
  at: number;
  pass: "full" | "gaps";
};

type Checkpoint = {
  completedPolicies: string[];
  startedAt: number;
  updatedAt: number;
  stats: BackfillStats;
};

type BackfillStats = {
  checked: number;
  updated: number;
  decimalsPatched: number;
  nftCountsUpdated: number;
  skipped: number;
  alreadyDone: number;
  policiesSkipped: number;
  errors: number;
};

type BackfillAssetResult = {
  unit: string;
  skipped?: boolean;
  alreadyDone?: boolean;
  error?: boolean;
  updated?: boolean;
  decimalsPatched?: boolean;
  quantity?: string;
  skipReason?: Pass2SkipReason;
  errorReason?: Pass2ErrorReason;
  errorMessage?: string;
};

export type Pass2ErrorReason =
  | "kupo_request_failed"
  | "kupo_no_quantity"
  | "persist_failed"
  | "unknown_kupo_failure";

export type Pass2SkipReason = "non_backfillable_unit";

export type Pass2AssetLogEntry = {
  unit: string;
  policyId: string;
  at: number;
  reason: Pass2ErrorReason | Pass2SkipReason;
  message?: string;
  retryable?: boolean;
  pipelineHint?: string;
  quantity?: string | null;
  decimals?: number | null;
  assetKind?: string;
};

export type Pass2Summary = {
  finalizedAt: number;
  progressPath: string;
  errorsLog: string;
  skippedLog: string;
  policiesTotal: number;
  totals: { complete: number; error: number; skipped: number };
  errorsByReason: Record<string, number>;
  skippedByReason: Record<string, number>;
  retryableErrorCount: number;
  policies: Record<
    string,
    {
      policyIndex: number;
      complete: number;
      error: number;
      skipped: number;
      errorsByReason: Record<string, number>;
      skippedByReason: Record<string, number>;
    }
  >;
};

export type GapsCheckContext = {
  gapsOnly: boolean;
  retryUnits?: ReadonlySet<string>;
  updatedUnits?: ReadonlySet<string>;
  errorPolicies?: ReadonlySet<string>;
  /** True once errors/updated unit logs exist (enables targeted pass 3+ retries). */
  unitHistory?: boolean;
};

export type BackfillOptions = {
  apply?: boolean;
  policyId?: string;
  resume?: boolean;
  gapsOnly?: boolean;
  fresh?: boolean;
  /** Pass 2: retry only the 242 pass-1 error policies with per-asset progress tracking. */
  errorPoliciesOnly?: boolean;
  /** Re-verify every asset in policies that had Kupo errors in pass 1. Default on for gaps-only. */
  retryErrorPolicies?: boolean;
};

export function backfillableUnit(unit: string): boolean {
  return unit.length > 56 && unit.slice(56).length > 0;
}

export function assetNeedsStructuralBackfill(
  doc: Pick<AssetMetaDoc, "quantity" | "decimals">,
): boolean {
  if (doc.quantity == null || doc.quantity === "") return true;
  const kind = assetKindFromQuantity(doc.quantity);
  if (kind === "token") return doc.decimals == null;
  return doc.decimals != null;
}

export function assetNeedsBackfill(
  doc: Pick<AssetMetaDoc, "unit" | "quantity" | "decimals" | "policyId">,
  ctx?: GapsCheckContext,
): boolean {
  const unit = doc.unit.toLowerCase();
  if (!backfillableUnit(unit)) return false;
  if (ctx?.retryUnits?.has(unit)) return true;
  if (!ctx?.gapsOnly) return true;
  return assetNeedsStructuralBackfill(doc);
}

export function readUnitsFromJsonl(path: string): Set<string> {
  try {
    const lines = readFileSync(path, "utf8").trim().split("\n").filter(Boolean);
    return new Set(
      lines.map((line) => (JSON.parse(line) as BackfillUnitLogEntry).unit.toLowerCase()),
    );
  } catch {
    return new Set();
  }
}

export function readErrorUnits(): Set<string> {
  return readUnitsFromJsonl(ERRORS_PATH);
}

export function readUpdatedUnits(): Set<string> {
  return readUnitsFromJsonl(UPDATED_PATH);
}

function appendUnitLog(
  path: string,
  unit: string,
  policyId: string,
  pass: BackfillUnitLogEntry["pass"],
): void {
  mkdirSync(dirname(path), { recursive: true });
  const entry: BackfillUnitLogEntry = {
    unit: unit.toLowerCase(),
    policyId: policyId.toLowerCase(),
    at: Date.now(),
    pass,
  };
  appendFileSync(path, `${JSON.stringify(entry)}\n`);
}

export function appendErrorUnit(
  unit: string,
  policyId: string,
  pass: BackfillUnitLogEntry["pass"],
): void {
  appendUnitLog(ERRORS_PATH, unit, policyId, pass);
}

export function appendUpdatedUnit(
  unit: string,
  policyId: string,
  pass: BackfillUnitLogEntry["pass"],
): void {
  appendUnitLog(UPDATED_PATH, unit, policyId, pass);
}

export function parseErrorPoliciesFromLog(logContent: string): Set<string> {
  const policies = new Set<string>();
  for (const line of logContent.split("\n")) {
    if (!line.trim()) continue;
    try {
      const row = JSON.parse(line) as { policyId?: string; errors?: number };
      if (row.policyId && typeof row.errors === "number" && row.errors > 0) {
        policies.add(row.policyId.toLowerCase());
      }
    } catch {
      // ignore non-json log lines
    }
  }
  return policies;
}

function clearRunArtifacts(): void {
  for (const path of [CHECKPOINT_PATH, LOG_PATH]) {
    try {
      unlinkSync(path);
    } catch {
      // missing files are fine
    }
  }
}

function unitHistoryAvailable(): boolean {
  return readErrorUnits().size > 0 || readUpdatedUnits().size > 0;
}

export function loadPass1ErrorPoliciesFromSummary(summary: {
  errorPolicies?: string[];
}): string[] {
  return [...new Set((summary.errorPolicies ?? []).map((id) => id.toLowerCase()))].sort();
}

export function loadPass1ErrorPolicies(): string[] {
  try {
    const summary = JSON.parse(readFileSync(PASS1_SUMMARY_PATH, "utf8")) as {
      errorPolicies?: string[];
    };
    return loadPass1ErrorPoliciesFromSummary(summary);
  } catch {
    throw new Error(`Missing pass 1 summary at ${PASS1_SUMMARY_PATH}`);
  }
}

export function loadErrorPolicies(retryErrorPolicies: boolean): Set<string> {
  if (!retryErrorPolicies) return new Set();
  try {
    const fromLog = parseErrorPoliciesFromLog(readFileSync(LOG_PATH, "utf8"));
    if (fromLog.size > 0) return fromLog;
  } catch {
    // pass 1 log missing after --fresh
  }
  return new Set(loadPass1ErrorPolicies());
}

export function classifyPass2AssetResult(row: BackfillAssetResult): AssetPass2Status {
  if (row.error || row.errorReason === "kupo_no_quantity") return "error";
  if (row.skipped && !row.alreadyDone) return "skipped";
  return "complete";
}

export function pass2PipelineHint(
  reason: Pass2ErrorReason | Pass2SkipReason,
): { retryable: boolean; pipelineHint: string } {
  switch (reason) {
    case "kupo_request_failed":
      return {
        retryable: true,
        pipelineHint: "Transient Kupo/Demeter failure or rate limit — safe to retry pass 3.",
      };
    case "unknown_kupo_failure":
      return {
        retryable: true,
        pipelineHint:
          "Kupo failed before detail logging was enabled — retry pass 3; check Kupo if still failing.",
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
        pipelineHint: "Firestore write failed — retry pass 3; check Firebase quotas/rules if persistent.",
      };
    case "non_backfillable_unit":
      return {
        retryable: false,
        pipelineHint:
          "Policy-only unit (no asset name) — not a catalog NFT/token row; no backfill needed.",
      };
    default:
      return { retryable: false, pipelineHint: "Review manually." };
  }
}

function appendPass2Jsonl(path: string, entry: Pass2AssetLogEntry): void {
  mkdirSync(dirname(path), { recursive: true });
  appendFileSync(path, `${JSON.stringify(entry)}\n`);
}

export function appendPass2ErrorLog(
  row: BackfillAssetResult,
  policyId: string,
  doc?: Pick<AssetMetaDoc, "quantity" | "decimals">,
): void {
  const reason: Pass2ErrorReason = row.errorReason ?? "unknown_kupo_failure";
  const { retryable, pipelineHint } = pass2PipelineHint(reason);
  appendPass2Jsonl(PASS2_ERRORS_PATH, {
    unit: row.unit.toLowerCase(),
    policyId: policyId.toLowerCase(),
    at: Date.now(),
    reason,
    message: row.errorMessage,
    retryable,
    pipelineHint,
    quantity: doc?.quantity ?? row.quantity ?? null,
    decimals: doc?.decimals ?? null,
    assetKind: doc?.quantity ? assetKindFromQuantity(doc.quantity) : undefined,
  });
}

export function appendPass2SkippedLog(
  row: BackfillAssetResult,
  policyId: string,
  doc?: Pick<AssetMetaDoc, "quantity" | "decimals">,
): void {
  const reason: Pass2SkipReason = row.skipReason ?? "non_backfillable_unit";
  const { retryable, pipelineHint } = pass2PipelineHint(reason);
  appendPass2Jsonl(PASS2_SKIPPED_PATH, {
    unit: row.unit.toLowerCase(),
    policyId: policyId.toLowerCase(),
    at: Date.now(),
    reason,
    retryable,
    pipelineHint,
    quantity: doc?.quantity ?? null,
    decimals: doc?.decimals ?? null,
  });
}

export function readPass2LoggedUnits(path: string): Set<string> {
  try {
    const lines = readFileSync(path, "utf8").trim().split("\n").filter(Boolean);
    return new Set(
      lines.map((line) => (JSON.parse(line) as Pass2AssetLogEntry).unit.toLowerCase()),
    );
  } catch {
    return new Set();
  }
}

export function backfillPass2DetailFromProgress(progress: Pass2Progress): number {
  const loggedErrors = readPass2LoggedUnits(PASS2_ERRORS_PATH);
  const loggedSkipped = readPass2LoggedUnits(PASS2_SKIPPED_PATH);
  let added = 0;
  for (const [policyId, row] of Object.entries(progress.collections)) {
    for (const unit of row.error) {
      if (loggedErrors.has(unit.toLowerCase())) continue;
      appendPass2ErrorLog(
        {
          unit,
          error: true,
          errorReason: "unknown_kupo_failure",
          errorMessage: "Error recorded in pass 2 progress before detail logging was enabled",
        },
        policyId,
      );
      added += 1;
    }
    for (const unit of row.skipped) {
      if (loggedSkipped.has(unit.toLowerCase())) continue;
      appendPass2SkippedLog({ unit, skipped: true, skipReason: "non_backfillable_unit" }, policyId);
      added += 1;
    }
  }
  return added;
}

export function buildPass2Summary(progress: Pass2Progress): Pass2Summary {
  const errorsByReason: Record<string, number> = {};
  const skippedByReason: Record<string, number> = {};
  let retryableErrorCount = 0;
  let totalComplete = 0;
  let totalError = 0;
  let totalSkipped = 0;
  const policies: Pass2Summary["policies"] = {};

  for (const line of readPass2LogLines(PASS2_ERRORS_PATH)) {
    errorsByReason[line.reason] = (errorsByReason[line.reason] ?? 0) + 1;
    if (line.retryable) retryableErrorCount += 1;
  }
  for (const line of readPass2LogLines(PASS2_SKIPPED_PATH)) {
    skippedByReason[line.reason] = (skippedByReason[line.reason] ?? 0) + 1;
  }

  for (const [policyId, row] of Object.entries(progress.collections)) {
    totalComplete += row.complete.length;
    totalError += row.error.length;
    totalSkipped += row.skipped.length;
    const policyErrors: Record<string, number> = {};
    const policySkipped: Record<string, number> = {};
    for (const line of readPass2LogLines(PASS2_ERRORS_PATH)) {
      if (line.policyId !== policyId) continue;
      policyErrors[line.reason] = (policyErrors[line.reason] ?? 0) + 1;
    }
    for (const line of readPass2LogLines(PASS2_SKIPPED_PATH)) {
      if (line.policyId !== policyId) continue;
      policySkipped[line.reason] = (policySkipped[line.reason] ?? 0) + 1;
    }
    policies[policyId] = {
      policyIndex: row.policyIndex,
      complete: row.complete.length,
      error: row.error.length,
      skipped: row.skipped.length,
      errorsByReason: policyErrors,
      skippedByReason: policySkipped,
    };
  }

  return {
    finalizedAt: Date.now(),
    progressPath: PASS2_PROGRESS_PATH,
    errorsLog: PASS2_ERRORS_PATH,
    skippedLog: PASS2_SKIPPED_PATH,
    policiesTotal: progress.policiesTotal,
    totals: { complete: totalComplete, error: totalError, skipped: totalSkipped },
    errorsByReason,
    skippedByReason,
    retryableErrorCount,
    policies,
  };
}

function readPass2LogLines(path: string): Pass2AssetLogEntry[] {
  try {
    return readFileSync(path, "utf8")
      .trim()
      .split("\n")
      .filter(Boolean)
      .map((line) => JSON.parse(line) as Pass2AssetLogEntry);
  } catch {
    return [];
  }
}

export function finalizePass2Logs(progress: Pass2Progress): Pass2Summary {
  backfillPass2DetailFromProgress(progress);
  const summary = buildPass2Summary(progress);
  mkdirSync(dirname(PASS2_SUMMARY_PATH), { recursive: true });
  writeFileSync(PASS2_SUMMARY_PATH, `${JSON.stringify(summary, null, 2)}\n`, "utf8");
  return summary;
}

/** Units to retry in pass 3: logged errors marked retryable, plus progress errors without logs. */
export function loadPass2RetryUnits(progress: Pass2Progress): Set<string> {
  const units = new Set<string>();
  for (const line of readPass2LogLines(PASS2_ERRORS_PATH)) {
    if (line.retryable !== false) units.add(line.unit.toLowerCase());
  }
  const logged = readPass2LoggedUnits(PASS2_ERRORS_PATH);
  for (const row of Object.values(progress.collections)) {
    for (const unit of row.error) {
      if (!logged.has(unit.toLowerCase())) units.add(unit.toLowerCase());
    }
  }
  return units;
}

export function backfillableAssets(assets: AssetMetaDoc[]): AssetMetaDoc[] {
  return assets.filter((doc) => backfillableUnit(doc.unit.toLowerCase()));
}

function readPass2Progress(): Pass2Progress | null {
  try {
    const parsed = JSON.parse(readFileSync(PASS2_PROGRESS_PATH, "utf8")) as Pass2Progress;
    if (!parsed.collections || typeof parsed.policiesTotal !== "number") return null;
    return parsed;
  } catch {
    return null;
  }
}

function writePass2Progress(progress: Pass2Progress): void {
  mkdirSync(dirname(PASS2_PROGRESS_PATH), { recursive: true });
  progress.updatedAt = Date.now();
  writeFileSync(PASS2_PROGRESS_PATH, `${JSON.stringify(progress, null, 2)}\n`, "utf8");
}

function initPass2Progress(policyIds: string[]): Pass2Progress {
  const collections: Record<string, PolicyPass2Progress> = {};
  for (let i = 0; i < policyIds.length; i += 1) {
    const policyId = policyIds[i]!;
    collections[policyId] = {
      policyIndex: i + 1,
      status: "pending",
      assetsTotal: 0,
      complete: [],
      error: [],
      skipped: [],
    };
  }
  return {
    startedAt: Date.now(),
    updatedAt: Date.now(),
    policiesTotal: policyIds.length,
    policiesComplete: 0,
    stats: emptyStats(),
    collections,
  };
}

function clearPass2Progress(): void {
  for (const path of [PASS2_PROGRESS_PATH, PASS2_ERRORS_PATH, PASS2_SKIPPED_PATH, PASS2_SUMMARY_PATH]) {
    try {
      unlinkSync(path);
    } catch {
      // missing is fine
    }
  }
}

function archivePass1Summary(errorPolicies: Set<string>): void {
  try {
    const checkpoint = readCheckpoint();
    mkdirSync(dirname(PASS1_SUMMARY_PATH), { recursive: true });
    writeFileSync(
      PASS1_SUMMARY_PATH,
      `${JSON.stringify(
        {
          archivedAt: Date.now(),
          errorPolicyCount: errorPolicies.size,
          errorPolicies: [...errorPolicies].sort(),
          errorUnitCount: readErrorUnits().size,
          updatedUnitCount: readUpdatedUnits().size,
          errorUnitsPath: ERRORS_PATH,
          updatedUnitsPath: UPDATED_PATH,
          checkpoint,
        },
        null,
        2,
      )}\n`,
    );
  } catch {
    // optional audit artifact
  }
}

function prepareGapsOnlyFreshRun(retryErrorPolicies: boolean): {
  retryUnits: Set<string>;
  updatedUnits: Set<string>;
  errorPolicies: Set<string>;
  unitHistory: boolean;
} {
  const retryUnits = readErrorUnits();
  const updatedUnits = readUpdatedUnits();
  const unitHistory = retryUnits.size > 0 || updatedUnits.size > 0;
  const fromLog = loadErrorPolicies(true);
  const errorPolicies = retryErrorPolicies ? fromLog : new Set<string>();
  archivePass1Summary(fromLog);
  clearRunArtifacts();
  return { retryUnits, updatedUnits, errorPolicies, unitHistory };
}

export function filterGapAssets(
  assets: AssetMetaDoc[],
  ctx: GapsCheckContext,
): AssetMetaDoc[] {
  return assets.filter((doc) => assetNeedsBackfill(doc, ctx));
}

export function shouldProcessAssetInGapsPass(
  doc: AssetMetaDoc,
  policyId: string,
  ctx: GapsCheckContext,
): boolean {
  const unit = doc.unit.toLowerCase();
  if (!backfillableUnit(unit)) return false;
  if (assetNeedsStructuralBackfill(doc)) return true;
  if (ctx.retryUnits?.has(unit)) return true;

  const inErrorPolicy = ctx.errorPolicies?.has(policyId.toLowerCase()) ?? false;
  if (!inErrorPolicy) return false;

  // Pass 1 had no unit logs — re-verify every asset in error policies once.
  if (!ctx.unitHistory) return true;

  // Pass 3+: skip assets we already persisted; retry only logged failures.
  if (ctx.updatedUnits?.has(unit)) return false;
  return ctx.retryUnits?.has(unit) ?? false;
}

/** Gap assets everywhere; targeted Kupo for error-policy units once unit logs exist. */
export function assetsToProcess(
  assets: AssetMetaDoc[],
  policyId: string,
  ctx: GapsCheckContext,
): AssetMetaDoc[] {
  if (!ctx.gapsOnly) return assets;
  if (ctx.errorPolicies?.has(policyId.toLowerCase())) {
    return assets.filter((doc) => shouldProcessAssetInGapsPass(doc, policyId, ctx));
  }
  return filterGapAssets(assets, ctx);
}

export function projectedCatalogNftCount(assets: AssetMetaDoc[]): number {
  return countCatalogNfts(
    assets.flatMap((doc) => {
      const unit = doc.unit.toLowerCase();
      const assetName = doc.assetName ?? unit.slice(56);
      if (!doc.quantity) return [];
      return [{ assetName, quantity: doc.quantity }];
    }),
  );
}

/** NFT/burned with stray decimals can be fixed from Firestore fields alone. */
export function canStripDecimalsLocally(
  doc: Pick<AssetMetaDoc, "unit" | "quantity" | "decimals">,
): boolean {
  if (!backfillableUnit(doc.unit.toLowerCase())) return false;
  if (doc.quantity == null || doc.quantity === "") return false;
  if (doc.decimals == null) return false;
  return assetKindFromQuantity(doc.quantity) !== "token";
}

export function policyCanSkipGapsOnly(
  assets: AssetMetaDoc[],
  policyId: string,
  ctx: GapsCheckContext,
  collection: { nftCount?: number } | null | undefined,
): boolean {
  if (ctx.errorPolicies?.has(policyId.toLowerCase())) return false;
  for (const doc of assets) {
    const unit = doc.unit.toLowerCase();
    if (assetNeedsStructuralBackfill(doc) || ctx.retryUnits?.has(unit)) return false;
  }
  const projected = countCatalogNfts(
    assets.flatMap((doc) => {
      const unit = doc.unit.toLowerCase();
      const assetName = doc.assetName ?? unit.slice(56);
      if (!doc.quantity) return [];
      return [{ assetName, quantity: doc.quantity }];
    }),
  );
  const before = collection?.nftCount;
  if (before == null || projected !== before) return false;
  return true;
}

function cip68ReferenceUnit(unit: string): string | undefined {
  const policyId = unit.slice(0, 56);
  const name = unit.slice(56);
  const label = cip67Label(name);
  if (label !== 222 && label !== 333) return undefined;
  return `${policyId}${CIP67_LABEL.referenceNft}${name.slice(8)}`;
}

async function mapPool<T, R>(
  items: T[],
  concurrency: number,
  fn: (item: T) => Promise<R>,
): Promise<R[]> {
  const out: R[] = [];
  for (let i = 0; i < items.length; i += concurrency) {
    const batch = items.slice(i, i + concurrency);
    out.push(...(await Promise.all(batch.map(fn))));
  }
  return out;
}

function readCheckpoint(): Checkpoint | null {
  try {
    const raw = readFileSync(CHECKPOINT_PATH, "utf8");
    const parsed = JSON.parse(raw) as Checkpoint;
    if (!Array.isArray(parsed.completedPolicies)) return null;
    return parsed;
  } catch {
    return null;
  }
}

function writeCheckpoint(checkpoint: Checkpoint): void {
  mkdirSync(dirname(CHECKPOINT_PATH), { recursive: true });
  writeFileSync(CHECKPOINT_PATH, `${JSON.stringify(checkpoint, null, 2)}\n`, "utf8");
}

async function resolveTokenDecimals(
  cfg: NonNullable<ReturnType<typeof kupoConfig>>,
  unit: string,
  matches: KupoMatch[],
  cache: Map<string, string | null>,
  bfCfg: BlockfrostConfig | null,
): Promise<number> {
  let meta: AssetMetadata = {};
  const match = findMatchForUnit(unit, matches);
  if (match) {
    try {
      const datum = await resolveMatchDatum(cfg, match, cache, bfCfg);
      meta = metadataFromKupoDatum(datum);
    } catch {
      // continue with Koios / sibling fallbacks
    }
    const sibling = findCip68ReferenceMatch(unit, matches);
    if (sibling) {
      try {
        const siblingDatum = await resolveMatchDatum(cfg, sibling, cache, bfCfg);
        meta = preferMetadata(meta, metadataFromKupoDatum(siblingDatum));
      } catch {
        // continue
      }
    }
  }
  const refUnit = cip68ReferenceUnit(unit);
  if (refUnit && meta.decimals == null) {
    try {
      const refPage = await fetchMatches(cfg, kupoAssetKey(refUnit), { unspent: true });
      const refMatch = findMatchForUnit(refUnit, refPage.matches);
      if (refMatch) {
        const refDatum = await resolveMatchDatum(cfg, refMatch, cache, bfCfg);
        meta = preferMetadata(meta, metadataFromKupoDatum(refDatum));
      }
    } catch {
      // continue
    }
  }
  try {
    const koios = await fetchKoiosMetadata([unit]);
    const lookedUp = koios.get(unit.toLowerCase());
    if (lookedUp) meta = preferMetadata(meta, lookedUp.meta);
  } catch {
    // default below
  }
  return tokenDecimalsOrDefault(meta.decimals);
}

async function backfillAsset(
  cfg: NonNullable<ReturnType<typeof kupoConfig>>,
  bfCfg: BlockfrostConfig | null,
  doc: AssetMetaDoc,
  apply: boolean,
  cache: Map<string, string | null>,
  gapsCtx: GapsCheckContext | undefined,
  policyId: string | undefined,
  unitPass: BackfillUnitLogEntry["pass"],
): Promise<BackfillAssetResult> {
  const unit = doc.unit.toLowerCase();
  if (!backfillableUnit(unit)) {
    return { unit, skipped: true, skipReason: "non_backfillable_unit" };
  }
  if (gapsCtx && !assetNeedsBackfill(doc, gapsCtx)) {
    return { unit, skipped: true, alreadyDone: true };
  }
  if (gapsCtx && canStripDecimalsLocally(doc)) {
    if (apply) {
      await persistAssetMeta(unit, {
        quantity: doc.quantity!,
        chain: resolveChain(doc.chain),
        policyId: doc.policyId,
        assetName: doc.assetName,
      });
      appendUpdatedUnit(unit, policyId ?? unit.slice(0, 56), unitPass);
    }
    return { unit, quantity: doc.quantity, updated: true, decimalsPatched: true };
  }
  try {
    const page = await fetchMatches(cfg, kupoAssetKey(unit), { unspent: true });
    const quantity = maxQuantityFromMatches(unit, page.matches) ?? doc.quantity;
    if (!quantity) {
      return {
        unit,
        error: true,
        errorReason: "kupo_no_quantity",
        errorMessage: "No quantity from Kupo unspent matches or Firestore",
        quantity: undefined,
      };
    }

    const kind = assetKindFromQuantity(quantity);
    const beforeDecimals = doc.decimals;
    const quantityChanged = quantity !== doc.quantity;
    let afterDecimals: number | undefined;
    let decimalsPatched = false;

    if (kind === "token") {
      afterDecimals = await resolveTokenDecimals(cfg, unit, page.matches, cache, bfCfg);
      decimalsPatched =
        beforeDecimals == null || tokenDecimalsOrDefault(beforeDecimals) !== afterDecimals;
    } else {
      decimalsPatched = beforeDecimals != null;
    }

    const updated = quantityChanged || decimalsPatched;
    if (updated && apply) {
      try {
        await persistAssetMeta(unit, {
          quantity,
          chain: resolveChain(doc.chain),
          policyId: doc.policyId,
          assetName: doc.assetName,
          ...(kind === "token" ? { decimals: afterDecimals } : {}),
        });
        appendUpdatedUnit(unit, policyId ?? unit.slice(0, 56), unitPass);
      } catch (err) {
        const message = err instanceof Error ? err.message : String(err);
        if (apply) appendErrorUnit(unit, policyId ?? unit.slice(0, 56), unitPass);
        return { unit, error: true, errorReason: "persist_failed", errorMessage: message };
      }
    }

    return {
      unit,
      quantity,
      updated,
      decimalsPatched,
    };
  } catch (err) {
    const message = err instanceof Error ? err.message : String(err);
    if (apply) appendErrorUnit(unit, policyId ?? unit.slice(0, 56), unitPass);
    return { unit, error: true, errorReason: "kupo_request_failed", errorMessage: message };
  }
}

function emptyStats(): BackfillStats {
  return {
    checked: 0,
    updated: 0,
    decimalsPatched: 0,
    nftCountsUpdated: 0,
    skipped: 0,
    alreadyDone: 0,
    policiesSkipped: 0,
    errors: 0,
  };
}

function mergeStats(into: BackfillStats, row: BackfillStats): void {
  into.checked += row.checked;
  into.updated += row.updated;
  into.decimalsPatched += row.decimalsPatched;
  into.nftCountsUpdated += row.nftCountsUpdated;
  into.skipped += row.skipped;
  into.alreadyDone += row.alreadyDone;
  into.policiesSkipped += row.policiesSkipped;
  into.errors += row.errors;
}

function applyPass2AssetResult(
  row: BackfillAssetResult,
  policyId: string,
  policyRow: PolicyPass2Progress,
  policyStats: BackfillStats,
  doc?: AssetMetaDoc,
): void {
  const status = classifyPass2AssetResult(row);
  policyRow[status].push(row.unit);
  if (status === "error") {
    policyStats.errors += 1;
    appendPass2ErrorLog(row, policyId, doc);
    return;
  }
  if (status === "skipped") {
    policyStats.skipped += 1;
    appendPass2SkippedLog(row, policyId, doc);
    return;
  }
  if (row.skipped && row.alreadyDone) policyStats.alreadyDone += 1;
  policyStats.checked += 1;
  if (row.updated) policyStats.updated += 1;
  if (row.decimalsPatched) policyStats.decimalsPatched += 1;
}

function pass2ProcessedUnits(policyRow: PolicyPass2Progress): Set<string> {
  return new Set([
    ...policyRow.complete,
    ...policyRow.error,
    ...policyRow.skipped,
  ]);
}

async function recomputeNftCount(
  policyId: string,
  chain: ReturnType<typeof resolveChain>,
  assets: AssetMetaDoc[],
  results: BackfillAssetResult[],
  apply: boolean,
  collection?: { nftCount?: number } | null,
): Promise<boolean> {
  const quantityByUnit = new Map<string, string | undefined>();
  for (const doc of assets) {
    quantityByUnit.set(doc.unit.toLowerCase(), doc.quantity);
  }
  for (const row of results) {
    if (row.quantity != null) quantityByUnit.set(row.unit, row.quantity);
  }
  const projected = countCatalogNfts(
    assets.flatMap((doc) => {
      const unit = doc.unit.toLowerCase();
      const assetName = doc.assetName ?? unit.slice(56);
      const quantity = quantityByUnit.get(unit);
      if (!quantity) return [];
      return [{ assetName, quantity }];
    }),
  );
  const before = collection?.nftCount ?? (await fetchCollection(policyId, chain))?.nftCount ?? 0;
  if (projected === before) return false;
  if (apply) await refreshStoredCollectionCounts(policyId, chain);
  return true;
}

export async function runPass2ErrorPolicies(options: {
  apply?: boolean;
  resume?: boolean;
  fresh?: boolean;
  policyId?: string;
} = {}): Promise<BackfillStats> {
  if (!firebaseConfigured()) throw new Error("Firebase not configured");
  const cfg = kupoConfig();
  if (!cfg) throw new Error("KUPO_URL not configured");

  const apply = options.apply ?? false;
  const fresh = options.fresh ?? false;
  const resume = (options.resume ?? false) && !fresh;
  const policyFilter = options.policyId?.trim().toLowerCase();
  const bfCfg = indexerConfig();

  const allErrorPolicyIds = loadPass1ErrorPolicies();
  if (policyFilter && !allErrorPolicyIds.includes(policyFilter)) {
    throw new Error(`Policy ${policyFilter} is not in pass 1 error list`);
  }

  if (fresh && !policyFilter) clearPass2Progress();

  let progress: Pass2Progress;
  const existing = resume ? readPass2Progress() : null;
  if (existing && !fresh) {
    progress = existing;
    if (progress.policiesTotal !== allErrorPolicyIds.length) {
      const merged = initPass2Progress(allErrorPolicyIds);
      for (const policyId of allErrorPolicyIds) {
        const prev = progress.collections[policyId];
        if (prev) merged.collections[policyId] = prev;
      }
      merged.policiesComplete = Object.values(merged.collections).filter(
        (row) => row.status === "complete",
      ).length;
      merged.stats = progress.stats;
      merged.startedAt = progress.startedAt;
      progress = merged;
      writePass2Progress(progress);
    }
  } else {
    progress = initPass2Progress(allErrorPolicyIds);
  }

  const runPolicyIds = policyFilter ? [policyFilter] : allErrorPolicyIds;
  const pending = runPolicyIds.filter(
    (policyId) => progress.collections[policyId]?.status !== "complete",
  );

  console.error(
    JSON.stringify({
      mode: "error-policies-only",
      fresh,
      resume,
      policiesTotal: allErrorPolicyIds.length,
      policiesPending: pending.length,
      policyFilter: policyFilter ?? null,
      progressPath: PASS2_PROGRESS_PATH,
      errorsLog: PASS2_ERRORS_PATH,
      skippedLog: PASS2_SKIPPED_PATH,
      concurrency: PASS2_CONCURRENCY,
      interBatchMs: PASS2_INTER_BATCH_MS,
    }),
  );

  for (const policyId of pending) {
    const chain = "cardano" as const;
    const policyStarted = Date.now();
    const policyRow = progress.collections[policyId]!;
    const resumingPolicy = policyRow.status === "in_progress";
    policyRow.status = "in_progress";
    if (!resumingPolicy) {
      policyRow.complete = [];
      policyRow.error = [];
      policyRow.skipped = [];
    }
    writePass2Progress(progress);

    console.error(
      JSON.stringify({
        mode: "error-policies-only",
        phase: "fetch",
        policyIndex: policyRow.policyIndex,
        policiesTotal: allErrorPolicyIds.length,
        policyId,
      }),
    );

    const assets = await fetchAssetsByPolicy(policyId, ASSET_LIMIT, chain);
    const collectionDoc = assets.length > 0 ? await fetchCollection(policyId, chain) : null;
    const workAssets = backfillableAssets(assets).filter(
      (doc) => !pass2ProcessedUnits(policyRow).has(doc.unit.toLowerCase()),
    );
    policyRow.assetsTotal = backfillableAssets(assets).length;
    writePass2Progress(progress);

    const policyStats = emptyStats();
    const datumCache = new Map<string, string | null>();
    const results: BackfillAssetResult[] = [];
    for (let i = 0; i < workAssets.length; i += PASS2_CONCURRENCY) {
      if (i > 0 && PASS2_INTER_BATCH_MS > 0) {
        await new Promise((resolve) => setTimeout(resolve, PASS2_INTER_BATCH_MS));
      }
      const batch = workAssets.slice(i, i + PASS2_CONCURRENCY);
      const batchResults = await Promise.all(
        batch.map((doc) =>
          backfillAsset(cfg, bfCfg, doc, apply, datumCache, undefined, policyId, "full"),
        ),
      );
      results.push(...batchResults);
      for (let j = 0; j < batchResults.length; j += 1) {
        applyPass2AssetResult(batchResults[j]!, policyId, policyRow, policyStats, batch[j]);
      }
      writePass2Progress(progress);
      console.error(
        JSON.stringify({
          mode: "error-policies-only",
          phase: "assets",
          policyIndex: policyRow.policyIndex,
          policyId,
          processed: policyRow.complete.length + policyRow.error.length + policyRow.skipped.length,
          assetsTotal: policyRow.assetsTotal,
          elapsedMs: Date.now() - policyStarted,
        }),
      );
    }

    const nftCountChanged = await recomputeNftCount(
      policyId,
      chain,
      assets,
      results,
      apply,
      collectionDoc,
    );
    if (nftCountChanged) policyStats.nftCountsUpdated += 1;

    mergeStats(progress.stats, policyStats);
    policyRow.status = "complete";
    progress.policiesComplete = Object.values(progress.collections).filter(
      (row) => row.status === "complete",
    ).length;
    writePass2Progress(progress);

    console.error(
      JSON.stringify({
        mode: "error-policies-only",
        policyIndex: policyRow.policyIndex,
        policiesTotal: allErrorPolicyIds.length,
        policyId,
        assetsTotal: policyRow.assetsTotal,
        complete: policyRow.complete.length,
        error: policyRow.error.length,
        skipped: policyRow.skipped.length,
        assetsUpdated: policyStats.updated,
        nftCountUpdated: nftCountChanged,
        elapsedMs: Date.now() - policyStarted,
      }),
    );
  }

  if (!policyFilter && progress.policiesComplete === progress.policiesTotal) {
    const summary = finalizePass2Logs(progress);
    console.error(
      JSON.stringify({
        mode: "error-policies-only",
        phase: "finalized",
        summaryPath: PASS2_SUMMARY_PATH,
        retryableErrors: summary.retryableErrorCount,
        totals: summary.totals,
        errorsByReason: summary.errorsByReason,
      }),
    );
  }

  return progress.stats;
}

export async function runBackfillAssets(options: BackfillOptions = {}): Promise<BackfillStats> {
  if (options.errorPoliciesOnly) {
    return runPass2ErrorPolicies({
      apply: options.apply,
      resume: options.resume,
      fresh: options.fresh,
      policyId: options.policyId,
    });
  }

  if (!firebaseConfigured()) throw new Error("Firebase not configured");
  const cfg = kupoConfig();
  if (!cfg) throw new Error("KUPO_URL not configured");

  const apply = options.apply ?? false;
  const policyFilter = options.policyId?.trim().toLowerCase();
  const gapsOnly = options.gapsOnly ?? false;
  const fresh = options.fresh ?? false;
  const retryErrorPolicies = options.retryErrorPolicies ?? (gapsOnly ? true : false);
  const resume = (options.resume ?? false) && !fresh;
  const bfCfg = indexerConfig();
  const assetConcurrency = gapsOnly ? GAPS_CONCURRENCY : CONCURRENCY;

  const unitPass: BackfillUnitLogEntry["pass"] = gapsOnly ? "gaps" : "full";
  let gapsCtx: GapsCheckContext | undefined;
  if (gapsOnly) {
    if (fresh && !policyFilter) {
      const prepared = prepareGapsOnlyFreshRun(retryErrorPolicies);
      gapsCtx = {
        gapsOnly: true,
        retryUnits: prepared.retryUnits,
        updatedUnits: prepared.updatedUnits,
        errorPolicies: prepared.errorPolicies,
        unitHistory: prepared.unitHistory,
      };
    } else {
      const retryUnits = readErrorUnits();
      const updatedUnits = readUpdatedUnits();
      gapsCtx = {
        gapsOnly: true,
        retryUnits,
        updatedUnits,
        unitHistory: unitHistoryAvailable(),
        ...(retryErrorPolicies ? { errorPolicies: loadErrorPolicies(true) } : {}),
      };
    }
  } else if (fresh && !policyFilter) {
    clearRunArtifacts();
  }

  const existing = resume && !policyFilter ? readCheckpoint() : null;
  const completed = new Set(existing?.completedPolicies ?? []);
  const stats = existing?.stats ? { ...emptyStats(), ...existing.stats } : emptyStats();
  const startedAt = existing?.startedAt ?? Date.now();

  const collections = policyFilter
    ? [{ policyId: policyFilter, chain: "cardano" as const }]
    : await fetchCollectionsWithIndexedAssets();

  if (resume && !policyFilter) {
    const work = new Set(collections.map((row) => row.policyId.toLowerCase()));
    for (const id of completed) {
      if (!work.has(id)) completed.delete(id);
    }
  }

  const pending = collections.filter((collection) => {
    const id = collection.policyId.toLowerCase();
    return !resume || policyFilter || !completed.has(id);
  });

  if (gapsCtx) {
    console.error(
      JSON.stringify({
        mode: "gaps-only",
        fresh,
        retryUnits: gapsCtx.retryUnits?.size ?? 0,
        updatedUnits: gapsCtx.updatedUnits?.size ?? 0,
        unitHistory: gapsCtx.unitHistory ?? false,
        errorPolicies: gapsCtx.errorPolicies?.size ?? 0,
        retryErrorPolicies,
        concurrency: assetConcurrency,
        errorUnitsLog: ERRORS_PATH,
        updatedUnitsLog: UPDATED_PATH,
        policiesTotal: pending.length,
      }),
    );
  }

  for (let policyIndex = 0; policyIndex < pending.length; policyIndex += 1) {
    const collection = pending[policyIndex]!;
    const policyId = collection.policyId.toLowerCase();
    const chain = resolveChain(collection.chain);
    const policyStarted = Date.now();
    const policyStats = emptyStats();

    const assets = await fetchAssetsByPolicy(policyId, ASSET_LIMIT, chain);
    const collectionDoc = assets.length > 0 ? await fetchCollection(policyId, chain) : null;
    if (gapsCtx && assets.length > 0) {
      if (policyCanSkipGapsOnly(assets, policyId, gapsCtx, collectionDoc)) {
        policyStats.alreadyDone += assets.filter((doc) => backfillableUnit(doc.unit)).length;
        policyStats.policiesSkipped += 1;
        mergeStats(stats, policyStats);
        if (apply && !policyFilter) {
          completed.add(policyId);
          writeCheckpoint({
            completedPolicies: [...completed],
            startedAt,
            updatedAt: Date.now(),
            stats,
          });
        }
        console.error(
          JSON.stringify({
            policyIndex: policyIndex + 1,
            policiesTotal: pending.length,
            policyId,
            policySkipped: true,
            reason: "gaps-only-complete",
            assetsAlreadyDone: policyStats.alreadyDone,
            elapsedMs: Date.now() - policyStarted,
          }),
        );
        continue;
      }
    }
    if (assets.length === 0) {
      if (apply && !policyFilter) {
        completed.add(policyId);
        writeCheckpoint({
          completedPolicies: [...completed],
          startedAt,
          updatedAt: Date.now(),
          stats,
        });
      }
      console.error(
        JSON.stringify({
          policyIndex: policyIndex + 1,
          policiesTotal: pending.length,
          policyId,
          assetsChecked: 0,
          skipped: true,
          elapsedMs: Date.now() - policyStarted,
        }),
      );
      continue;
    }
    const workAssets = gapsCtx ? assetsToProcess(assets, policyId, gapsCtx) : assets;
    if (gapsCtx && workAssets.length === 0) {
      const projected = projectedCatalogNftCount(assets);
      const before = collectionDoc?.nftCount;
      const nftCountMismatch = before == null || projected !== before;
      if (nftCountMismatch && apply) await refreshStoredCollectionCounts(policyId, chain);
      if (nftCountMismatch) policyStats.nftCountsUpdated += 1;
      policyStats.alreadyDone += assets.filter((doc) => backfillableUnit(doc.unit)).length;
      mergeStats(stats, policyStats);
      if (apply && !policyFilter) {
        completed.add(policyId);
        writeCheckpoint({
          completedPolicies: [...completed],
          startedAt,
          updatedAt: Date.now(),
          stats,
        });
      }
      console.error(
        JSON.stringify({
          policyIndex: policyIndex + 1,
          policiesTotal: pending.length,
          policyId,
          policySkipped: true,
          reason: "gaps-only-nftCount-only",
          assetsAlreadyDone: policyStats.alreadyDone,
          nftCountUpdated: policyStats.nftCountsUpdated > 0,
          elapsedMs: Date.now() - policyStarted,
        }),
      );
      continue;
    }
    const datumCache = new Map<string, string | null>();
    const results = await mapPool(workAssets, assetConcurrency, (doc) =>
      backfillAsset(cfg, bfCfg, doc, apply, datumCache, gapsCtx, policyId, unitPass),
    );

    for (const row of results) {
      if (row.skipped) {
        policyStats.skipped += 1;
        if (row.alreadyDone) policyStats.alreadyDone += 1;
        continue;
      }
      if (row.error) {
        policyStats.errors += 1;
        continue;
      }
      policyStats.checked += 1;
      if (row.updated) policyStats.updated += 1;
      if (row.decimalsPatched) policyStats.decimalsPatched += 1;
    }

    if (gapsCtx) {
      policyStats.alreadyDone += assets.length - workAssets.length;
    }
    const hadUpdates = results.some((row) => row.updated);
    const nftCountChanged =
      !gapsCtx || hadUpdates
        ? await recomputeNftCount(policyId, chain, assets, results, apply, collectionDoc)
        : false;
    if (nftCountChanged) policyStats.nftCountsUpdated += 1;

    mergeStats(stats, policyStats);

    if (apply && !policyFilter) {
      completed.add(policyId);
      writeCheckpoint({
        completedPolicies: [...completed],
        startedAt,
        updatedAt: Date.now(),
        stats,
      });
    }

    console.error(
      JSON.stringify({
        policyIndex: policyIndex + 1,
        policiesTotal: pending.length,
        policyId,
        assetsChecked: policyStats.checked,
        assetsUpdated: policyStats.updated,
        decimalsPatched: policyStats.decimalsPatched,
        nftCountUpdated: nftCountChanged,
        skipped: policyStats.skipped,
        alreadyDone: policyStats.alreadyDone,
        errors: policyStats.errors,
        elapsedMs: Date.now() - policyStarted,
      }),
    );
  }

  return stats;
}

export async function finalizePass2FromDisk(): Promise<Pass2Summary> {
  const progress = readPass2Progress();
  if (!progress) throw new Error(`Missing pass 2 progress at ${PASS2_PROGRESS_PATH}`);
  return finalizePass2Logs(progress);
}

export async function main(): Promise<void> {
  const apply = process.argv.includes("--apply");
  const resume = process.argv.includes("--resume");
  const gapsOnly = process.argv.includes("--gaps-only");
  const errorPoliciesOnly = process.argv.includes("--error-policies-only");
  const finalizePass2 = process.argv.includes("--finalize-pass2");
  const fresh = process.argv.includes("--fresh");
  const retryErrorPolicies =
    process.argv.includes("--no-retry-error-policies") ? false : gapsOnly;
  const policyArg = process.argv.find((arg) => arg.startsWith("--policy="))?.slice("--policy=".length);

  if (gapsOnly && errorPoliciesOnly) {
    throw new Error("Use either --gaps-only or --error-policies-only, not both");
  }

  if (finalizePass2) {
    const summary = await finalizePass2FromDisk();
    console.log(JSON.stringify({ finalizePass2: true, summaryPath: PASS2_SUMMARY_PATH, summary }, null, 2));
    return;
  }

  const stats = await runBackfillAssets({
    apply,
    resume,
    gapsOnly,
    errorPoliciesOnly,
    fresh,
    retryErrorPolicies,
    policyId: policyArg,
  });

  console.log(
    JSON.stringify(
      {
        apply,
        resume,
        gapsOnly,
        errorPoliciesOnly,
        fresh,
        retryErrorPolicies,
        policyFilter: policyArg ?? null,
        checkpoint: apply && !policyArg && !errorPoliciesOnly ? CHECKPOINT_PATH : null,
        progress: apply && !policyArg && errorPoliciesOnly ? PASS2_PROGRESS_PATH : null,
        ...stats,
      },
      null,
      2,
    ),
  );
}

const isMain =
  Boolean(process.argv[1]) &&
  import.meta.url === pathToFileURL(resolve(process.argv[1]!)).href;

if (isMain) {
  for (const signal of ["SIGTERM", "SIGINT", "SIGHUP"] as const) {
    process.on(signal, () => {
      console.error(JSON.stringify({ fatal: "signal", signal, pid: process.pid }));
      process.exit(128 + (signal === "SIGTERM" ? 15 : signal === "SIGINT" ? 2 : 1));
    });
  }
  main().catch((error) => {
    console.error(error);
    process.exit(1);
  });
}
