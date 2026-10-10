import {
  fetchBlockfrostDatumCbor,
  type BfAmount,
  type BfUtxo,
  type BlockfrostConfig,
} from "./blockfrost.ts";

export type KupoConfig = {
  baseUrl: string;
  apiKey?: string;
};

export type KupoValue = {
  coins: number | string;
  assets?: Record<string, number | string>;
};

export type KupoMatch = {
  transaction_id: string;
  output_index: number;
  address: string;
  value: KupoValue;
  datum_hash?: string | null;
  datum_type?: "inline" | "hash" | null;
  datum?: string | null;
  created_at?: { slot_no: number; header_hash: string };
  spent_at?: { slot_no: number; header_hash: string; transaction_id?: string } | null;
};

export type KupoMatchQuery = {
  unspent?: boolean;
  spent?: boolean;
  resolveHashes?: boolean;
  createdAfter?: number;
  createdBefore?: number;
  spentAfter?: number;
  spentBefore?: number;
};

const HEALTH_MS = 15_000;
const DATUM_MS = 15_000;
const MIN_SLOT = 1;
/** Initial try plus one retry after each delay (1s, 2s, 4s, 8s). */
export const KUPO_429_RETRY_DELAYS_MS = [1_000, 2_000, 4_000, 8_000] as const;

function envInt(name: string, fallback: number): number {
  const raw = process.env[name];
  if (raw == null || raw === "") return fallback;
  const parsed = Number.parseInt(raw, 10);
  return Number.isFinite(parsed) && parsed > 0 ? parsed : fallback;
}

/** Per-match HTTP timeout. Default 40s × ≤2 attempts fits the 150s coordinator budget. */
export const KUPO_MATCH_TIMEOUT_MS = envInt("KUPO_MATCH_TIMEOUT_MS", 40_000);
const MATCH_MS = KUPO_MATCH_TIMEOUT_MS;
/** Extra attempts after a timeout (0 = one try only; 1 = one retry). */
const KUPO_TIMEOUT_MAX_RETRIES = envInt("KUPO_TIMEOUT_MAX_RETRIES", 1);

let spentSupport: boolean | undefined;

export type SpentSupport = "yes" | "no" | "unknown";

/**
 * Demeter Kupo v2 often indexes unspent outputs only; spent queries 400.
 * A timeout or 5xx stays "unknown" so one blip does not disable activity for the process.
 */
export async function kupoSpentSupportState(cfg: KupoConfig): Promise<SpentSupport> {
  if (spentSupport === true) return "yes";
  if (spentSupport === false) return "no";
  try {
    const res = await kupoGetRaw(cfg, "/matches/*?spent", HEALTH_MS);
    if (res.ok) {
      spentSupport = true;
      return "yes";
    }
    if (res.status === 400 || res.status === 404) {
      spentSupport = false;
      return "no";
    }
    return "unknown";
  } catch {
    return "unknown";
  }
}

/** True only after Kupo accepts a spent query. Unknown and unsupported are both false. */
export async function kupoSpentSupported(cfg: KupoConfig): Promise<boolean> {
  return (await kupoSpentSupportState(cfg)) === "yes";
}

export function resetKupoSpentSupportCache(): void {
  spentSupport = undefined;
}

export function kupoConfig(env: NodeJS.ProcessEnv = process.env): KupoConfig | null {
  const raw = env.KUPO_URL?.trim();
  if (!raw) return null;
  const baseUrl = raw.replace(/\/+$/, "");
  const apiKey = env.KUPO_API_KEY?.trim() || undefined;
  return { baseUrl, apiKey };
}

export function unitFromKupoAssetKey(key: string): string {
  const dot = key.indexOf(".");
  if (dot < 0) return key;
  return `${key.slice(0, dot)}${key.slice(dot + 1)}`;
}

/** Kupo match pattern for one native asset (`policyId.assetName`). */
export function kupoAssetKey(unit: string): string {
  const local = unit.toLowerCase();
  if (local.length < 56) return local;
  return `${local.slice(0, 56)}.${local.slice(56)}`;
}

/** On-chain quantity for one unit inside a Kupo output. */
export function quantityFromMatch(unit: string, match: KupoMatch): string | undefined {
  const needle = unit.toLowerCase();
  for (const [key, qty] of Object.entries(match.value.assets ?? {})) {
    if (unitFromKupoAssetKey(key).toLowerCase() === needle) return String(qty);
  }
  return undefined;
}

