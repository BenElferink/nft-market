import type { ChainId, CollectionRecord, Listing, Sale } from "@aggro/types";
import { catalogLocalId, resolveChain } from "@aggro/types";
import { collectionStub, mergeCollectionCms, mergeCollectionDerived, type CollectionDerived } from "../collections.ts";
import { bumpCatalogEpoch, finishPolicyEpochAllowed } from "../block-discover.ts";
import { asNumber, databaseConfigured, query, withTx, type SqlClient } from "./pool.ts";
import {
  catalogWindowFrom,
  collectionFromData,
  jsonClone,
  onChain,
  type CatalogWindowState,
} from "./types.ts";
import { clearSyncFailuresForPolicy, countRetryableFailuresForPolicy } from "./failures.ts";

function likeContains(query: string): string {
  return `%${query.replace(/[%_\\]/g, "\\$&")}%`;
}

type CollectionRow = {
  chain: string;
  policy_id: string;
  catalog_window: unknown;
  updated_at: string | number;
  body: Partial<CollectionRecord>;
};

function recordFromRow(row: CollectionRow): CollectionRecord {
  return collectionFromData(row.policy_id, { ...row.body, chain: resolveChain(row.body.chain ?? (row.chain as ChainId)), policyId: row.body.policyId ?? row.policy_id });
}

const INSERT_COLLECTION = `
INSERT INTO collections (
  chain, policy_id, title, description, logo, banner, socials, owner_address, owner_stake_key, royalty_bps,
  title_owner_set, media_owner_set, floor_lovelace, best_bid_lovelace, asset_count, nft_count,
  on_chain_asset_count, metadata_standard, first_mint_at, last_mint_at, assets_complete,
  catalog_epoch, last_synced_at, sync_status, catalog_etag, catalog_cursor_slot, policy_locked,
  volume_lovelace, catalog_retryable_errors, catalog_gap_parked, catalog_window, updated_at, body
) VALUES (
  $1,$2,$3,$4,$5,$6,$7::jsonb,$8,$9,$10,
  $11,$12,$13,$14,$15,$16,
  $17,$18,$19,$20,$21,
  $22,$23,$24,$25,$26,$27,
  $28,$29,$30,$31::jsonb,$32,$33::jsonb
)`;

const UPSERT = `
${INSERT_COLLECTION}
ON CONFLICT (chain, policy_id) DO UPDATE SET
  title = EXCLUDED.title,
  description = EXCLUDED.description,
  logo = EXCLUDED.logo,
  banner = EXCLUDED.banner,
  socials = EXCLUDED.socials,
  owner_address = EXCLUDED.owner_address,
  owner_stake_key = EXCLUDED.owner_stake_key,
  royalty_bps = EXCLUDED.royalty_bps,
  title_owner_set = EXCLUDED.title_owner_set,
  media_owner_set = EXCLUDED.media_owner_set,
  floor_lovelace = EXCLUDED.floor_lovelace,
  best_bid_lovelace = EXCLUDED.best_bid_lovelace,
  asset_count = EXCLUDED.asset_count,
  nft_count = EXCLUDED.nft_count,
  on_chain_asset_count = EXCLUDED.on_chain_asset_count,
  metadata_standard = EXCLUDED.metadata_standard,
  first_mint_at = EXCLUDED.first_mint_at,
  last_mint_at = EXCLUDED.last_mint_at,
  assets_complete = EXCLUDED.assets_complete,
  catalog_epoch = EXCLUDED.catalog_epoch,
  last_synced_at = EXCLUDED.last_synced_at,
  sync_status = EXCLUDED.sync_status,
  catalog_etag = EXCLUDED.catalog_etag,
  catalog_cursor_slot = EXCLUDED.catalog_cursor_slot,
  policy_locked = EXCLUDED.policy_locked,
  volume_lovelace = EXCLUDED.volume_lovelace,
  catalog_retryable_errors = EXCLUDED.catalog_retryable_errors,
  catalog_gap_parked = EXCLUDED.catalog_gap_parked,
  body = EXCLUDED.body,
  catalog_window = CASE WHEN $34::boolean THEN EXCLUDED.catalog_window ELSE collections.catalog_window END,
  updated_at = CASE WHEN $35::boolean THEN EXCLUDED.updated_at ELSE collections.updated_at END
`;

