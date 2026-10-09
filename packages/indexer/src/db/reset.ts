import { databaseConfigured, query } from "./pool.ts";

const TABLES = [
  "collections",
  "listings",
  "offers",
  "sales",
  "activity",
  "assets",
  "media",
  "index_sync_failures",
  "pipeline_runs",
  "block_cursors",
  "mint_discover",
  "index_cursors",
  "home_rollups",
  "policy_shards",
  "discover_addresses",
  "indexer_jobs",
] as const;

async function countOf(table: (typeof TABLES)[number]): Promise<number> {
  const result = await query<{ count: string }>(`SELECT count(*)::text AS count FROM ${table}`);
  return Number(result.rows[0]?.count ?? 0);
}

export async function clearFirebase(): Promise<{
  collections: number;
  listings: number;
  offers: number;
  sales: number;
  activity: number;
  assets: number;
  media: number;
  index: number;
  files: number;
}> {
  const empty = {
    collections: 0,
    listings: 0,
    offers: 0,
    sales: 0,
    activity: 0,
    assets: 0,
    media: 0,
    index: 0,
    files: 0,
  };
  if (!databaseConfigured()) return empty;
  const collections = await countOf("collections");
  const listings = await countOf("listings");
  const offers = await countOf("offers");
  const sales = await countOf("sales");
  const activity = await countOf("activity");
  const assets = await countOf("assets");
  const media = await countOf("media");
  const failures = await countOf("index_sync_failures");
  const runs = await countOf("pipeline_runs");
  const files = media;
  await query(`TRUNCATE TABLE ${TABLES.join(", ")} RESTART IDENTITY`);
  return {
    collections,
    listings,
    offers,
    sales,
    activity,
    assets,
    media,
    index: failures + runs,
    files,
  };
}