/** Max unspent quantity across Kupo matches (token UTxOs often hold qty > 1). */
export function maxQuantityFromMatches(unit: string, matches: KupoMatch[]): string | undefined {
  let max: bigint | undefined;
  for (const match of matches) {
    const raw = quantityFromMatch(unit, match);
    if (raw == null) continue;
    try {
      const qty = BigInt(raw);
      if (max == null || qty > max) max = qty;
    } catch {
      // skip malformed rows
    }
  }
  return max?.toString();
}

export function amountFromKupoValue(value: KupoValue): BfAmount[] {
  const amount: BfAmount[] = [{ unit: "lovelace", quantity: String(value.coins ?? 0) }];
  for (const [key, qty] of Object.entries(value.assets ?? {})) {
    amount.push({ unit: unitFromKupoAssetKey(key), quantity: String(qty) });
  }
  return amount;
}

export function matchToBfUtxo(match: KupoMatch, datum?: string | null): BfUtxo {
  const inline = datum ?? match.datum ?? undefined;
  return {
    tx_hash: match.transaction_id,
    output_index: match.output_index,
    address: match.address,
    amount: amountFromKupoValue(match.value),
    data_hash: match.datum_hash ?? undefined,
    ...(inline ? { inline_datum: inline } : {}),
  };
}

export function sanitizeKupoQuery(query: KupoMatchQuery): KupoMatchQuery {
  const createdAfter =
    query.createdAfter != null && query.createdAfter >= MIN_SLOT ? query.createdAfter : undefined;
  const spentAfter =
    query.spentAfter != null && query.spentAfter >= MIN_SLOT ? query.spentAfter : undefined;
  const spentBefore =
    query.spentBefore != null && query.spentBefore > (spentAfter ?? 0) ? query.spentBefore : undefined;
  return {
    ...query,
    createdAfter,
    spentAfter,
    spentBefore,
  };
}

export function kupoMatchesQuery(query: KupoMatchQuery): string {
  const q = sanitizeKupoQuery(query);
  const parts: string[] = [];
  if (q.unspent) parts.push("unspent");
  if (q.spent) parts.push("spent");
  if (q.resolveHashes) parts.push("resolve_hashes");
  if (q.createdAfter != null) parts.push(`created_after=${q.createdAfter}`);
  if (q.createdBefore != null) parts.push(`created_before=${q.createdBefore}`);
  if (q.spentAfter != null) parts.push(`spent_after=${q.spentAfter}`);
  if (q.spentBefore != null) parts.push(`spent_before=${q.spentBefore}`);
  return parts.join("&");
}

export function kupoPolicyPattern(policyId: string): string {
  return `${policyId.toLowerCase()}.*`;
}

export function unitsFromMatches(matches: KupoMatch[], policyId?: string): string[] {
  const units = new Set<string>();
  const policy = policyId?.toLowerCase();
  for (const match of matches) {
    for (const [key] of Object.entries(match.value.assets ?? {})) {
      const unit = unitFromKupoAssetKey(key).toLowerCase();
      if (unit.length < 56) continue;
      if (policy && !unit.startsWith(policy)) continue;
      units.add(unit);
    }
  }
  return [...units];
}

function headers(cfg: KupoConfig): HeadersInit {
  const out: Record<string, string> = { Accept: "application/json" };
  if (cfg.apiKey) out["dmtr-api-key"] = cfg.apiKey;
  return out;
}

export type KupoMatchPage = {
  matches: KupoMatch[];
  etag?: string;
  notModified: boolean;
};

function sleepMs(ms: number): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, ms));
}

function isKupoRetryStatus(status: number): boolean {
  return status === 429 || status === 502 || status === 503 || status === 504;
}

async function kupoGetRaw(
  cfg: KupoConfig,
  path: string,
  timeoutMs: number,
  extraHeaders?: Record<string, string>,
): Promise<Response> {
  const maxStatusAttempts = 1 + KUPO_429_RETRY_DELAYS_MS.length;
  let timeoutAttempts = 0;
  for (let attempt = 0; attempt < maxStatusAttempts; attempt += 1) {
    if (attempt > 0) await sleepMs(KUPO_429_RETRY_DELAYS_MS[attempt - 1]!);
    try {
      const res = await fetch(`${cfg.baseUrl}${path}`, {
        headers: { ...headers(cfg), ...extraHeaders },
        cache: "no-store",
        signal: AbortSignal.timeout(timeoutMs),
      });
      if (isKupoRetryStatus(res.status) && attempt < maxStatusAttempts - 1) continue;
      return res;
    } catch (err) {
      if (isTimeoutLike(err)) {
        timeoutAttempts += 1;
        if (timeoutAttempts <= KUPO_TIMEOUT_MAX_RETRIES && attempt < maxStatusAttempts - 1) {
          continue;
        }
      }
      throw err;
    }
  }
  throw new Error(`Kupo ${path} retries exhausted`);
}