const INSERT_IF_ABSENT = `
${INSERT_COLLECTION}
ON CONFLICT (chain, policy_id) DO NOTHING
`;

function boolOrNull(value: boolean | undefined): boolean | null {
  return typeof value === "boolean" ? value : null;
}

function numOrNull(value: number | undefined): number | null {
  return typeof value === "number" && Number.isFinite(value) ? value : null;
}

type CollectionWriteOpts = {
  catalogWindow?: CatalogWindowState | null;
  setWindow?: boolean;
  updatedAt?: number;
  setUpdatedAt?: boolean;
};

function collectionParams(record: CollectionRecord, opts: CollectionWriteOpts = {}): unknown[] {
  const chain = resolveChain(record.chain);
  const policyId = catalogLocalId(record.policyId);
  const body = jsonClone({ ...record, chain, policyId });
  return [
    chain,
    policyId,
    body.title ?? "",
    body.description ?? "",
    body.logo ?? "",
    body.banner ?? "",
    JSON.stringify(body.socials ?? {}),
    body.ownerAddress ?? "",
    body.ownerStakeKey ?? "",
    numOrNull(body.royaltyBps),
    boolOrNull(body.titleOwnerSet),
    boolOrNull(body.mediaOwnerSet),
    body.floorLovelace ?? null,
    body.bestBidLovelace ?? null,
    numOrNull(body.assetCount),
    numOrNull(body.nftCount),
    numOrNull(body.onChainAssetCount),
    body.metadataStandard ?? null,
    body.firstMintAt ?? null,
    body.lastMintAt ?? null,
    boolOrNull(body.assetsComplete),
    numOrNull(body.catalogEpoch),
    body.lastSyncedAt ?? null,
    body.syncStatus ?? null,
    body.catalogEtag ?? null,
    numOrNull(body.catalogCursorSlot),
    boolOrNull(body.policyLocked),
    body.volumeLovelace ?? null,
    numOrNull(body.catalogRetryableErrors),
    boolOrNull(body.catalogGapParked),
    opts.catalogWindow ? JSON.stringify(opts.catalogWindow) : null,
    opts.updatedAt ?? Date.now(),
    JSON.stringify(body),
    Boolean(opts.setWindow),
    Boolean(opts.setUpdatedAt),
  ];
}

async function saveCollection(
  record: CollectionRecord,
  opts: CollectionWriteOpts = {},
  client?: SqlClient,
): Promise<void> {
  await query(UPSERT, collectionParams(record, opts), client);
}

async function insertCollectionIfAbsent(record: CollectionRecord, client?: SqlClient): Promise<void> {
  await query(INSERT_IF_ABSENT, collectionParams(record).slice(0, 33), client);
}

/** Re-read the row under a lock so a CMS write and a floor write cannot replace each other. */
async function withLockedCollection(
  policyId: string,
  chain: ChainId | undefined,
  mutate: (existing: CollectionRecord | null) => CollectionRecord | null,
  opts: CollectionWriteOpts = {},
): Promise<CollectionRecord | null> {
  const desk = resolveChain(chain);
  return withTx(async (client) => {
    const row = await loadRow(desk, policyId, client, true);
    const existing = row ? recordFromRow(row) : null;
    const next = mutate(existing);
    if (!next) return existing;
    await saveCollection({ ...next, chain: desk, policyId: catalogLocalId(policyId) }, opts, client);
    return { ...next, chain: desk, policyId: catalogLocalId(policyId) };
  });
}

async function loadRow(chain: ChainId, policyId: string, client?: SqlClient, lock = false): Promise<CollectionRow | null> {
  const result = await query<CollectionRow>(
    `SELECT chain, policy_id, catalog_window, updated_at, body
     FROM collections WHERE chain = $1 AND policy_id = $2${lock ? " FOR UPDATE" : ""}`,
    [resolveChain(chain), catalogLocalId(policyId)],
    client,
  );
  return result.rows[0] ?? null;
}

