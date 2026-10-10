import { readdirSync, readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import { databaseConfigured, query, withTx } from "./pool.ts";

export function migrationsDir(): string {
  if (process.env.MIGRATIONS_DIR) return process.env.MIGRATIONS_DIR;
  return join(dirname(fileURLToPath(import.meta.url)), "../../migrations");
}

export async function migrate(): Promise<string[]> {
  if (!databaseConfigured()) throw new Error("DATABASE_URL is not set");
  const dir = migrationsDir();
  const files = readdirSync(dir)
    .filter((name) => name.endsWith(".sql"))
    .sort();
  const applied: string[] = [];
  for (const file of files) {
    const id = file.replace(/\.sql$/, "");
    const already = await query<{ id: string }>(
      `SELECT id FROM schema_migrations WHERE id = $1`,
      [id],
    ).catch((error: unknown) => {
      const code = typeof error === "object" && error && "code" in error ? String(error.code) : "";
      if (code !== "42P01") throw error;
      return { rows: [] as Array<{ id: string }> };
    });
    if (already.rows.length > 0) continue;
    const sql = readFileSync(join(dir, file), "utf8");
    await withTx(async (client) => {
      await client.query(sql);
      await client.query(`INSERT INTO schema_migrations (id) VALUES ($1) ON CONFLICT (id) DO NOTHING`, [id]);
    });
    applied.push(id);
  }
  return applied;
}