/** Integers past 2^53 are quoted so JSON.parse does not round asset quantities. */
export function quoteOversizedIntegers(text: string): string {
  return text.replace(/([:[\],]\s*)(-?\d{16,})(?=\s*[,}\]])/g, '$1"$2"');
}

function parseKupoJson(text: string): unknown {
  if (!text) return null;
  return JSON.parse(quoteOversizedIntegers(text)) as unknown;
}

async function kupoGet<T>(
  cfg: KupoConfig,
  path: string,
  empty: T,
  timeoutMs: number,
): Promise<T> {
  const res = await kupoGetRaw(cfg, path, timeoutMs);
  if (res.status === 404) return empty;
  if (!res.ok) {
    throw new Error(`Kupo ${path} ${res.status}`);
  }
  if (res.status === 204) return empty;
  const json = parseKupoJson(await res.text());
  if (json == null) return empty;
  return json as T;
}

export async function kupoHealth(cfg: KupoConfig): Promise<boolean> {
  try {
    const res = await fetch(`${cfg.baseUrl}/health`, {
      headers: headers(cfg),
      cache: "no-store",
      signal: AbortSignal.timeout(HEALTH_MS),
    });
    return res.status >= 200 && res.status < 300;
  } catch {
    return false;
  }
}

export function tipSlotFromHealth(body: unknown): number | null {
  if (!body || typeof body !== "object") return null;
  const slot = (body as { most_recent_checkpoint?: unknown }).most_recent_checkpoint;
  return typeof slot === "number" && Number.isFinite(slot) && slot > 0 ? slot : null;
}

export async function kupoTipSlot(cfg: KupoConfig): Promise<number> {
  try {
    const res = await kupoGetRaw(cfg, "/health", HEALTH_MS);
    if (res.ok) {
      const slot = tipSlotFromHealth(parseKupoJson(await res.text()));
      if (slot) return slot;
    }
  } catch {
    /* Demeter /health is JSON; older Kupo may only have /checkpoints. */
  }
  try {
    const rows = await kupoGet<Array<{ slot_no?: number }>>(cfg, "/checkpoints", [], HEALTH_MS);
    const slot = rows[0]?.slot_no;
    if (typeof slot === "number" && slot > 0) return slot;
  } catch {
    /* pruned ports 404 /checkpoints */
  }
  throw new Error("Kupo tip unavailable");
}

export function datumFromKupoBody(body: unknown): string | null {
  if (typeof body === "string" && body) return body;
  if (!body || typeof body !== "object") return null;
  const datum = (body as { datum?: unknown }).datum;
  return typeof datum === "string" && datum ? datum : null;
}

type DatumCache = Map<string, string | null> & { inflight?: Map<string, Promise<string | null>> };

export async function fetchKupoDatum(
  cfg: KupoConfig,
  hash: string,
  cache: DatumCache,
  bfCfg?: BlockfrostConfig | null,
): Promise<string | null> {
  const cached = cache.get(hash);
  if (cached != null) return cached;
  cache.inflight ??= new Map();
  const pending = cache.inflight.get(hash);
  if (pending) return pending;
  const work = (async (): Promise<string | null> => {
    let datum: string | null = null;
    try {
      const body = await kupoGet<unknown>(cfg, `/datums/${hash}`, null, DATUM_MS);
      datum = datumFromKupoBody(body);
    } catch (err) {
      if (isRetryableKupoError(err) && !isKupoStatus(err, [429])) throw err;
    }
    if (!datum && bfCfg) {
      try {
        datum = await fetchBlockfrostDatumCbor(bfCfg, hash);
      } catch {
        datum = null;
      }
    }
    if (datum != null) cache.set(hash, datum);
    return datum;
  })();
  cache.inflight.set(hash, work);
  try {
    return await work;
  } finally {
    cache.inflight.delete(hash);
  }
}

export async function resolveMatchDatum(
  cfg: KupoConfig,
  match: KupoMatch,
  cache: Map<string, string | null>,
  bfCfg?: BlockfrostConfig | null,
): Promise<string | null> {
  if (match.datum) return match.datum;
  if (!match.datum_hash) return null;
  return fetchKupoDatum(cfg, match.datum_hash, cache, bfCfg);
}