export async function fetchCollection(policyId: string, chain?: ChainId): Promise<CollectionRecord | null> {
  if (!databaseConfigured()) return null;
  const row = await loadRow(resolveChain(chain), policyId);
  if (!row) return null;
  const record = recordFromRow(row);
  if (resolveChain(record.chain) !== resolveChain(chain)) return null;
  return record;
}

export async function fetchCollectionUpdatedAt(policyId: string, chain?: ChainId): Promise<number> {
  if (!databaseConfigured()) return 0;
  const row = await loadRow(resolveChain(chain), policyId);
  return row ? asNumber(row.updated_at) : 0;
}

export async function fetchCollectionsByPolicyPrefix(
  prefix: string,
  limit = 8,
  chain?: ChainId,
): Promise<CollectionRecord[]> {
  const id = catalogLocalId(prefix);
  if (!/^[0-9a-f]{8,56}$/.test(id) || !databaseConfigured()) return [];
  const desk = resolveChain(chain);
  const result = await query<CollectionRow>(
    `SELECT chain, policy_id, catalog_window, updated_at, body
     FROM collections
     WHERE chain = $1 AND policy_id LIKE $2 || '%'
     ORDER BY policy_id
     LIMIT $3`,
    [desk, id, limit],
  );
  return result.rows.map(recordFromRow).filter((row) => resolveChain(row.chain) === desk).slice(0, limit);
}

export async function fetchCollections(limit = 500): Promise<CollectionRecord[]> {
  if (!databaseConfigured()) return [];
  const capped = Math.min(Math.max(Math.floor(limit), 1), 2_000);
  const result = await query<CollectionRow>(
    `SELECT chain, policy_id, catalog_window, updated_at, body
     FROM collections
     WHERE nft_count > 0
     ORDER BY policy_id
     LIMIT $1`,
    [capped],
  );
  return result.rows.map(recordFromRow);
}

export async function fetchCollectionsWithIndexedAssets(): Promise<CollectionRecord[]> {
  if (!databaseConfigured()) return [];
  const result = await query<CollectionRow>(
    `SELECT chain, policy_id, catalog_window, updated_at, body
     FROM collections WHERE on_chain_asset_count > 0`,
  );
  return result.rows.map(recordFromRow);
}

export async function fetchCollectionsByTitle(
  text: string,
  limit = 12,
  chain?: ChainId,
): Promise<CollectionRecord[]> {
  if (!databaseConfigured()) return [];
  const needle = text.trim().slice(0, 80);
  if (needle.length < 2) return [];
  const desk = resolveChain(chain);
  const like = likeContains(needle);
  const result = await query<CollectionRow>(
    `SELECT chain, policy_id, catalog_window, updated_at, body
     FROM collections
     WHERE chain = $1 AND nft_count > 0 AND title ILIKE $2 ESCAPE '\\'
     ORDER BY nft_count DESC NULLS LAST, policy_id
     LIMIT $3`,
    [desk, like, limit],
  );
  return onChain(result.rows.map(recordFromRow), desk);
}

export async function fetchCollectionCatalog(limit = 500): Promise<CollectionRecord[]> {
  return fetchCollections(limit);
}

export async function fetchCollectionsByIds(policyIds: string[], chain?: ChainId): Promise<CollectionRecord[]> {
  if (!databaseConfigured() || policyIds.length === 0) return [];
  const desk = resolveChain(chain);
  const ids = [...new Set(policyIds.map((id) => catalogLocalId(id)).filter(Boolean))];
  const result = await query<CollectionRow>(
    `SELECT chain, policy_id, catalog_window, updated_at, body
     FROM collections WHERE chain = $1 AND policy_id = ANY($2::text[])`,
    [desk, ids],
  );
  const seen = new Set<string>();
  const out: CollectionRecord[] = [];
  for (const row of result.rows) {
    const record = recordFromRow(row);
    if (resolveChain(record.chain) !== desk || seen.has(record.policyId)) continue;
    seen.add(record.policyId);
    out.push(record);
  }
  return out;
}

