import type { ChainId, Listing, MarketEvent, Offer, Sale } from "@aggro/types";
import { catalogLocalId, countCatalogNfts, listingHasAsk, resolveChain } from "@aggro/types";
import { identityCount } from "../catalog-sync.ts";
import { asNumber, databaseConfigured, query } from "./pool.ts";
import { fetchPolicyAssetRows } from "./assets.ts";
import { persistCollectionDerived } from "./catalog.ts";
import {
  jsonClone,
  listingFromDoc,
  marketEventDocFrom,
  marketEventFromDoc,
  offerDocFrom,
  offerFromDoc,
  onChain,
  saleDocFrom,
  saleFromDoc,
  sortListings,
  sortSales,
  type ListingDoc,
  type MarketEventDoc,
  type OfferDoc,
  type SaleDoc,
  type TimestampBackfillStats,
} from "./types.ts";

type BodyRow<T> = { chain: string; id: string; body: T };

async function upsertListing(doc: ListingDoc): Promise<void> {
  const chain = resolveChain(doc.chain);
  const body = jsonClone({ ...doc, chain });
  await query(
    `INSERT INTO listings (
       chain, id, collection_policy_id, unit, seller, seller_stake, price_num, listed_at_ms, needs_meta, run_id, body
     ) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11::jsonb)
     ON CONFLICT (chain, id) DO UPDATE SET
       collection_policy_id = EXCLUDED.collection_policy_id,
       unit = EXCLUDED.unit,
       seller = EXCLUDED.seller,
       seller_stake = EXCLUDED.seller_stake,
       price_num = EXCLUDED.price_num,
       listed_at_ms = EXCLUDED.listed_at_ms,
       needs_meta = EXCLUDED.needs_meta,
       run_id = EXCLUDED.run_id,
       body = EXCLUDED.body`,
    [
      chain,
      doc.id,
      catalogLocalId(doc.collectionPolicyId),
      catalogLocalId(doc.unit),
      doc.seller ?? "",
      doc.sellerStake ?? null,
      doc.priceNum ?? 0,
      doc.listedAtMs ?? 0,
      Boolean(doc.needsMeta),
      doc.runId ?? "",
      JSON.stringify(body),
    ],
  );
}

async function upsertOffer(doc: OfferDoc): Promise<void> {
  const chain = resolveChain(doc.chain);
  const body = jsonClone({ ...doc, chain });
  await query(
    `INSERT INTO offers (chain, id, policy_id, unit, kind, run_id, amount_lovelace, body)
     VALUES ($1,$2,$3,$4,$5,$6,$7,$8::jsonb)
     ON CONFLICT (chain, id) DO UPDATE SET
       policy_id = EXCLUDED.policy_id,
       unit = EXCLUDED.unit,
       kind = EXCLUDED.kind,
       run_id = EXCLUDED.run_id,
       amount_lovelace = EXCLUDED.amount_lovelace,
       body = EXCLUDED.body`,
    [
      chain,
      doc.id,
      catalogLocalId(doc.policyId),
      doc.unit ?? "",
      doc.kind,
      doc.runId ?? "",
      doc.amountLovelace ?? "0",
      JSON.stringify(body),
    ],
  );
}

async function upsertSale(doc: SaleDoc): Promise<void> {
  const chain = resolveChain(doc.chain);
  const body = jsonClone({ ...doc, chain });
  await query(
    `INSERT INTO sales (chain, id, collection_policy_id, unit, sold_at_ms, price_lovelace, body)
     VALUES ($1,$2,$3,$4,$5,$6,$7::jsonb)
     ON CONFLICT (chain, id) DO UPDATE SET
       collection_policy_id = EXCLUDED.collection_policy_id,
       unit = EXCLUDED.unit,
       sold_at_ms = EXCLUDED.sold_at_ms,
       price_lovelace = EXCLUDED.price_lovelace,
       body = EXCLUDED.body`,
    [
      chain,
      doc.id,
      catalogLocalId(doc.collectionPolicyId),
      catalogLocalId(doc.unit),
      doc.soldAtMs ?? 0,
      doc.priceLovelace ?? "0",
      JSON.stringify(body),
    ],
  );
}

