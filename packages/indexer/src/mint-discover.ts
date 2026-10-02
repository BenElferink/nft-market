import { koiosBaseUrl } from "./koios.ts";

function envInt(name: string, fallback: number): number {
  const raw = process.env[name];
  if (raw == null || raw === "") return fallback;
  const parsed = Number.parseInt(raw, 10);
  return Number.isFinite(parsed) && parsed > 0 ? parsed : fallback;
}

/** Koios script_list rows per discover-mints message. Default 500 — fits 60s Vercel budget at high offsets. */
export const MINT_DISCOVER_PAGE = envInt("MINT_DISCOVER_PAGE", 500);
const MINT_DISCOVER_TIMEOUT_MS = envInt("MINT_DISCOVER_TIMEOUT_MS", 35_000);
const MINT_DISCOVER_TIMEOUT_MAX_RETRIES = envInt("MINT_DISCOVER_TIMEOUT_MAX_RETRIES", 1);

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
  let res: Response | undefined;
  let timeoutAttempts = 0;
  for (let attempt = 0; attempt <= MINT_DISCOVER_TIMEOUT_MAX_RETRIES; attempt += 1) {
    try {
      res = await fetch(url, {
        headers: { accept: "application/json" },
        cache: "no-store",
        signal: AbortSignal.timeout(MINT_DISCOVER_TIMEOUT_MS),
      });
      break;
    } catch (err) {
      const reason = err instanceof Error ? err.message : "failed";
      const timedOut = /timeout|Timeout|aborted/i.test(reason);
      if (timedOut && timeoutAttempts < MINT_DISCOVER_TIMEOUT_MAX_RETRIES) {
        timeoutAttempts += 1;
        continue;
      }
      throw new Error(`Koios ${path} ${reason}`);
    }
  }
  if (!res) throw new Error(`Koios ${path} failed`);
  if (!res.ok) throw new Error(`Koios ${path} ${res.status}`);
  const json: unknown = await res.json();
  if (!Array.isArray(json)) throw new Error(`Koios ${path} invalid`);
  return json as KoiosScriptRow[];
}