export async function fetchCollectionPage(
  afterPolicyId: string | undefined,
  limit: number,
  chain?: ChainId,
): Promise<CollectionRecord[]> {
  if (!databaseConfigured()) return [];
  const desk = chain ? resolveChain(chain) : undefined;
  const after = afterPolicyId ? catalogLocalId(afterPolicyId) : undefined;
  const result = desk
    ? await query<CollectionRow>(
        `SELECT chain, policy_id, catalog_window, updated_at, body
         FROM collections
         WHERE chain = $1 AND ($2::text IS NULL OR policy_id > $2)
         ORDER BY policy_id
         LIMIT $3`,
        [desk, after ?? null, limit],
      )
    : await query<CollectionRow>(
        `SELECT chain, policy_id, catalog_window, updated_at, body
         FROM collections
         WHERE ($1::text IS NULL OR policy_id > $1)
         ORDER BY policy_id
         LIMIT $2`,
        [after ?? null, limit],
      );
  return onChain(result.rows.map(recordFromRow), desk);
}

export async function fetchCollectionsNeedingSync(
  afterPolicyId: string | undefined,
  limit: number,
  chain?: ChainId,
): Promise<CollectionRecord[]> {
  if (!databaseConfigured()) return [];
  const desk = chain ? resolveChain(chain) : undefined;
  const after = afterPolicyId ? catalogLocalId(afterPolicyId) : undefined;
  const result = await query<CollectionRow>(
    `SELECT chain, policy_id, catalog_window, updated_at, body
     FROM collections
     WHERE assets_complete = false
       AND ($1::text IS NULL OR chain = $1)
       AND ($2::text IS NULL OR policy_id > $2)
     ORDER BY policy_id
     LIMIT $3`,
    [desk ?? null, after ?? null, limit],
  );
  return result.rows.map(recordFromRow);
}

export async function countCollectionsNeedingSync(chain?: ChainId): Promise<number | null> {
  if (!databaseConfigured()) return null;
  const desk = chain ? resolveChain(chain) : undefined;
  const result = await query<{ count: string }>(
    `SELECT count(*)::text AS count FROM collections
     WHERE assets_complete = false AND ($1::text IS NULL OR chain = $1)`,
    [desk ?? null],
  );
  return asNumber(result.rows[0]?.count);
}

export async function countIndexedCollections(): Promise<number | null> {
  if (!databaseConfigured()) return null;
  const result = await query<{ count: string }>(
    `SELECT count(*)::text AS count FROM collections WHERE on_chain_asset_count > 0`,
  );
  return asNumber(result.rows[0]?.count);
}

export async function countParkedCatalogGaps(chain?: ChainId): Promise<number | null> {
  if (!databaseConfigured()) return null;
  const desk = chain ? resolveChain(chain) : undefined;
  const result = await query<{ count: string }>(
    `SELECT count(*)::text AS count FROM collections
     WHERE catalog_gap_parked = true AND ($1::text IS NULL OR chain = $1)`,
    [desk ?? null],
  );
  return asNumber(result.rows[0]?.count);
}

export async function countCatalogIncompleteWithFailures(chain: ChainId): Promise<number> {
  if (!databaseConfigured()) return 0;
  const result = await query<{ count: string }>(
    `SELECT count(*)::text AS count FROM collections
     WHERE chain = $1 AND assets_complete = true AND catalog_retryable_errors > 0`,
    [resolveChain(chain)],
  );
  return asNumber(result.rows[0]?.count);
}

export async function persistCollection(record: CollectionRecord): Promise<CollectionRecord> {
  const chain = resolveChain(record.chain);
  const incoming = { ...record, chain };
  if (!databaseConfigured()) return mergeCollectionCms(undefined, incoming);
  const saved = await withLockedCollection(record.policyId, chain, (existing) =>
    mergeCollectionCms(existing ?? undefined, incoming),
  );
  return saved ?? mergeCollectionCms(undefined, incoming);
}