async function upsertEvent(doc: MarketEventDoc): Promise<void> {
  const chain = resolveChain(doc.chain);
  const body = jsonClone({ ...doc, chain });
  await query(
    `INSERT INTO activity (chain, id, policy_id, unit, at_ms, kind, body)
     VALUES ($1,$2,$3,$4,$5,$6,$7::jsonb)
     ON CONFLICT (chain, id) DO UPDATE SET
       policy_id = EXCLUDED.policy_id,
       unit = EXCLUDED.unit,
       at_ms = EXCLUDED.at_ms,
       kind = EXCLUDED.kind,
       body = EXCLUDED.body`,
    [chain, doc.id, catalogLocalId(doc.policyId), doc.unit ?? null, doc.atMs ?? 0, doc.kind, JSON.stringify(body)],
  );
}

export async function persistListings(docs: ListingDoc[]): Promise<number> {
  if (!databaseConfigured() || docs.length === 0) return 0;
  for (const doc of docs) await upsertListing(doc);
  return docs.length;
}

export async function persistOffers(offers: Offer[], runId: string): Promise<number> {
  if (!databaseConfigured() || offers.length === 0) return 0;
  const docs = offers.map((offer) => offerDocFrom(offer, runId));
  for (const doc of docs) await upsertOffer(doc);
  return docs.length;
}

export async function persistSales(sales: Sale[]): Promise<number> {
  if (!databaseConfigured() || sales.length === 0) return 0;
  const docs = sales.map(saleDocFrom);
  for (const doc of docs) await upsertSale(doc);
  return docs.length;
}

export async function salesNotStored(sales: Sale[]): Promise<Sale[]> {
  if (!databaseConfigured() || sales.length === 0) return sales;
  const missing: Sale[] = [];
  for (const sale of sales) {
    const chain = resolveChain(sale.chain);
    const found = await query(
      `SELECT 1 FROM sales WHERE chain = $1 AND id = $2`,
      [chain, sale.id],
    );
    if (found.rowCount === 0) missing.push(sale);
  }
  return missing;
}

export async function persistMarketEvents(events: MarketEvent[]): Promise<number> {
  if (!databaseConfigured() || events.length === 0) return 0;
  const unique = [...new Map(events.map((event) => [event.id, event])).values()];
  for (const event of unique) await upsertEvent(marketEventDocFrom(event));
  return unique.length;
}

export async function fetchRecentMarketEvents(limit = 1_000): Promise<MarketEvent[]> {
  if (!databaseConfigured()) return [];
  const result = await query<BodyRow<MarketEventDoc>>(
    `SELECT chain, id, body FROM activity ORDER BY at_ms DESC LIMIT $1`,
    [limit],
  );
  return result.rows.map((row) => marketEventFromDoc(row.body));
}

export async function fetchMarketEvents(policyId: string, limit = 1_000, chain?: ChainId): Promise<MarketEvent[]> {
  if (!databaseConfigured()) return [];
  const desk = chain ? resolveChain(chain) : undefined;
  const local = catalogLocalId(policyId);
  const result = desk
    ? await query<BodyRow<MarketEventDoc>>(
        `SELECT chain, id, body FROM activity WHERE chain = $1 AND policy_id = $2 ORDER BY at_ms DESC LIMIT $3`,
        [desk, local, limit],
      )
    : await query<BodyRow<MarketEventDoc>>(
        `SELECT chain, id, body FROM activity WHERE policy_id = $1 ORDER BY at_ms DESC LIMIT $2`,
        [local, limit],
      );
  return onChain(result.rows.map((row) => marketEventFromDoc(row.body)), desk);
}

export async function deleteListings(ids: string[], chain?: ChainId): Promise<number> {
  if (!databaseConfigured() || ids.length === 0) return 0;
  const desk = resolveChain(chain);
  const result = await query(`DELETE FROM listings WHERE chain = $1 AND id = ANY($2::text[])`, [desk, ids]);
  return result.rowCount ?? 0;
}

export async function deleteOffers(ids: string[], chain?: ChainId): Promise<number> {
  if (!databaseConfigured() || ids.length === 0) return 0;
  const desk = resolveChain(chain);
  const result = await query(`DELETE FROM offers WHERE chain = $1 AND id = ANY($2::text[])`, [desk, ids]);
  return result.rowCount ?? 0;
}

