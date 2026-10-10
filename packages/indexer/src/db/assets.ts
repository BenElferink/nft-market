import type { ChainId } from "@aggro/types";
import {
  assetKindFromQuantity,
  catalogLocalId,
  resolveChain,
  splitCardanoUnit,
  tokenDecimalsOrDefault,
} from "@aggro/types";
import { latestMintImageFromAssets } from "@aggro/types";
import type { AssetMetadata } from "../metadata.ts";
import { asNumber, databaseConfigured, query } from "./pool.ts";
import { jsonClone, onChain, type AssetMetaDoc, type PolicyAssetRow } from "./types.ts";

type AssetRow = { body: AssetMetaDoc };

function assetDoc(row: AssetRow, chain: ChainId): AssetMetaDoc {
  return { ...row.body, chain: resolveChain(row.body.chain ?? chain) };
}

async function upsertAsset(doc: AssetMetaDoc): Promise<void> {
  const chain = resolveChain(doc.chain);
  const unit = catalogLocalId(doc.unit);
  const body = jsonClone({ ...doc, chain, unit });
  if (assetKindFromQuantity(body.quantity) !== "token") delete body.decimals;
  await query(
    `INSERT INTO assets (
       chain, unit, policy_id, asset_name, quantity, complete, fetched_at, created_at_slot, name, image, body
     ) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11::jsonb)
     ON CONFLICT (chain, unit) DO UPDATE SET
       policy_id = EXCLUDED.policy_id,
       asset_name = EXCLUDED.asset_name,
       quantity = EXCLUDED.quantity,
       complete = EXCLUDED.complete,
       fetched_at = EXCLUDED.fetched_at,
       created_at_slot = EXCLUDED.created_at_slot,
       name = EXCLUDED.name,
       image = EXCLUDED.image,
       body = EXCLUDED.body`,
    [
      chain,
      unit,
      body.policyId ?? "",
      body.assetName ?? "",
      body.quantity ?? null,
      typeof body.complete === "boolean" ? body.complete : null,
      body.fetchedAt ?? Date.now(),
      typeof body.createdAtSlot === "number" ? body.createdAtSlot : null,
      body.name ?? null,
      body.image ?? null,
      JSON.stringify(body),
    ],
  );
}

export async function fetchAssetMeta(unit: string, chain?: ChainId): Promise<AssetMetaDoc | null> {
  if (!databaseConfigured()) return null;
  const desk = resolveChain(chain);
  const result = await query<AssetRow>(
    `SELECT body FROM assets WHERE chain = $1 AND unit = $2`,
    [desk, catalogLocalId(unit)],
  );
  const row = result.rows[0];
  if (!row) return null;
  const data = assetDoc(row, desk);
  return resolveChain(data.chain) === desk ? data : null;
}

export async function fetchAssetMetas(units: string[], chain?: ChainId): Promise<Map<string, AssetMetaDoc>> {
  const out = new Map<string, AssetMetaDoc>();
  if (!databaseConfigured() || units.length === 0) return out;
  const desk = resolveChain(chain);
  const local = [...new Set(units.map((unit) => catalogLocalId(unit)).filter(Boolean))];
  const result = await query<AssetRow>(
    `SELECT body FROM assets WHERE chain = $1 AND unit = ANY($2::text[])`,
    [desk, local],
  );
  for (const row of result.rows) {
    const data = assetDoc(row, desk);
    out.set(catalogLocalId(data.unit).toLowerCase(), data);
  }
  return out;
}

export async function persistAssetMeta(
  unit: string,
  meta: AssetMetadata & {
    chain?: ChainId;
    policyId?: string;
    assetName?: string;
    quantity?: string;
    complete?: boolean;
    createdAtSlot?: number;
  },
): Promise<void> {
  if (!databaseConfigured()) return;
  const chain = resolveChain(meta.chain);
  const local = catalogLocalId(unit);
  const parts = chain === "cardano" ? splitCardanoUnit(local) : { policyId: meta.policyId ?? "", assetName: meta.assetName ?? "" };
  const kind = assetKindFromQuantity(meta.quantity);
  const doc: AssetMetaDoc = jsonClone({
    ...meta,
    unit: local,
    chain,
    policyId: meta.policyId ?? parts.policyId,
    assetName: meta.assetName ?? parts.assetName,
    fetchedAt: Date.now(),
    ...(kind === "token" ? { decimals: tokenDecimalsOrDefault(meta.decimals) } : {}),
  });
  if (kind !== "token") delete doc.decimals;
  await upsertAsset(doc);
}

export async function fetchLatestMintImage(policyId: string, chain?: ChainId): Promise<string> {
  const rows = await fetchAssetsByPolicy(policyId, 32, chain);
  return latestMintImageFromAssets(rows);
}