export async function persistCollectionDerived(
  policyId: string,
  derived: Partial<CollectionDerived> & { title?: string; logo?: string; banner?: string },
  chain?: ChainId,
): Promise<void> {
  if (!databaseConfigured()) return;
  await withLockedCollection(policyId, chain, (existing) => {
    if (!existing) return null;
    const next = mergeCollectionDerived(existing, derived);
    if (derived.title && !existing.titleOwnerSet) next.title = derived.title;
    if (!next.floorLovelace) delete next.floorLovelace;
    if (!next.bestBidLovelace) delete next.bestBidLovelace;
    return next;
  });
}

export async function ensureCollections(
  stubs: Array<{ policyId: string; chain?: ChainId; listing?: Listing; sale?: Sale }>,
): Promise<void> {
  if (!databaseConfigured() || stubs.length === 0) return;
  const unique = [
    ...new Map(
      stubs.map((row) => {
        const chain = resolveChain(row.chain ?? row.listing?.chain ?? row.sale?.chain);
        return [`${chain}:${catalogLocalId(row.policyId)}`, { ...row, chain }] as const;
      }),
    ).values(),
  ];
  for (const row of unique) {
    await insertCollectionIfAbsent(collectionStub(catalogLocalId(row.policyId), row.listing, row.sale));
  }
}

export async function fetchCatalogWindow(policyId: string, chain?: ChainId): Promise<CatalogWindowState | null> {
  if (!databaseConfigured()) return null;
  const row = await loadRow(resolveChain(chain), policyId);
  return catalogWindowFrom(row?.catalog_window);
}

export async function beginCatalogAssetWindow(
  policyId: string,
  chain: ChainId,
  window: CatalogWindowState,
): Promise<void> {
  if (!databaseConfigured()) return;
  const desk = resolveChain(chain);
  await withLockedCollection(
    policyId,
    desk,
    (existing) => existing ?? { ...collectionStub(catalogLocalId(policyId)), chain: desk },
    { catalogWindow: window, setWindow: true, updatedAt: Date.now(), setUpdatedAt: true },
  );
}

export async function finishCatalogAssetUnit(
  policyId: string,
  chain: ChainId,
): Promise<{ remaining: number; window: CatalogWindowState | null }> {
  if (!databaseConfigured()) return { remaining: 0, window: null };
  const desk = resolveChain(chain);
  return withTx(async (client) => {
    const row = await loadRow(desk, policyId, client, true);
    const raw = catalogWindowFrom(row?.catalog_window);
    if (!row || !raw || raw.pending <= 0) return { remaining: 0, window: null };
    const nextPending = raw.pending - 1;
    const window: CatalogWindowState = { ...raw, pending: nextPending };
    const record = recordFromRow(row);
    if (nextPending <= 0) {
      await saveCollection(record, {
        catalogWindow: null,
        setWindow: true,
        updatedAt: Date.now(),
        setUpdatedAt: true,
      }, client);
      return { remaining: 0, window: { ...window, pending: 0 } };
    }
    await saveCollection(record, {
      catalogWindow: window,
      setWindow: true,
      updatedAt: Date.now(),
      setUpdatedAt: true,
    }, client);
    return { remaining: nextPending, window };
  });
}

export async function clearCatalogAssetWindow(policyId: string, chain?: ChainId): Promise<void> {
  if (!databaseConfigured()) return;
  await withLockedCollection(
    policyId,
    chain,
    (existing) => existing,
    { catalogWindow: null, setWindow: true, updatedAt: Date.now(), setUpdatedAt: true },
  );
}

export async function setCatalogGapParked(policyId: string, chain: ChainId, parked: boolean): Promise<void> {
  if (!databaseConfigured()) return;
  const desk = resolveChain(chain);
  await withLockedCollection(
    policyId,
    desk,
    (existing) => {
      const record = existing ?? { ...collectionStub(catalogLocalId(policyId)), chain: desk };
      if (parked) {
        record.catalogGapParked = true;
        record.assetsComplete = false;
      } else {
        delete record.catalogGapParked;
      }
      return record;
    },
    { updatedAt: Date.now(), setUpdatedAt: true },
  );
}