export async function fetchListing(id: string, chain?: ChainId): Promise<ListingDoc | null> {
  if (!databaseConfigured()) return null;
  const desk = resolveChain(chain);
  const result = await query<BodyRow<ListingDoc>>(
    `SELECT chain, id, body FROM listings WHERE chain = $1 AND id = $2`,
    [desk, id],
  );
  return result.rows[0]?.body ?? null;
}

export async function fetchListingDocs(ids: string[], chain?: ChainId): Promise<Map<string, ListingDoc>> {
  const out = new Map<string, ListingDoc>();
  if (!databaseConfigured() || ids.length === 0) return out;
  const desk = resolveChain(chain);
  const result = await query<BodyRow<ListingDoc>>(
    `SELECT chain, id, body FROM listings WHERE chain = $1 AND id = ANY($2::text[])`,
    [desk, ids],
  );
  for (const row of result.rows) out.set(row.body.id, row.body);
  return out;
}

export async function fetchRecentListings(limit: number, chain?: ChainId): Promise<Listing[]> {
  if (!databaseConfigured()) return [];
  const desk = chain ? resolveChain(chain) : undefined;
  const result = desk
    ? await query<BodyRow<ListingDoc>>(
        `SELECT chain, id, body FROM listings WHERE chain = $1 ORDER BY listed_at_ms DESC LIMIT $2`,
        [desk, limit],
      )
    : await query<BodyRow<ListingDoc>>(
        `SELECT chain, id, body FROM listings ORDER BY listed_at_ms DESC LIMIT $1`,
        [limit],
      );
  return onChain(result.rows.map((row) => listingFromDoc(row.body)), desk);
}

export async function fetchListingsByPolicy(policyId: string, limit = 1_000, chain?: ChainId): Promise<Listing[]> {
  if (!databaseConfigured()) return [];
  const desk = chain ? resolveChain(chain) : undefined;
  const local = catalogLocalId(policyId);
  const result = desk
    ? await query<BodyRow<ListingDoc>>(
        `SELECT chain, id, body FROM listings WHERE chain = $1 AND collection_policy_id = $2 ORDER BY listed_at_ms DESC LIMIT $3`,
        [desk, local, limit],
      )
    : await query<BodyRow<ListingDoc>>(
        `SELECT chain, id, body FROM listings WHERE collection_policy_id = $1 ORDER BY listed_at_ms DESC LIMIT $2`,
        [local, limit],
      );
  return sortListings(onChain(result.rows.map((row) => listingFromDoc(row.body)), desk));
}

export async function fetchListingsByUnits(units: string[], chain?: ChainId): Promise<Listing[]> {
  if (!databaseConfigured() || units.length === 0) return [];
  const desk = chain ? resolveChain(chain) : undefined;
  const local = [...new Set(units.map((unit) => catalogLocalId(unit)).filter(Boolean))];
  const result = await query<BodyRow<ListingDoc>>(
    `SELECT chain, id, body FROM listings WHERE unit = ANY($1::text[]) AND ($2::text IS NULL OR chain = $2)`,
    [local, desk ?? null],
  );
  return onChain(result.rows.map((row) => listingFromDoc(row.body)), desk);
}

export async function fetchListingsByUnit(unit: string, chain?: ChainId): Promise<Listing[]> {
  return fetchListingsByUnits([unit], chain);
}

export async function fetchListingsBySeller(seller: string, limit = 500): Promise<Listing[]> {
  if (!databaseConfigured()) return [];
  const result = await query<BodyRow<ListingDoc>>(
    `SELECT chain, id, body FROM listings WHERE seller = $1 LIMIT $2`,
    [seller, limit],
  );
  return sortListings(result.rows.map((row) => listingFromDoc(row.body)));
}

export async function fetchListingsByStake(stake: string, limit = 500): Promise<Listing[]> {
  if (!databaseConfigured()) return [];
  const result = await query<BodyRow<ListingDoc>>(
    `SELECT chain, id, body FROM listings WHERE seller_stake = $1 LIMIT $2`,
    [stake, limit],
  );
  return sortListings(result.rows.map((row) => listingFromDoc(row.body)));
}

