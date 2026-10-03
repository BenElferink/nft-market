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
  /** End of the last full native pass. Offsets below this skip stub reads. */
  nativeHighWater?: number;
  /** End of the last full plutus pass. Offsets below this skip stub reads. */
  plutusHighWater?: number;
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
  nativeHighWater?: number;
  plutusHighWater?: number;
  offset?: number;
}): MintDiscoverState {
  const high = highWaterFrom(job.nativeHighWater, job.plutusHighWater);
  if (job.phase === "native" || job.phase === "plutus") {
    return {
      phase: job.phase,
      nativeOffset: parseDiscoverOffset(job.nativeOffset),
      plutusOffset: parseDiscoverOffset(job.plutusOffset),
      ...high,
    };
  }
  return {
    phase: "native",
    nativeOffset: parseDiscoverOffset(job.offset),
    plutusOffset: 0,
    ...high,
  };
}

function highWaterFrom(
  nativeHighWater: number | undefined,
  plutusHighWater: number | undefined,
): Pick<MintDiscoverState, "nativeHighWater" | "plutusHighWater"> {
  return {
    ...(parseDiscoverOffset(nativeHighWater) > 0
      ? { nativeHighWater: parseDiscoverOffset(nativeHighWater) }
      : {}),
    ...(parseDiscoverOffset(plutusHighWater) > 0
      ? { plutusHighWater: parseDiscoverOffset(plutusHighWater) }
      : {}),
  };
}

/** Page size for the incremental tail past a recorded high water. */
export const MINT_DISCOVER_TAIL_PAGE = 1000;

export function mintDiscoverPageSize(state: MintDiscoverState, pageSize = MINT_DISCOVER_PAGE): number {
  const offset = state.phase === "native" ? state.nativeOffset : state.plutusOffset;
  const high = state.phase === "native" ? (state.nativeHighWater ?? 0) : (state.plutusHighWater ?? 0);
  if (high > 0 && offset >= high) return Math.max(pageSize, MINT_DISCOVER_TAIL_PAGE);
  return pageSize;
}

export function mintDiscoverBelowHighWater(state: MintDiscoverState): boolean {
  if (state.phase === "native") {
    return (state.nativeHighWater ?? 0) > state.nativeOffset;
  }
  return (state.plutusHighWater ?? 0) > state.plutusOffset;
}

/** One write jumps a wrapped cursor to the high water so the tail is the only Koios read. */
export function jumpMintDiscoverToHighWater(state: MintDiscoverState): MintDiscoverState {
  if (state.phase === "native" && (state.nativeHighWater ?? 0) > state.nativeOffset) {
    return { ...state, nativeOffset: state.nativeHighWater ?? 0 };
  }
  if (state.phase === "plutus" && (state.plutusHighWater ?? 0) > state.plutusOffset) {
    return { ...state, plutusOffset: state.plutusHighWater ?? 0 };
  }
  return state;
}

/**
 * A retried discover message must not rewind the cursor.
 * Same phase: job offset behind stored. Cross-phase: an older phase after the cursor moved on.
 */
export function mintDiscoverJobIsStale(stored: MintDiscoverState, job: MintDiscoverState): boolean {
  if (job.phase === stored.phase) {
    const storedOffset = stored.phase === "native" ? stored.nativeOffset : stored.plutusOffset;
    const jobOffset = job.phase === "native" ? job.nativeOffset : job.plutusOffset;
    return jobOffset < storedOffset;
  }
  if (stored.phase === "plutus" && job.phase === "native") return true;
  if (
    stored.phase === "native" &&
    job.phase === "plutus" &&
    (stored.nativeHighWater ?? 0) > 0 &&
    stored.nativeOffset === 0
  ) {
    return true;
  }
  return false;
}

/** True when `proposed` is a forward step or the plutus-exhausted wrap back to native 0. */
export function mintDiscoverWriteAllowed(stored: MintDiscoverState, proposed: MintDiscoverState): boolean {
  if (stored.phase === proposed.phase) {
    const storedOffset = stored.phase === "native" ? stored.nativeOffset : stored.plutusOffset;
    const proposedOffset = proposed.phase === "native" ? proposed.nativeOffset : proposed.plutusOffset;
    return proposedOffset > storedOffset;
  }
  if (stored.phase === "native" && proposed.phase === "plutus") return true;
  return (
    stored.phase === "plutus" &&
    proposed.phase === "native" &&
    proposed.nativeOffset === 0 &&
    proposed.plutusOffset === 0
  );
}

/** Apply a forward proposal. A plutus wrap records high water and does not drop it. */
export function applyMintDiscoverProposal(
  stored: MintDiscoverState,
  proposed: MintDiscoverState,
): MintDiscoverState | null {
  if (!mintDiscoverWriteAllowed(stored, proposed)) return null;
  const nativeHighWater = Math.max(stored.nativeHighWater ?? 0, proposed.nativeHighWater ?? 0);
  const plutusHighWater = Math.max(stored.plutusHighWater ?? 0, proposed.plutusHighWater ?? 0);
  const wrapping =
    stored.phase === "plutus" &&
    proposed.phase === "native" &&
    proposed.nativeOffset === 0 &&
    proposed.plutusOffset === 0;
  if (wrapping) {
    return {
      phase: "native",
      nativeOffset: 0,
      plutusOffset: 0,
      nativeHighWater: Math.max(nativeHighWater, stored.nativeOffset),
      plutusHighWater: Math.max(plutusHighWater, stored.plutusOffset),
    };
  }
  return {
    ...proposed,
    ...(nativeHighWater > 0 ? { nativeHighWater } : {}),
    ...(plutusHighWater > 0 ? { plutusHighWater } : {}),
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
