import { mkdirSync, readFileSync, writeFileSync } from "node:fs";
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
const ASSET_LIMIT = 10_000;
const repoRoot = resolve(dirname(fileURLToPath(import.meta.url)), "../../..");
const CHECKPOINT_PATH = resolve(repoRoot, ".monitor/backfill-assets.json");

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
  errors: number;
};

type BackfillAssetResult = {
  unit: string;
  skipped?: boolean;
  error?: boolean;
  updated?: boolean;
  decimalsPatched?: boolean;
  quantity?: string;
};

export type BackfillOptions = {
  apply?: boolean;
  policyId?: string;
  resume?: boolean;
};

function backfillableUnit(unit: string): boolean {
  return unit.length > 56 && unit.slice(56).length > 0;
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
): Promise<BackfillAssetResult> {
  const unit = doc.unit.toLowerCase();
  if (!backfillableUnit(unit)) {
    return { unit, skipped: true };
  }
  try {
    const page = await fetchMatches(cfg, kupoAssetKey(unit), { unspent: true });
    const quantity = maxQuantityFromMatches(unit, page.matches) ?? doc.quantity;
    if (!quantity) return { unit, quantity: undefined };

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
      await persistAssetMeta(unit, {
        quantity,
        chain: resolveChain(doc.chain),
        policyId: doc.policyId,
        assetName: doc.assetName,
        ...(kind === "token" ? { decimals: afterDecimals } : {}),
      });
    }

    return {
      unit,
      quantity,
      updated,
      decimalsPatched,
    };
  } catch {
    return { unit, error: true };
  }
}

function emptyStats(): BackfillStats {
  return {
    checked: 0,
    updated: 0,
    decimalsPatched: 0,
    nftCountsUpdated: 0,
    skipped: 0,
    errors: 0,
  };
}

function mergeStats(into: BackfillStats, row: BackfillStats): void {
  into.checked += row.checked;
  into.updated += row.updated;
  into.decimalsPatched += row.decimalsPatched;
  into.nftCountsUpdated += row.nftCountsUpdated;
  into.skipped += row.skipped;
  into.errors += row.errors;
}

async function recomputeNftCount(
  policyId: string,
  chain: ReturnType<typeof resolveChain>,
  assets: AssetMetaDoc[],
  results: BackfillAssetResult[],
  apply: boolean,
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
  const collection = await fetchCollection(policyId, chain);
  const before = collection?.nftCount ?? 0;
  if (projected === before) return false;
  if (apply) await refreshStoredCollectionCounts(policyId, chain);
  return true;
}

export async function runBackfillAssets(options: BackfillOptions = {}): Promise<BackfillStats> {
  if (!firebaseConfigured()) throw new Error("Firebase not configured");
  const cfg = kupoConfig();
  if (!cfg) throw new Error("KUPO_URL not configured");

  const apply = options.apply ?? false;
  const policyFilter = options.policyId?.trim().toLowerCase();
  const resume = options.resume ?? false;
  const bfCfg = indexerConfig();

  const existing = resume && !policyFilter ? readCheckpoint() : null;
  const completed = new Set(existing?.completedPolicies ?? []);
  const stats = existing?.stats ? { ...existing.stats } : emptyStats();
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

  for (let policyIndex = 0; policyIndex < pending.length; policyIndex += 1) {
    const collection = pending[policyIndex]!;
    const policyId = collection.policyId.toLowerCase();
    const chain = resolveChain(collection.chain);
    const policyStarted = Date.now();
    const policyStats = emptyStats();

    const assets = await fetchAssetsByPolicy(policyId, ASSET_LIMIT, chain);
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
    const datumCache = new Map<string, string | null>();
    const results = await mapPool(assets, CONCURRENCY, (doc) =>
      backfillAsset(cfg, bfCfg, doc, apply, datumCache),
    );

    for (const row of results) {
      if (row.skipped) {
        policyStats.skipped += 1;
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

    const nftCountChanged = await recomputeNftCount(policyId, chain, assets, results, apply);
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
        errors: policyStats.errors,
        elapsedMs: Date.now() - policyStarted,
      }),
    );
  }

  return stats;
}

export async function main(): Promise<void> {
  const apply = process.argv.includes("--apply");
  const resume = process.argv.includes("--resume");
  const policyArg = process.argv.find((arg) => arg.startsWith("--policy="))?.slice("--policy=".length);

  const stats = await runBackfillAssets({
    apply,
    resume,
    policyId: policyArg,
  });

  console.log(
    JSON.stringify(
      {
        apply,
        resume,
        policyFilter: policyArg ?? null,
        checkpoint: apply && !policyArg ? CHECKPOINT_PATH : null,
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
  main().catch((error) => {
    console.error(error);
    process.exit(1);
  });
}