export async function fetchListingsNeedingMeta(limit: number, chain?: ChainId): Promise<ListingDoc[]> {
  if (!databaseConfigured()) return [];
  const desk = chain ? resolveChain(chain) : undefined;
  const result = desk
    ? await query<BodyRow<ListingDoc>>(
        `SELECT chain, id, body FROM listings WHERE needs_meta = true AND chain = $1 LIMIT $2`,
        [desk, limit],
      )
    : await query<BodyRow<ListingDoc>>(
        `SELECT chain, id, body FROM listings WHERE needs_meta = true LIMIT $1`,
        [limit],
      );
  return onChain(result.rows.map((row) => row.body), desk);
}

export async function fetchListingsWithOtherRunId(runId: string, limit: number, chain?: ChainId): Promise<ListingDoc[]> {
  if (!databaseConfigured()) return [];
  const desk = chain ? resolveChain(chain) : undefined;
  const result = desk
    ? await query<BodyRow<ListingDoc>>(
        `SELECT chain, id, body FROM listings WHERE chain = $1 AND run_id <> $2 LIMIT $3`,
        [desk, runId, limit],
      )
    : await query<BodyRow<ListingDoc>>(
        `SELECT chain, id, body FROM listings WHERE run_id <> $1 LIMIT $2`,
        [runId, limit],
      );
  return onChain(result.rows.map((row) => row.body), desk);
}

export async function fetchRecentOffers(limit: number, chain?: ChainId): Promise<Offer[]> {
  if (!databaseConfigured()) return [];
  const desk = chain ? resolveChain(chain) : undefined;
  const result = desk
    ? await query<BodyRow<OfferDoc>>(`SELECT chain, id, body FROM offers WHERE chain = $1 LIMIT $2`, [desk, limit])
    : await query<BodyRow<OfferDoc>>(`SELECT chain, id, body FROM offers LIMIT $1`, [limit]);
  return onChain(result.rows.map((row) => offerFromDoc(row.body)), desk);
}

export async function fetchOffersByPolicy(policyId: string, limit = 1_000, chain?: ChainId): Promise<Offer[]> {
  if (!databaseConfigured()) return [];
  const desk = chain ? resolveChain(chain) : undefined;
  const local = catalogLocalId(policyId);
  const result = desk
    ? await query<BodyRow<OfferDoc>>(
        `SELECT chain, id, body FROM offers WHERE chain = $1 AND policy_id = $2 LIMIT $3`,
        [desk, local, limit],
      )
    : await query<BodyRow<OfferDoc>>(
        `SELECT chain, id, body FROM offers WHERE policy_id = $1 LIMIT $2`,
        [local, limit],
      );
  return onChain(result.rows.map((row) => offerFromDoc(row.body)), desk);
}

export async function fetchOffersByUnit(unit: string, chain?: ChainId): Promise<Offer[]> {
  if (!databaseConfigured()) return [];
  const desk = chain ? resolveChain(chain) : undefined;
  const local = catalogLocalId(unit);
  const result = desk
    ? await query<BodyRow<OfferDoc>>(
        `SELECT chain, id, body FROM offers WHERE chain = $1 AND unit = $2`,
        [desk, local],
      )
    : await query<BodyRow<OfferDoc>>(`SELECT chain, id, body FROM offers WHERE unit = $1`, [local]);
  return onChain(result.rows.map((row) => offerFromDoc(row.body)), desk);
}

export async function fetchOffersWithOtherRunId(runId: string, limit: number, chain?: ChainId): Promise<OfferDoc[]> {
  if (!databaseConfigured()) return [];
  const desk = chain ? resolveChain(chain) : undefined;
  const result = desk
    ? await query<BodyRow<OfferDoc>>(
        `SELECT chain, id, body FROM offers WHERE chain = $1 AND run_id <> $2 LIMIT $3`,
        [desk, runId, limit],
      )
    : await query<BodyRow<OfferDoc>>(
        `SELECT chain, id, body FROM offers WHERE run_id <> $1 LIMIT $2`,
        [runId, limit],
      );
  return onChain(result.rows.map((row) => row.body), desk);
}