export async function fetchAssetsByPolicy(policyId: string, limit = 2_000, chain?: ChainId): Promise<AssetMetaDoc[]> {
  if (!databaseConfigured()) return [];
  const desk = chain ? resolveChain(chain) : undefined;
  const local = catalogLocalId(policyId);
  const result = desk
    ? await query<AssetRow>(
        `SELECT body FROM assets WHERE chain = $1 AND policy_id = $2 ORDER BY fetched_at DESC LIMIT $3`,
        [desk, local, limit],
      )
    : await query<AssetRow>(
        `SELECT body FROM assets WHERE policy_id = $1 ORDER BY fetched_at DESC LIMIT $2`,
        [local, limit],
      );
  return onChain(
    result.rows.map((row) => assetDoc(row, desk ?? resolveChain(row.body.chain))),
    desk,
  );
}

export async function countAssetsByPolicy(policyId: string, chain?: ChainId): Promise<number> {
  if (!databaseConfigured()) return 0;
  const desk = chain ? resolveChain(chain) : undefined;
  const local = catalogLocalId(policyId);
  const result = desk
    ? await query<{ count: string }>(
        `SELECT count(*)::text AS count FROM assets WHERE chain = $1 AND policy_id = $2`,
        [desk, local],
      )
    : await query<{ count: string }>(
        `SELECT count(*)::text AS count FROM assets WHERE policy_id = $1`,
        [local],
      );
  return asNumber(result.rows[0]?.count);
}

export async function fetchPolicyAssetRows(policyId: string, chain?: ChainId): Promise<PolicyAssetRow[]> {
  if (!databaseConfigured()) return [];
  const desk = resolveChain(chain);
  const local = catalogLocalId(policyId);
  const result = await query<{
    asset_name: string | null;
    name: string | null;
    unit: string | null;
    image: string | null;
    quantity: string | null;
    created_at_slot: string | null;
    fetched_at: string | null;
    complete: string | null;
  }>(
    `SELECT body->>'assetName' AS asset_name,
            body->>'name' AS name,
            body->>'unit' AS unit,
            body->>'image' AS image,
            body->>'quantity' AS quantity,
            body->>'createdAtSlot' AS created_at_slot,
            body->>'fetchedAt' AS fetched_at,
            body->>'complete' AS complete
     FROM assets WHERE chain = $1 AND policy_id = $2`,
    [desk, local],
  );
  return result.rows.flatMap((row) => {
    const assetName = row.asset_name?.trim();
    if (!assetName) return [];
    const createdAtSlot = Number(row.created_at_slot);
    const fetchedAt = Number(row.fetched_at);
    return [
      {
        assetName,
        name: row.name?.trim() || undefined,
        unit: row.unit?.trim() || undefined,
        image: row.image?.trim() || undefined,
        quantity: row.quantity?.trim() || undefined,
        createdAtSlot: row.created_at_slot && Number.isFinite(createdAtSlot) ? createdAtSlot : undefined,
        fetchedAt: row.fetched_at && Number.isFinite(fetchedAt) ? fetchedAt : undefined,
        complete: row.complete === "true" ? true : undefined,
      },
    ];
  });
}

export async function fetchAssetsByName(text: string, limit = 8, chain?: ChainId): Promise<AssetMetaDoc[]> {
  if (!databaseConfigured()) return [];
  const needle = text.trim().slice(0, 80);
  if (needle.length < 2) return [];
  const desk = resolveChain(chain);
  const like = `%${needle.replace(/[%_\\]/g, "\\$&")}%`;
  const result = await query<AssetRow>(
    `SELECT body FROM assets
     WHERE chain = $1 AND name ILIKE $2 ESCAPE '\\'
     ORDER BY name
     LIMIT $3`,
    [desk, like, limit],
  );
  const seen = new Set<string>();
  const out: AssetMetaDoc[] = [];
  for (const row of result.rows) {
    const data = assetDoc(row, desk);
    if (data.chain !== desk || seen.has(data.unit)) continue;
    seen.add(data.unit);
    out.push(data);
    if (out.length >= limit) break;
  }
  return out;
}

export async function fetchAssetsByUnitPrefix(prefix: string, limit = 8, chain?: ChainId): Promise<AssetMetaDoc[]> {
  const id = catalogLocalId(prefix);
  if (!/^[0-9a-f]{8,184}$/.test(id) || !databaseConfigured()) return [];
  const desk = resolveChain(chain);
  const result = await query<AssetRow>(
    `SELECT body FROM assets WHERE chain = $1 AND unit LIKE $2 || '%' ORDER BY unit LIMIT $3`,
    [desk, id, limit],
  );
  const seen = new Set<string>();
  const out: AssetMetaDoc[] = [];
  for (const row of result.rows) {
    const data = assetDoc(row, desk);
    if (data.chain !== desk || seen.has(data.unit)) continue;
    seen.add(data.unit);
    out.push(data);
    if (out.length >= limit) break;
  }
  return out;
}