function isTimeoutLike(err: unknown): boolean {
  return err instanceof Error && /timeout|Timeout|aborted/i.test(err.message);
}

function isKupoStatus(err: unknown, statuses: number[]): boolean {
  if (!(err instanceof Error)) return false;
  return statuses.some((status) => err.message.includes(` ${status}`));
}

export function isRetryableKupoError(err: unknown): boolean {
  return isTimeoutLike(err) || isKupoStatus(err, [400, 413, 429, 500, 502, 503, 504]);
}

async function fetchMatchPage(
  cfg: KupoConfig,
  pattern: string,
  query: KupoMatchQuery,
  ifNoneMatch?: string,
): Promise<KupoMatchPage> {
  const qs = kupoMatchesQuery(query);
  const paths = [
    `/matches/${encodeURIComponent(pattern)}${qs ? `?${qs}` : ""}`,
    `/matches/${pattern}${qs ? `?${qs}` : ""}`,
  ];
  let lastErr: unknown;
  for (const path of [...new Set(paths)]) {
    try {
      const extra = ifNoneMatch ? { "If-None-Match": ifNoneMatch } : undefined;
      const res = await kupoGetRaw(cfg, path, MATCH_MS, extra);
      if (res.status === 304) return { matches: [], etag: ifNoneMatch, notModified: true };
      if (res.status === 404) return { matches: [], notModified: false };
      if (!res.ok) throw new Error(`Kupo ${path} ${res.status}`);
      const text = await res.text();
      let json: unknown;
      try {
        json = parseKupoJson(text);
      } catch {
        throw new Error(`Kupo ${path} returned invalid JSON`);
      }
      if (!Array.isArray(json)) throw new Error(`Kupo ${path} returned invalid JSON`);
      const matches = json as KupoMatch[];
      return {
        matches,
        etag: res.headers.get("etag") ?? undefined,
        notModified: false,
      };
    } catch (err) {
      lastErr = err;
      if (!isKupoStatus(err, [400])) throw err;
    }
  }
  throw lastErr instanceof Error ? lastErr : new Error("Kupo matches failed");
}

export async function fetchMatches(
  cfg: KupoConfig,
  pattern: string,
  query: KupoMatchQuery,
  ifNoneMatch?: string,
): Promise<KupoMatchPage> {
  const q = sanitizeKupoQuery(query);
  try {
    return await fetchMatchPage(cfg, pattern, q, ifNoneMatch);
  } catch (err) {
    if (q.resolveHashes && isRetryableKupoError(err)) {
      return fetchMatches(cfg, pattern, { ...q, resolveHashes: false }, ifNoneMatch);
    }
    throw err;
  }
}

export async function fetchUnspentMatches(cfg: KupoConfig, address: string): Promise<KupoMatch[]> {
  const page = await fetchMatches(cfg, address, { unspent: true });
  return page.matches;
}

export async function fetchSpentMatches(
  cfg: KupoConfig,
  address: string,
  spentAfter?: number,
): Promise<KupoMatch[]> {
  const page = await fetchMatches(cfg, address, {
    spent: true,
    spentAfter,
  });
  return page.matches;
}

/** Throws when Kupo rejects the window so a backfill does not skip history. */
export async function fetchSpentWindow(
  cfg: KupoConfig,
  address: string,
  spentAfter: number,
  spentBefore: number,
): Promise<KupoMatch[]> {
  const page = await fetchMatchPage(cfg, address, {
    spent: true,
    spentAfter,
    spentBefore,
  });
  return page.matches;
}

export async function matchesToUtxos(
  cfg: KupoConfig,
  matches: KupoMatch[],
  bfCfg?: BlockfrostConfig | null,
  concurrency = 16,
): Promise<(BfUtxo | undefined)[]> {
  const cache = new Map<string, string | null>();
  const utxos: (BfUtxo | undefined)[] = new Array(matches.length);
  let index = 0;
  const workers = Array.from({ length: Math.min(concurrency, Math.max(1, matches.length)) }, async () => {
    for (;;) {
      const current = index;
      index += 1;
      if (current >= matches.length) return;
      const match = matches[current]!;
      try {
        const datum = await resolveMatchDatum(cfg, match, cache, bfCfg);
        utxos[current] = matchToBfUtxo(match, datum);
      } catch (err) {
        if (isRetryableKupoError(err)) {
          utxos[current] = undefined;
        } else {
          utxos[current] = matchToBfUtxo(match, null);
        }
      }
    }
  });
  await Promise.all(workers);
  return utxos;
}