export async function beginMarketResync(policyId: string, chain?: ChainId): Promise<void> {
  if (!databaseConfigured()) return;
  const desk = resolveChain(chain);
  await withLockedCollection(
    policyId,
    desk,
    (existing) => {
      const record = existing ?? { ...collectionStub(catalogLocalId(policyId)), chain: desk };
      record.syncStatus = "queued";
      return record;
    },
    { updatedAt: Date.now(), setUpdatedAt: true },
  );
}

export async function beginCollectionResync(policyId: string, chain?: ChainId): Promise<void> {
  if (!databaseConfigured()) return;
  const desk = resolveChain(chain);
  await clearSyncFailuresForPolicy(policyId, desk);
  await withLockedCollection(
    policyId,
    desk,
    (existing) => {
      const record = existing ?? { ...collectionStub(catalogLocalId(policyId)), chain: desk };
      record.syncStatus = "queued";
      record.assetsComplete = false;
      record.catalogEpoch = (record.catalogEpoch ?? 0) + 1;
      record.catalogCursorSlot = 0;
      delete record.catalogEtag;
      delete record.catalogRetryableErrors;
      return record;
    },
    {
      catalogWindow: null,
      setWindow: true,
      updatedAt: Date.now(),
      setUpdatedAt: true,
    },
  );
}

export async function markCollectionSyncProcessing(policyId: string, chain?: ChainId): Promise<void> {
  await persistCollectionDerived(policyId, { syncStatus: "processing" }, chain);
}

export async function finishCollectionSync(policyId: string, chain?: ChainId): Promise<void> {
  if (!databaseConfigured()) return;
  await withLockedCollection(
    policyId,
    chain,
    (existing) => {
      if (!existing) return null;
      delete existing.syncStatus;
      existing.lastSyncedAt = new Date().toISOString();
      return existing;
    },
    { updatedAt: Date.now(), setUpdatedAt: true },
  );
}

export async function clearStuckCollectionSync(policyId: string, chain?: ChainId): Promise<void> {
  if (!databaseConfigured()) return;
  await withLockedCollection(
    policyId,
    chain,
    (existing) => {
      if (!existing) return null;
      delete existing.syncStatus;
      return existing;
    },
    { updatedAt: Date.now(), setUpdatedAt: true },
  );
}

export async function notePolicyMintHandoff(policyId: string, chain?: ChainId): Promise<number | null> {
  if (!databaseConfigured()) return null;
  const desk = resolveChain(chain);
  return withTx(async (client) => {
    const row = await loadRow(desk, policyId, client, true);
    const existing = row ? recordFromRow(row) : { ...collectionStub(catalogLocalId(policyId)), chain: desk };
    const epoch = bumpCatalogEpoch(existing.catalogEpoch);
    existing.catalogEpoch = epoch;
    existing.assetsComplete = false;
    await saveCollection(existing, { updatedAt: Date.now(), setUpdatedAt: true }, client);
    return epoch;
  });
}

export async function finishPolicyEpoch(
  policyId: string,
  chain: ChainId,
  capturedEpoch: number,
): Promise<"finished" | "stale" | "retryable"> {
  const retryable = await countRetryableFailuresForPolicy(policyId, chain);
  if (!finishPolicyEpochAllowed(capturedEpoch, capturedEpoch, retryable)) return "retryable";
  if (!databaseConfigured()) return "stale";
  const desk = resolveChain(chain);
  return withTx(async (client) => {
    const row = await loadRow(desk, policyId, client, true);
    if (!row) return "stale";
    const record = recordFromRow(row);
    if (record.syncStatus === "queued" || record.syncStatus === "processing") return "stale";
    const storedEpoch = record.catalogEpoch ?? 0;
    if (!finishPolicyEpochAllowed(storedEpoch, capturedEpoch, 0)) return "stale";
    record.assetsComplete = true;
    await saveCollection(record, { updatedAt: Date.now(), setUpdatedAt: true }, client);
    return "finished";
  });
}