export async function sumOfferLovelace(chain?: ChainId): Promise<string> {
  if (!databaseConfigured()) return "0";
  const desk = chain ? resolveChain(chain) : undefined;
  const result = await query<{ total: string }>(
    `SELECT COALESCE(SUM(CASE WHEN amount_lovelace ~ '^[0-9]+$' THEN amount_lovelace::numeric ELSE 0 END), 0)::text AS total
     FROM offers WHERE ($1::text IS NULL OR chain = $1)`,
    [desk ?? null],
  );
  return result.rows[0]?.total ?? "0";
}

export async function fetchSalesSince(sinceMs: number, limit = 10_000, chain?: ChainId): Promise<Sale[]> {
  if (!databaseConfigured()) return [];
  const desk = chain ? resolveChain(chain) : undefined;
  const result = desk
    ? await query<BodyRow<SaleDoc>>(
        `SELECT chain, id, body FROM sales WHERE chain = $1 AND sold_at_ms >= $2 ORDER BY sold_at_ms DESC LIMIT $3`,
        [desk, sinceMs, limit],
      )
    : await query<BodyRow<SaleDoc>>(
        `SELECT chain, id, body FROM sales WHERE sold_at_ms >= $1 ORDER BY sold_at_ms DESC LIMIT $2`,
        [sinceMs, limit],
      );
  return onChain(result.rows.map((row) => saleFromDoc(row.body)), desk);
}

export async function fetchRecentSales(limit: number, chain?: ChainId): Promise<Sale[]> {
  if (!databaseConfigured()) return [];
  const desk = chain ? resolveChain(chain) : undefined;
  const result = desk
    ? await query<BodyRow<SaleDoc>>(
        `SELECT chain, id, body FROM sales WHERE chain = $1 ORDER BY sold_at_ms DESC LIMIT $2`,
        [desk, limit],
      )
    : await query<BodyRow<SaleDoc>>(
        `SELECT chain, id, body FROM sales ORDER BY sold_at_ms DESC LIMIT $1`,
        [limit],
      );
  return onChain(result.rows.map((row) => saleFromDoc(row.body)), desk);
}

export async function fetchSalesByPolicy(policyId: string, limit = 1_000, chain?: ChainId): Promise<Sale[]> {
  if (!databaseConfigured()) return [];
  const desk = chain ? resolveChain(chain) : undefined;
  const local = catalogLocalId(policyId);
  const result = desk
    ? await query<BodyRow<SaleDoc>>(
        `SELECT chain, id, body FROM sales WHERE chain = $1 AND collection_policy_id = $2 LIMIT $3`,
        [desk, local, limit],
      )
    : await query<BodyRow<SaleDoc>>(
        `SELECT chain, id, body FROM sales WHERE collection_policy_id = $1 LIMIT $2`,
        [local, limit],
      );
  return sortSales(onChain(result.rows.map((row) => saleFromDoc(row.body)), desk));
}

export async function fetchMarketActivityStamps(chain?: ChainId): Promise<{ listed: number; sold: number }> {
  if (!databaseConfigured()) return { listed: 0, sold: 0 };
  const desk = resolveChain(chain);
  const [listed, sold] = await Promise.all([
    query<{ n: string }>(
      `SELECT COALESCE(MAX(listed_at_ms), 0)::text AS n FROM listings WHERE chain = $1`,
      [desk],
    ),
    query<{ n: string }>(
      `SELECT COALESCE(MAX(sold_at_ms), 0)::text AS n FROM sales WHERE chain = $1`,
      [desk],
    ),
  ]);
  return { listed: asNumber(listed.rows[0]?.n), sold: asNumber(sold.rows[0]?.n) };
}

export async function fetchSalesByUnit(unit: string, chain?: ChainId, limit = 200): Promise<Sale[]> {
  if (!databaseConfigured()) return [];
  const desk = chain ? resolveChain(chain) : undefined;
  const local = catalogLocalId(unit);
  const cap = Number.isFinite(limit) && limit > 0 ? Math.floor(limit) : 200;
  const result = desk
    ? await query<BodyRow<SaleDoc>>(
        `SELECT chain, id, body FROM sales WHERE chain = $1 AND unit = $2 ORDER BY sold_at_ms DESC LIMIT $3`,
        [desk, local, cap],
      )
    : await query<BodyRow<SaleDoc>>(
        `SELECT chain, id, body FROM sales WHERE unit = $1 ORDER BY sold_at_ms DESC LIMIT $2`,
        [local, cap],
      );
  return sortSales(onChain(result.rows.map((row) => saleFromDoc(row.body)), desk));
}

