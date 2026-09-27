import { readAppNetwork } from "@aggro/tx";
import { metadataFromKoiosRow, type KoiosAssetRow } from "./tx-metadata.ts";
import type { AssetMetadata } from "./metadata.ts";

const KOIOS_BATCH = 50;
const KOIOS_MS = 25_000;

export type KoiosAssetMeta = {
  meta: AssetMetadata;
};

export function koiosAssetInfoUrl(env: NodeJS.ProcessEnv = process.env): string | null {
  const network = readAppNetwork(env.NEXT_PUBLIC_NETWORK);
  if (network === "mainnet") return "https://api.koios.rest/api/v1/asset_info";
  if (network === "preprod") return "https://preprod.koios.rest/api/v1/asset_info";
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
    throw new Error(`Koios asset_info ${reason}`);
  }
  if (!res.ok) throw new Error(`Koios asset_info ${res.status}`);
  const json: unknown = await res.json();
  if (!Array.isArray(json)) throw new Error("Koios asset_info invalid");
  return json as KoiosAssetRow[];
}
