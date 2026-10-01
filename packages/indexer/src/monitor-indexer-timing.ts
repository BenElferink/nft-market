import { readFileSync, writeFileSync, existsSync, mkdirSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import {
  collectHealthSnapshot,
  compactHealth,
  type AddressSnapshot,
  type HealthSnapshot,
  type ShardSnapshot,
} from "./monitor-indexer-health.ts";
import { loadIndexerEnv } from "./load-env.ts";
import { MINT_DISCOVER_PAGE, type MintDiscoverState } from "./mint-discover.ts";
import { DISCOVER_SLOT_WINDOW, POLICY_SEEK_PAGE } from "./schedule.ts";

loadIndexerEnv();

export type TimingEvent = {
  at: string;
  intervalMs: number;
  pipeline: "chain" | "market";
  step: string;
  durationMs: number;
  durationMsPerUnit?: number;
  units?: number;
  detail?: Record<string, unknown>;
};

type ShardTimingState = ShardSnapshot & { policyStartedAt?: number; afterStartedAt?: number };
type AddressTimingState = AddressSnapshot & { stepStartedAt: number };

type TimingState = {
  lastAtMs: number;
  chain: {
    phase?: string;
    mintDiscover: MintDiscoverState;
    assets: number;
    scanned: number;
    shards: Record<string, ShardTimingState>;
  };
  market: {
    phase?: string;
    scanned: number;
    listings: number;
    sales: number;
    addresses: Record<string, AddressTimingState>;
  };
};

const repoRoot = join(dirname(fileURLToPath(import.meta.url)), "../../..");
const monitorDir = join(repoRoot, ".monitor");
const statePath = join(monitorDir, "timing-state.json");
const timingsPath = join(monitorDir, "timings.jsonl");

function loadState(): TimingState | null {
  if (!existsSync(statePath)) return null;
  return JSON.parse(readFileSync(statePath, "utf8")) as TimingState;
}

function saveState(state: TimingState): void {
  mkdirSync(monitorDir, { recursive: true });
  writeFileSync(statePath, `${JSON.stringify(state, null, 2)}\n`);
}

function appendTimings(events: TimingEvent[]): void {
  if (!events.length) return;
  mkdirSync(monitorDir, { recursive: true });
  const lines = events.map((event) => JSON.stringify(event)).join("\n");
  writeFileSync(timingsPath, `${lines}\n`, { flag: "a" });
}

function shortAddr(address: string): string {
  return `${address.slice(0, 12)}…`;
}

function pushBatchTiming(
  events: TimingEvent[],
  at: string,
  intervalMs: number,
  pipeline: "chain" | "market",
  step: string,
  units: number,
  detail?: Record<string, unknown>,
): void {
  if (units <= 0 || intervalMs <= 0) return;
  events.push({
    at,
    intervalMs,
    pipeline,
    step,
    durationMs: intervalMs,
    units,
    durationMsPerUnit: Math.round(intervalMs / units),
    detail,
  });
}

function discoverProgress(prev: MintDiscoverState, curr: MintDiscoverState): {
  pages: number;
  detail: Record<string, unknown>;
} {
  if (prev.phase !== curr.phase) {
    return {
      pages: 1,
      detail: {
        phaseFrom: prev.phase,
        phaseTo: curr.phase,
        nativeOffset: curr.nativeOffset,
        plutusOffset: curr.plutusOffset,
      },
    };
  }
  const from = prev.phase === "native" ? prev.nativeOffset : prev.plutusOffset;
  const to = curr.phase === "native" ? curr.nativeOffset : curr.plutusOffset;
  const delta = to - from;
  if (delta <= 0) return { pages: 0, detail: {} };
  return {
    pages: Math.max(1, Math.floor(delta / MINT_DISCOVER_PAGE)),
    detail: {
      phase: curr.phase,
      offsetFrom: from,
      offsetTo: to,
      rowsPerBatch: MINT_DISCOVER_PAGE,
    },
  };
}

function diffChain(
  prev: TimingState,
  curr: HealthSnapshot,
  events: TimingEvent[],
): TimingState["chain"] {
  const cardano = curr.pipelines.cardano;
  if (!cardano) return prev.chain;

  const { chain } = cardano;
  const intervalMs = curr.atMs - prev.lastAtMs;
  const nextShards: Record<string, ShardTimingState> = { ...prev.chain.shards };

  const progress = discoverProgress(prev.chain.mintDiscover, chain.mintDiscover);
  if (progress.pages > 0) {
    pushBatchTiming(events, curr.at, intervalMs, "chain", "discover-mints", progress.pages, progress.detail);
  }

  const assetDelta = (chain.run?.assets ?? 0) - prev.chain.assets;
  if (assetDelta > 0) {
    pushBatchTiming(events, curr.at, intervalMs, "chain", "sync-asset", assetDelta, {
      assetsFrom: prev.chain.assets,
      assetsTo: chain.run?.assets ?? 0,
    });
  }

  const scannedDelta = (chain.run?.scanned ?? 0) - prev.chain.scanned;
  if (scannedDelta > 0 && progress.pages === 0) {
    pushBatchTiming(events, curr.at, intervalMs, "chain", "chain-scan", scannedDelta, {
      scannedFrom: prev.chain.scanned,
      scannedTo: chain.run?.scanned ?? 0,
    });
  }

  if (chain.run?.phase && chain.run.phase !== prev.chain.phase) {
    events.push({
      at: curr.at,
      intervalMs,
      pipeline: "chain",
      step: "phase-change",
      durationMs: intervalMs,
      detail: { from: prev.chain.phase, to: chain.run.phase },
    });
  }

  for (const shard of chain.shards) {
    const key = String(shard.shard);
    const before = prev.chain.shards[key];
    const policyChanged = before?.currentPolicy !== shard.currentPolicy;
    const afterChanged = before?.after !== shard.after;

    if (policyChanged && shard.currentPolicy) {
      if (before?.currentPolicy && before.policyStartedAt) {
        events.push({
          at: curr.at,
          intervalMs,
          pipeline: "chain",
          step: "sync-policy",
          durationMs: curr.atMs - before.policyStartedAt,
          detail: {
            shard: shard.shard,
            policyId: before.currentPolicy,
            after: before.after,
          },
        });
      }
      nextShards[key] = {
        ...shard,
        policyStartedAt: curr.atMs,
        afterStartedAt: shard.after ? curr.atMs : before?.afterStartedAt,
      };
      continue;
    }

    if (afterChanged && before?.afterStartedAt) {
      events.push({
        at: curr.at,
        intervalMs,
        pipeline: "chain",
        step: "refresh-policies",
        durationMs: curr.atMs - before.afterStartedAt,
        detail: {
          shard: shard.shard,
          afterFrom: before.after,
          afterTo: shard.after,
          pageSize: POLICY_SEEK_PAGE,
        },
      });
      nextShards[key] = {
        ...shard,
        policyStartedAt: before?.policyStartedAt ?? curr.atMs,
        afterStartedAt: curr.atMs,
      };
      continue;
    }

    nextShards[key] = {
      ...shard,
      policyStartedAt: before?.policyStartedAt ?? (shard.currentPolicy ? curr.atMs : undefined),
      afterStartedAt: before?.afterStartedAt ?? (shard.after ? curr.atMs : undefined),
    };
  }

  return {
    phase: chain.run?.phase,
    mintDiscover: chain.mintDiscover,
    assets: chain.run?.assets ?? prev.chain.assets,
    scanned: chain.run?.scanned ?? prev.chain.scanned,
    shards: nextShards,
  };
}

function diffMarketAddress(
  address: string,
  before: AddressTimingState | undefined,
  row: AddressSnapshot,
  curr: HealthSnapshot,
  intervalMs: number,
  events: TimingEvent[],
): AddressTimingState {
  const startedAt = before?.stepStartedAt ?? curr.atMs;

  if (!before) {
    return { ...row, stepStartedAt: curr.atMs };
  }

  const kindChanged = before.market !== row.market;
  const cursorAdvanced =
    !kindChanged &&
    row.market !== "wait" &&
    row.market !== "done" &&
    row.marketCursor > before.marketCursor;

  if (kindChanged) {
    const durationMs = curr.atMs - startedAt;
    events.push({
      at: curr.at,
      intervalMs,
      pipeline: "market",
      step: `market-${before.market}-complete`,
      durationMs,
      detail: {
        address: shortAddr(address),
        from: before.market,
        to: row.market,
        lastCursor: before.marketCursor,
      },
    });
    return { ...row, stepStartedAt: curr.atMs };
  }

  if (cursorAdvanced) {
    const slotDelta = row.marketCursor - before.marketCursor;
    const windows = Math.max(1, Math.round(slotDelta / DISCOVER_SLOT_WINDOW));
    pushBatchTiming(
      events,
      curr.at,
      intervalMs,
      "market",
      `scan-${before.market}-window`,
      windows,
      {
        address: shortAddr(address),
        kind: before.market,
        cursorFrom: before.marketCursor,
        cursorTo: row.marketCursor,
        slotWindow: DISCOVER_SLOT_WINDOW,
      },
    );
  }

  if (row.marketWindow?.pending === 0 && before.marketWindow?.pending) {
    events.push({
      at: curr.at,
      intervalMs,
      pipeline: "market",
      step: `scan-${row.market}-fanout-complete`,
      durationMs: curr.atMs - startedAt,
      detail: {
        address: shortAddr(address),
        kind: row.market,
        createdAfter: row.marketWindow.createdAfter,
        createdBefore: row.marketWindow.createdBefore,
      },
    });
  }

  return { ...row, stepStartedAt: startedAt };
}

function diffMarket(
  prev: TimingState,
  curr: HealthSnapshot,
  events: TimingEvent[],
): TimingState["market"] {
  const cardano = curr.pipelines.cardano;
  if (!cardano) return prev.market;

  const { market } = cardano;
  const intervalMs = curr.atMs - prev.lastAtMs;
  const nextAddresses: Record<string, AddressTimingState> = {};

  for (const [address, row] of Object.entries(market.addressRows)) {
    nextAddresses[address] = diffMarketAddress(
      address,
      prev.market.addresses[address],
      row,
      curr,
      intervalMs,
      events,
    );
  }

  if (market.run?.phase && market.run.phase !== prev.market.phase) {
    events.push({
      at: curr.at,
      intervalMs,
      pipeline: "market",
      step: "phase-change",
      durationMs: intervalMs,
      detail: { from: prev.market.phase, to: market.run.phase },
    });
  }

  const listingDelta = (market.run?.listings ?? 0) - prev.market.listings;
  if (listingDelta > 0) {
    pushBatchTiming(events, curr.at, intervalMs, "market", "scan-listing", listingDelta, {
      listingsFrom: prev.market.listings,
      listingsTo: market.run?.listings ?? 0,
    });
  }

  const salesDelta = (market.run?.sales ?? 0) - prev.market.sales;
  if (salesDelta > 0) {
    pushBatchTiming(events, curr.at, intervalMs, "market", "scan-sale", salesDelta, {
      salesFrom: prev.market.sales,
      salesTo: market.run?.sales ?? 0,
    });
  }

  const scannedDelta = (market.run?.scanned ?? 0) - prev.market.scanned;
  if (scannedDelta > 0) {
    pushBatchTiming(events, curr.at, intervalMs, "market", "market-scan", scannedDelta, {
      scannedFrom: prev.market.scanned,
      scannedTo: market.run?.scanned ?? 0,
    });
  }

  return {
    phase: market.run?.phase,
    scanned: market.run?.scanned ?? prev.market.scanned,
    listings: market.run?.listings ?? prev.market.listings,
    sales: market.run?.sales ?? prev.market.sales,
    addresses: nextAddresses,
  };
}

export function diffTimings(prev: TimingState, curr: HealthSnapshot): TimingEvent[] {
  const events: TimingEvent[] = [];
  const intervalMs = curr.atMs - prev.lastAtMs;
  if (intervalMs <= 0) return events;

  const chain = diffChain(prev, curr, events);
  const market = diffMarket(prev, curr, events);

  saveState({
    lastAtMs: curr.atMs,
    chain,
    market,
  });

  return events;
}

export async function runTimingTick(): Promise<{
  snapshot: HealthSnapshot;
  compact: ReturnType<typeof compactHealth>;
  events: TimingEvent[];
}> {
  const snapshot = await collectHealthSnapshot();
  const prev = loadState();
  const compact = compactHealth(snapshot, prev?.market.addresses);

  if (!prev) {
    const cardano = snapshot.pipelines.cardano;
    saveState({
      lastAtMs: snapshot.atMs,
      chain: {
        phase: cardano?.chain.run?.phase,
        mintDiscover: cardano?.chain.mintDiscover ?? {
          phase: "native",
          nativeOffset: 0,
          plutusOffset: 0,
        },
        assets: cardano?.chain.run?.assets ?? 0,
        scanned: cardano?.chain.run?.scanned ?? 0,
        shards: Object.fromEntries(
          (cardano?.chain.shards ?? []).map((shard) => [
            String(shard.shard),
            { ...shard, policyStartedAt: shard.currentPolicy ? snapshot.atMs : undefined },
          ]),
        ),
      },
      market: {
        phase: cardano?.market.run?.phase,
        scanned: cardano?.market.run?.scanned ?? 0,
        listings: cardano?.market.run?.listings ?? 0,
        sales: cardano?.market.run?.sales ?? 0,
        addresses: Object.fromEntries(
          Object.entries(cardano?.market.addressRows ?? {}).map(([address, row]) => [
            address,
            { ...row, stepStartedAt: snapshot.atMs },
          ]),
        ),
      },
    });
    return { snapshot, compact, events: [] };
  }

  const events = diffTimings(prev, snapshot);
  appendTimings(events);
  return { snapshot, compact, events };
}

async function main(): Promise<void> {
  const { compact, events } = await runTimingTick();
  console.log(JSON.stringify({ compact, events }));
}

const isDirect =
  process.argv[1]?.endsWith("monitor-indexer-timing.ts") ||
  process.argv[1]?.endsWith("monitor-indexer-timing.js");

if (isDirect) {
  main().catch((error) => {
    console.error(error);
    process.exit(1);
  });
}