export async function fetchFloorListing(policyId: string, chain?: ChainId): Promise<Listing | null> {
  if (!databaseConfigured()) return null;
  const desk = resolveChain(chain);
  const local = catalogLocalId(policyId);
  const result = await query<BodyRow<ListingDoc>>(
    `SELECT chain, id, body FROM listings
     WHERE chain = $1 AND collection_policy_id = $2 AND price_num > 0
     ORDER BY price_num ASC
     LIMIT 1`,
    [desk, local],
  );
  const listing = result.rows[0]?.body;
  return listing && listingHasAsk(listing) ? onChain([listingFromDoc(listing)], desk)[0] ?? null : null;
}

export async function addCollectionVolume(
  policyId: string,
  priceLovelace: string,
  chain?: ChainId,
): Promise<void> {
  if (!databaseConfigured()) return;
  if (!/^[0-9]+$/.test(priceLovelace)) return;
  const desk = resolveChain(chain);
  const local = catalogLocalId(policyId);
  await query(
    `WITH next AS (
       SELECT (
         CASE WHEN volume_lovelace ~ '^[0-9]+$' THEN volume_lovelace::numeric ELSE 0 END + $3::numeric
       )::text AS volume
       FROM collections
       WHERE chain = $1 AND policy_id = $2
     )
     UPDATE collections AS c
     SET volume_lovelace = next.volume,
         body = jsonb_set(c.body, '{volumeLovelace}', to_jsonb(next.volume), true),
         updated_at = now()
     FROM next
     WHERE c.chain = $1 AND c.policy_id = $2`,
    [desk, local, priceLovelace],
  );
}

export async function sumCollectionVolume(policyId: string, chain?: ChainId): Promise<string> {
  if (!databaseConfigured()) return "0";
  const desk = resolveChain(chain);
  const local = catalogLocalId(policyId);
  const result = await query<{ sum: string }>(
    `SELECT COALESCE(SUM(CASE WHEN price_lovelace ~ '^[0-9]+$' THEN price_lovelace::numeric ELSE 0 END), 0)::text AS sum
     FROM sales WHERE chain = $1 AND collection_policy_id = $2`,
    [desk, local],
  );
  return result.rows[0]?.sum ?? "0";
}

export async function refreshCollectionFloor(policyId: string, chain?: ChainId): Promise<void> {
  const floor = await fetchFloorListing(policyId, chain);
  await persistCollectionDerived(policyId, { floorLovelace: floor?.priceLovelace }, chain);
}

export async function refreshCollectionFloors(policyIds: Iterable<string>, chain?: ChainId): Promise<void> {
  const unique = [...new Set(policyIds)];
  await Promise.all(unique.map((policyId) => refreshCollectionFloor(policyId, chain)));
}

export async function refreshCollectionVolume(policyId: string, chain?: ChainId): Promise<void> {
  const volumeLovelace = await sumCollectionVolume(policyId, chain);
  await persistCollectionDerived(policyId, { volumeLovelace }, chain);
}

export async function refreshStoredCollectionCounts(policyId: string, chain?: ChainId): Promise<void> {
  const rows = await fetchPolicyAssetRows(policyId, chain);
  const local = catalogLocalId(policyId);
  const units = rows.map((row) => `${local}${row.assetName}`);
  await persistCollectionDerived(
    policyId,
    {
      assetCount: identityCount(units),
      onChainAssetCount: rows.length,
      nftCount: countCatalogNfts(rows.map((row) => ({ assetName: row.assetName, quantity: row.quantity }))),
    },
    chain,
  );
}

export async function countDocs(name: "listings" | "offers" | "sales", chain?: ChainId): Promise<number> {
  if (!databaseConfigured()) return 0;
  const desk = chain ? resolveChain(chain) : undefined;
  const table = name;
  const result = desk
    ? await query<{ count: string }>(`SELECT count(*)::text AS count FROM ${table} WHERE chain = $1`, [desk])
    : await query<{ count: string }>(`SELECT count(*)::text AS count FROM ${table}`);
  return asNumber(result.rows[0]?.count);
}

