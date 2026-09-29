import { koiosBaseUrl } from "./koios.ts";

/** Koios asset_list rows per discover-mints message. */
export const MINT_DISCOVER_PAGE = 500;

export type KoiosAssetListRow = {
  policy_id?: string;
  asset_name?: string;
};

export function policiesFromAssetList(rows: KoiosAssetListRow[]): string[] {
  const policies = new Set<string>();
  for (const row of rows) {
    const policyId = row.policy_id?.trim().toLowerCase();
    if (policyId && /^[0-9a-f]{56}$/.test(policyId)) policies.add(policyId);
  }
  return [...policies];
}

export async function fetchKoiosAssetListPage(
  offset: number,
  limit = MINT_DISCOVER_PAGE,
  env: NodeJS.ProcessEnv = process.env,
): Promise<KoiosAssetListRow[]> {
  const base = koiosBaseUrl(env);
  if (!base) return [];
  const url = `${base}/asset_list?limit=${limit}&offset=${offset}`;
  let res: Response;
  try {
    res = await fetch(url, {
      headers: { accept: "application/json" },
      cache: "no-store",
      signal: AbortSignal.timeout(25_000),
    });
  } catch (err) {
    const reason = err instanceof Error ? err.message : "failed";
    throw new Error(`Koios asset_list ${reason}`);
  }
  if (!res.ok) throw new Error(`Koios asset_list ${res.status}`);
  const json: unknown = await res.json();
  if (!Array.isArray(json)) throw new Error("Koios asset_list invalid");
  return json as KoiosAssetListRow[];
}
