import { readAppNetwork } from "@aggro/tx";
import { metadataFromKoiosRow, type KoiosAssetRow } from "./tx-metadata.ts";
import { policyLockedFromScript } from "./policy-lock.ts";
import type { AssetMetadata } from "./metadata.ts";

const KOIOS_BATCH = 50;
const KOIOS_MS = 25_000;
/** Initial try plus one retry after each delay (1s, 2s, 4s). */
const KOIOS_429_RETRY_DELAYS_MS = [1_000, 2_000, 4_000] as const;

export type KoiosAssetMeta = {
  meta: AssetMetadata;
};

export function koiosAssetInfoUrl(env: NodeJS.ProcessEnv = process.env): string | null {
  const base = koiosBaseUrl(env);
  return base ? `${base}/asset_info` : null;
}

export function koiosBaseUrl(env: NodeJS.ProcessEnv = process.env): string | null {
  const network = readAppNetwork(env.NEXT_PUBLIC_NETWORK);
  if (network === "mainnet") return "https://api.koios.rest/api/v1";
  if (network === "preprod") return "https://preprod.koios.rest/api/v1";
  return null;
}

/**
 * CIP-25 media is attached to the mint transaction. Kupo is pruning spent
 * outputs, so the mint is not in the match index. Koios returns that metadata.
 * A failed call throws so the queue retries instead of storing an empty shell.
 */
export async function fetchKoiosMetadata(
  units: string[],
  env: NodeJS.ProcessEnv = process.env,
): Promise<Map<string, KoiosAssetMeta>> {
  const out = new Map<string, KoiosAssetMeta>();
  const url = koiosAssetInfoUrl(env);
  if (!url || units.length === 0) return out;
  for (let i = 0; i < units.length; i += KOIOS_BATCH) {
    const slice = units.slice(i, i + KOIOS_BATCH);
    const rows = await fetchKoiosBatchOrSplit(url, slice);
    for (const row of rows) {
      const policyId = row.policy_id?.toLowerCase() ?? "";
      const assetName = row.asset_name?.toLowerCase() ?? "";
      if (policyId.length !== 56 || !assetName) continue;
      out.set(`${policyId}${assetName}`, { meta: metadataFromKoiosRow(row) });
    }
  }
  return out;
}

async function fetchKoiosBatchOrSplit(url: string, units: string[]): Promise<KoiosAssetRow[]> {
  try {
    return await fetchKoiosBatch(url, units);
  } catch (err) {
    const tooLarge = err instanceof Error && err.message.includes(" 413");
    if (!tooLarge || units.length <= 1) {
      if (tooLarge) return [];
      throw err;
    }
    const mid = Math.ceil(units.length / 2);
    const left = await fetchKoiosBatchOrSplit(url, units.slice(0, mid));
    const right = await fetchKoiosBatchOrSplit(url, units.slice(mid));
    return [...left, ...right];
  }
}

async function fetchKoiosBatch(url: string, units: string[]): Promise<KoiosAssetRow[]> {
  const body = {
    _asset_list: units.map((unit) => [unit.slice(0, 56), unit.slice(56)]),
  };
  const res = await fetchKoiosPost(url, body, "Koios asset_info");
  if (!res.ok) throw new Error(`Koios asset_info ${res.status}`);
  const json: unknown = await res.json();
  if (!Array.isArray(json)) throw new Error("Koios asset_info invalid");
  return json as KoiosAssetRow[];
}

/** Timelock policies are locked once their `before` slot has passed. Plutus scripts stay unknown. */
export async function fetchPolicyLocks(
  policyIds: string[],
  tipSlot: number,
  env: NodeJS.ProcessEnv = process.env,
): Promise<Map<string, boolean>> {
  const out = new Map<string, boolean>();
  const base = koiosBaseUrl(env);
  if (!base || policyIds.length === 0 || tipSlot <= 0) return out;
  for (let i = 0; i < policyIds.length; i += KOIOS_BATCH) {
    const slice = policyIds.slice(i, i + KOIOS_BATCH);
    const rows = await fetchKoiosJson<Array<{ script_hash?: string; value?: unknown }>>(
      `${base}/script_info`,
      { _script_hashes: slice },
    );
    for (const row of rows) {
      const policyId = row.script_hash?.toLowerCase();
      if (!policyId) continue;
      const locked = policyLockedFromScript(row.value, tipSlot);
      if (locked != null) out.set(policyId, locked);
    }
  }
  return out;
}

async function fetchKoiosJson<T>(url: string, body: unknown): Promise<T> {
  const res = await fetchKoiosPost(url, body, "Koios");
  if (!res.ok) throw new Error(`Koios ${res.status}`);
  const json: unknown = await res.json();
  if (!Array.isArray(json)) throw new Error("Koios invalid");
  return json as T;
}

async function sleepMs(ms: number): Promise<void> {
  await new Promise((resolve) => setTimeout(resolve, ms));
}

async function fetchKoiosPost(url: string, body: unknown, label: string): Promise<Response> {
  const maxAttempts = 1 + KOIOS_429_RETRY_DELAYS_MS.length;
  for (let attempt = 0; attempt < maxAttempts; attempt++) {
    if (attempt > 0) await sleepMs(KOIOS_429_RETRY_DELAYS_MS[attempt - 1]!);
    let res: Response;
    try {
      res = await fetch(url, {
        method: "POST",
        headers: { accept: "application/json", "content-type": "application/json" },
        body: JSON.stringify(body),
        cache: "no-store",
        signal: AbortSignal.timeout(KOIOS_MS),
      });
    } catch (err) {
      const reason = err instanceof Error ? err.message : "failed";
      throw new Error(`${label} ${reason}`);
    }
    if (res.status === 429 && attempt < maxAttempts - 1) continue;
    return res;
  }
  throw new Error(`${label} 429`);
}