export async function countCollectionBids(chain?: ChainId): Promise<number> {
  if (!databaseConfigured()) return 0;
  const desk = chain ? resolveChain(chain) : undefined;
  const result = desk
    ? await query<{ count: string }>(
        `SELECT count(*)::text AS count FROM offers WHERE kind = 'collection' AND chain = $1`,
        [desk],
      )
    : await query<{ count: string }>(`SELECT count(*)::text AS count FROM offers WHERE kind = 'collection'`);
  return asNumber(result.rows[0]?.count);
}

export async function pageListingDocs(
  after: { chain: string; id: string } | null,
  limit: number,
): Promise<ListingDoc[]> {
  if (!databaseConfigured()) return [];
  const result = after
    ? await query<BodyRow<ListingDoc>>(
        `SELECT chain, id, body FROM listings
         WHERE (chain, id) > ($1, $2)
         ORDER BY chain, id
         LIMIT $3`,
        [after.chain, after.id, limit],
      )
    : await query<BodyRow<ListingDoc>>(
        `SELECT chain, id, body FROM listings ORDER BY chain, id LIMIT $1`,
        [limit],
      );
  return result.rows.map((row) => row.body);
}

export async function patchListingListedAtTimestamps(
  patches: Array<{ chain?: ChainId; id: string; listedAt: string; listedAtMs: number }>,
): Promise<number> {
  if (!databaseConfigured() || patches.length === 0) return 0;
  for (const patch of patches) {
    const chain = resolveChain(patch.chain);
    await query(
      `UPDATE listings SET
         listed_at_ms = $3,
         body = jsonb_set(jsonb_set(body, '{listedAt}', to_jsonb($2::text), true), '{listedAtMs}', to_jsonb($3::bigint), true)
       WHERE chain = $1 AND id = $4`,
      [chain, patch.listedAt, patch.listedAtMs, patch.id],
    );
  }
  return patches.length;
}

async function backfillTimestamp(
  table: "listings" | "sales",
  field: "listedAt" | "soldAt",
  msField: "listedAtMs" | "soldAtMs",
  dryRun: boolean,
): Promise<TimestampBackfillStats> {
  const stats: TimestampBackfillStats = { scanned: 0, updated: 0, skipped: 0 };
  if (!databaseConfigured()) return stats;
  let after: { chain: string; id: string } | null = null;
  const pageSize = 500;
  for (;;) {
    const result: { rows: Array<{ chain: string; id: string; body: Record<string, unknown> }> } = after
      ? await query(
          `SELECT chain, id, body FROM ${table} WHERE (chain, id) > ($1, $2) ORDER BY chain, id LIMIT $3`,
          [after.chain, after.id, pageSize],
        )
      : await query(`SELECT chain, id, body FROM ${table} ORDER BY chain, id LIMIT $1`, [pageSize]);
    if (result.rows.length === 0) break;
    for (const row of result.rows) {
      stats.scanned += 1;
      const data = row.body;
      if (typeof data[field] === "string" && data[field]) {
        stats.skipped += 1;
        continue;
      }
      const ms = data[msField];
      if (typeof ms !== "number" || !Number.isFinite(ms)) {
        stats.skipped += 1;
        continue;
      }
      const value = new Date(ms).toISOString();
      stats.updated += 1;
      if (!dryRun) {
        await query(
          `UPDATE ${table} SET body = jsonb_set(body, '{${field}}', to_jsonb($3::text), true)
           WHERE chain = $1 AND id = $2`,
          [row.chain, row.id, value],
        );
      }
    }
    const last = result.rows[result.rows.length - 1];
    if (!last || result.rows.length < pageSize) break;
    after = { chain: last.chain, id: last.id };
  }
  return stats;
}

export async function backfillListingListedAt(dryRun = false): Promise<TimestampBackfillStats> {
  return backfillTimestamp("listings", "listedAt", "listedAtMs", dryRun);
}

export async function backfillSaleSoldAt(dryRun = false): Promise<TimestampBackfillStats> {
  return backfillTimestamp("sales", "soldAt", "soldAtMs", dryRun);
}

export async function countTable(table: "listings" | "offers" | "sales" | "activity" | "assets"): Promise<number> {
  if (!databaseConfigured()) return 0;
  const result = await query<{ count: string }>(`SELECT count(*)::text AS count FROM ${table}`);
  return asNumber(result.rows[0]?.count);
}