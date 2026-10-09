import { databaseConfigured, query } from "./pool.ts";
import type { MediaRecord } from "./types.ts";

export async function persistMediaObject(id: string, record: MediaRecord): Promise<void> {
  if (!databaseConfigured()) return;
  const bytes = record.bytes && record.bytes.byteLength > 0 ? Buffer.from(record.bytes) : null;
  await query(
    `INSERT INTO media (id, content_type, bytes) VALUES ($1, $2, $3)
     ON CONFLICT (id) DO UPDATE SET
       content_type = EXCLUDED.content_type,
       bytes = COALESCE(EXCLUDED.bytes, media.bytes)`,
    [id, record.contentType, bytes],
  );
}

export async function fetchMediaObject(id: string): Promise<MediaRecord | null> {
  if (!databaseConfigured()) return null;
  const result = await query<{ content_type: string; bytes: Buffer | null }>(
    `SELECT content_type, bytes FROM media WHERE id = $1`,
    [id],
  );
  const row = result.rows[0];
  if (!row) return null;
  return {
    contentType: row.content_type,
    ...(row.bytes ? { bytes: new Uint8Array(row.bytes) } : {}),
  };
}

export async function countMedia(): Promise<number> {
  if (!databaseConfigured()) return 0;
  const result = await query<{ count: string }>(`SELECT count(*)::text AS count FROM media`);
  return Number(result.rows[0]?.count ?? 0);
}
