import pg from "pg";

const { Pool } = pg;

export type SqlClient = pg.Pool | pg.PoolClient;

let pool: pg.Pool | null = null;

export function databaseConfigured(): boolean {
  return Boolean(process.env.DATABASE_URL);
}

function sslConfig(): pg.ConnectionConfig["ssl"] {
  const ca = process.env.DATABASE_SSL_CA?.replace(/\\n/g, "\n");
  if (!ca) return undefined;
  const servername = process.env.DATABASE_SSL_SERVERNAME?.trim();
  return {
    ca,
    rejectUnauthorized: true,
    ...(servername
      ? { servername }
      : { checkServerIdentity: () => undefined }),
  };
}

export function getPool(): pg.Pool {
  if (!databaseConfigured()) {
    throw new Error("DATABASE_URL is not set");
  }
  if (!pool) {
    const max = Number(process.env.PG_POOL_MAX ?? "1");
    const ssl = sslConfig();
    pool = new Pool({
      connectionString: process.env.DATABASE_URL,
      max: Number.isFinite(max) && max > 0 ? max : 1,
      idleTimeoutMillis: max > 1 ? 30_000 : 5_000,
      connectionTimeoutMillis: 10_000,
      ...(ssl ? { ssl } : {}),
    });
    const timeout = statementTimeoutMs();
    if (timeout) {
      // Direct Postgres keeps this for the session. Transaction-mode PgBouncer
      // discards it, so the pooler also sets the timeout on every server release.
      pool.on("connect", (client) => {
        client.query("SELECT set_config('statement_timeout', $1, false)", [timeout]).catch((error: unknown) => {
          console.error("statement_timeout", error);
        });
      });
    }
  }
  return pool;
}

function statementTimeoutMs(): string | null {
  const statementTimeout = Number(process.env.PG_STATEMENT_TIMEOUT_MS ?? "");
  if (!Number.isFinite(statementTimeout) || statementTimeout <= 0) return null;
  return String(Math.floor(statementTimeout));
}

async function beginWithTimeout(client: pg.PoolClient): Promise<void> {
  await client.query("BEGIN");
  const timeout = statementTimeoutMs();
  if (!timeout) return;
  await client.query("SELECT set_config('statement_timeout', $1, true)", [timeout]);
}

export async function withTx<T>(fn: (client: pg.PoolClient) => Promise<T>): Promise<T> {
  const client = await getPool().connect();
  try {
    await beginWithTimeout(client);
    const result = await fn(client);
    await client.query("COMMIT");
    return result;
  } catch (error) {
    await client.query("ROLLBACK");
    throw error;
  } finally {
    client.release();
  }
}

export async function query<T extends pg.QueryResultRow>(
  text: string,
  params: unknown[] = [],
  client?: SqlClient,
): Promise<pg.QueryResult<T>> {
  if (client || !statementTimeoutMs()) {
    const db = client ?? getPool();
    return db.query<T>(text, params);
  }
  const db = await getPool().connect();
  try {
    await beginWithTimeout(db);
    const result = await db.query<T>(text, params);
    await db.query("COMMIT");
    return result;
  } catch (error) {
    await db.query("ROLLBACK");
    throw error;
  } finally {
    db.release();
  }
}

export function asNumber(value: unknown, fallback = 0): number {
  if (typeof value === "number" && Number.isFinite(value)) return value;
  if (typeof value === "bigint") return Number(value);
  if (typeof value === "string" && value.trim() && Number.isFinite(Number(value))) {
    return Number(value);
  }
  return fallback;
}

export async function closePool(): Promise<void> {
  if (!pool) return;
  const current = pool;
  pool = null;
  await current.end();
}
