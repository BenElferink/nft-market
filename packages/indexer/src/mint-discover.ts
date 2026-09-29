import { koiosBaseUrl } from "./koios.ts";

/** Koios script_list rows per discover-mints message. */
export const MINT_DISCOVER_PAGE = 1000;

export type MintDiscoverPhase = "native" | "plutus";

export type MintDiscoverState = {
  phase: MintDiscoverPhase;
  nativeOffset: number;
  plutusOffset: number;
};

export type KoiosScriptRow = {
  script_hash?: string;
  creation_tx_hash?: string;
  type?: string;
};

export function emptyMintDiscoverState(): MintDiscoverState {
  return { phase: "native", nativeOffset: 0, plutusOffset: 0 };
}

export function discoverStateFromJob(job: {
  phase?: MintDiscoverPhase;
  nativeOffset?: number;
  plutusOffset?: number;
  offset?: number;
}): MintDiscoverState {
  if (job.phase === "native" || job.phase === "plutus") {
    return {
      phase: job.phase,
      nativeOffset: parseDiscoverOffset(job.nativeOffset),
      plutusOffset: parseDiscoverOffset(job.plutusOffset),
    };
  }
  return {
    phase: "native",
    nativeOffset: parseDiscoverOffset(job.offset),
    plutusOffset: 0,
  };
}

export function parseDiscoverOffset(value: unknown): number {
  return typeof value === "number" && Number.isFinite(value) && value >= 0 ? value : 0;
}

export function mintDiscoverCursorKey(state: MintDiscoverState): string {
  return `${state.phase}:${state.phase === "native" ? state.nativeOffset : state.plutusOffset}`;
}

export function policiesFromScriptList(rows: KoiosScriptRow[]): string[] {
  const policies = new Set<string>();
  for (const row of rows) {
    const policyId = row.script_hash?.trim().toLowerCase();
    if (policyId && /^[0-9a-f]{56}$/.test(policyId)) policies.add(policyId);
  }
  return [...policies];
}

export function nextMintDiscoverState(
  state: MintDiscoverState,
  pageLength: number,
  pageSize = MINT_DISCOVER_PAGE,
): MintDiscoverState {
  if (pageLength === 0) {
    if (state.phase === "native") {
      return { phase: "plutus", nativeOffset: state.nativeOffset, plutusOffset: 0 };
    }
    return emptyMintDiscoverState();
  }
  if (state.phase === "native") {
    return { ...state, nativeOffset: state.nativeOffset + pageLength };
  }
  return { ...state, plutusOffset: state.plutusOffset + pageLength };
}

export function shouldSelfChainDiscover(pageLength: number, pageSize = MINT_DISCOVER_PAGE): boolean {
  return pageLength >= pageSize;
}

export async function fetchKoiosScriptListPage(
  kind: MintDiscoverPhase,
  offset: number,
  limit = MINT_DISCOVER_PAGE,
  env: NodeJS.ProcessEnv = process.env,
): Promise<KoiosScriptRow[]> {
  const base = koiosBaseUrl(env);
  if (!base) return [];
  const path = kind === "native" ? "native_script_list" : "plutus_script_list";
  const url = `${base}/${path}?limit=${limit}&offset=${offset}`;
  let res: Response;
  try {
    res = await fetch(url, {
      headers: { accept: "application/json" },
      cache: "no-store",
      signal: AbortSignal.timeout(25_000),
    });
  } catch (err) {
    const reason = err instanceof Error ? err.message : "failed";
    throw new Error(`Koios ${path} ${reason}`);
  }
  if (!res.ok) throw new Error(`Koios ${path} ${res.status}`);
  const json: unknown = await res.json();
  if (!Array.isArray(json)) throw new Error(`Koios ${path} invalid`);
  return json as KoiosScriptRow[];
}
