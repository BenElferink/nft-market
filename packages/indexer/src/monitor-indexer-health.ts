import { LIVE_CHAINS } from "@aggro/types";
import { chainIndexerReady } from "./chain-index.ts";
import { marketWatchAddresses } from "./config.ts";
import {
  auditSyncFailurePolicyShards,
  countCatalogIncompleteWithFailures,
  countSyncFailuresByReason,
  fetchChainRun,
  fetchHome,
  fetchMarketRun,
  fetchMintDiscoverState,
  firebaseConfigured,
  isChainIndexerBlocked,
  isChainIndexerInProcess,
  isMarketIndexerInProcess,
  readDiscoverAddresses,
  readPolicyShard,
  type IndexRunPhase,
  type MintDiscoverState,
} from "./firebase.ts";
import { loadIndexerEnv } from "./load-env.ts";
import { kupoConfig, kupoTipSlot } from "./kupo.ts";
import { koiosBaseUrl } from "./koios.ts";
import { POLICY_SHARDS, type AddrCursor } from "./schedule.ts";

loadIndexerEnv();

export type ShardSnapshot = {
  shard: number;
  after?: string;
  leaseUntil: number;
  idleUntil: number;
  currentPolicy?: string;
};

export type AddressSnapshot = {
  market: AddrCursor["market"];
  marketCursor: number;
  marketLeaseUntil: number;
  marketWindow?: AddrCursor["marketWindow"];
};

export type RunSnapshot = {
  runId: string;
  phase: IndexRunPhase;
  assets: number;
  scanned: number;
  listings: number;
  offers: number;
  sales: number;
  updatedAt: number;
};

export type ExternalProbe = {
  demeter: { ok: boolean; tipSlot?: number; ms?: number; error?: string };
  koios: { ok: boolean; ms?: number; status?: number; error?: string };
};

export type ChainPipelineSnapshot = {
  run: RunSnapshot | null;
  mintDiscover: MintDiscoverState;
  inProcess: boolean;
  blocked: boolean;
  shards: ShardSnapshot[];
  busyShards: number;
  discoverLeases: number;
};

export type MarketPipelineSnapshot = {
  run: RunSnapshot | null;
  watchAddresses: number;
  inProcess: boolean;
  byKind: Record<string, number>;
  /** Venues at listings with no lease — P0 deadlock regression if high + inProcess. */
  idleListings: number;
  activeLeases: number;
  openWindows: number;
  pendingUnits: number;
  addressRows: Record<string, AddressSnapshot>;
};

export type SyncFailureSnapshot = {
  retryableTotal: number;
  chain: Record<string, number>;
  market: Record<string, number>;
  missingPolicyShard: number;
  catalogIncompleteWithFailures: number;
};

export type HealthSnapshot = {
  at: string;
  atMs: number;
  external: ExternalProbe;
  syncFailures: SyncFailureSnapshot;
  pipelines: Record<
    string,
    {
      chain: ChainPipelineSnapshot;
      market: MarketPipelineSnapshot;
      home: Record<string, number> | null;
    }
  >;
};

function summarizeMarketAddresses(map: Record<string, AddrCursor>, now: number) {
  const byKind: Record<string, number> = {
    wait: 0,
    listings: 0,
    sales: 0,
    activity: 0,
    done: 0,
  };
  let idleListings = 0;
  let activeLeases = 0;
  let openWindows = 0;
  let pendingUnits = 0;

  for (const row of Object.values(map)) {
    byKind[row.market] = (byKind[row.market] ?? 0) + 1;
    const leased = (row.marketLeaseUntil ?? 0) > now;
    if (leased) activeLeases += 1;
    if (row.market === "listings" && !leased) idleListings += 1;
    if (row.marketWindow?.pending) {
      openWindows += 1;
      pendingUnits += row.marketWindow.pending;
    }
  }

  return { byKind, idleListings, activeLeases, openWindows, pendingUnits };
}

export type MarketStallSuspect = {
  address: string;
  market: AddrCursor["market"];
  marketCursor: number;
  pending: number;
};

/** Ops signal: lease active, no pending window, cursor flat since prior tick. */
export function marketStallSuspects(
  addressRows: Record<string, AddressSnapshot>,
  prevAddressRows: Record<string, AddressSnapshot> | undefined,
  now: number,
): MarketStallSuspect[] {
  if (!prevAddressRows) return [];
  const suspects: MarketStallSuspect[] = [];
  for (const [address, row] of Object.entries(addressRows)) {
    if ((row.marketLeaseUntil ?? 0) <= now) continue;
    if ((row.marketWindow?.pending ?? 0) > 0) continue;
    const prev = prevAddressRows[address];
    if (!prev || prev.marketCursor !== row.marketCursor || prev.market !== row.market) continue;
    suspects.push({
      address,
      market: row.market,
      marketCursor: row.marketCursor,
      pending: row.marketWindow?.pending ?? 0,
    });
  }
  return suspects;
}

function runFields(
  run: Awaited<ReturnType<typeof fetchChainRun>>,
): RunSnapshot | null {
  if (!run) return null;
  return {
    runId: run.runId,
    phase: run.phase,
    assets: run.assets ?? 0,
    scanned: run.scanned ?? 0,
    listings: run.listings ?? 0,
    offers: run.offers ?? 0,
    sales: run.sales ?? 0,
    updatedAt: run.updatedAt,
  };
}

async function probeDemeter(): Promise<ExternalProbe["demeter"]> {
  const cfg = kupoConfig();
  if (!cfg) return { ok: false, error: "KUPO_URL unset" };
  const started = Date.now();
  try {
    const tip = await kupoTipSlot(cfg);
    if (!tip) return { ok: false, ms: Date.now() - started, error: "no tip" };
    return { ok: true, tipSlot: tip, ms: Date.now() - started };
  } catch (error) {
    return {
      ok: false,
      ms: Date.now() - started,
      error: error instanceof Error ? error.message : String(error),
    };
  }
}

async function probeKoios(): Promise<ExternalProbe["koios"]> {
  const base = koiosBaseUrl();
  if (!base) return { ok: false, error: "KOIOS base unset" };
  const started = Date.now();
  try {
    const res = await fetch(`${base}/tip`, {
      headers: { accept: "application/json" },
      cache: "no-store",
      signal: AbortSignal.timeout(10_000),
    });
    return { ok: res.ok, status: res.status, ms: Date.now() - started };
  } catch (error) {
    return {
      ok: false,
      ms: Date.now() - started,
      error: error instanceof Error ? error.message : String(error),
    };
  }
}

export async function collectHealthSnapshot(now = Date.now()): Promise<HealthSnapshot> {
  const [demeter, koios] = await Promise.all([probeDemeter(), probeKoios()]);
  const primaryChain = LIVE_CHAINS.find((chain) => chain === "cardano") ?? LIVE_CHAINS[0];
  const [syncCounts, shardAudit, catalogIncomplete] = primaryChain
    ? await Promise.all([
        countSyncFailuresByReason(primaryChain),
        auditSyncFailurePolicyShards(primaryChain),
        countCatalogIncompleteWithFailures(primaryChain),
      ])
    : [
        { chain: {}, market: {}, retryableTotal: 0 },
        { missingPolicyShard: 0, missingPolicyId: 0, total: 0, samples: [] },
        0,
      ];
  const snapshot: HealthSnapshot = {
    at: new Date(now).toISOString(),
    atMs: now,
    external: { demeter, koios },
    syncFailures: {
      retryableTotal: syncCounts.retryableTotal,
      chain: syncCounts.chain,
      market: syncCounts.market,
      missingPolicyShard: shardAudit.missingPolicyShard,
      catalogIncompleteWithFailures: catalogIncomplete,
    },
    pipelines: {},
  };

  for (const chain of LIVE_CHAINS) {
    if (!chainIndexerReady(chain)) continue;
    const addresses = chain === "cardano" ? marketWatchAddresses() : [];
    const discover = await readDiscoverAddresses(chain);
    const shards = await Promise.all(POLICY_SHARDS.map((shard) => readPolicyShard(chain, shard)));
    const home = await fetchHome();
    const addressMap = Object.fromEntries(
      addresses.map((address) => [
        address,
        discover[address] ?? {
          cursor: 0,
          caughtUp: false,
          leaseUntil: 0,
          market: "wait" as const,
          marketCursor: 0,
          marketLeaseUntil: 0,
        },
      ]),
    );
    const busyShards = shards.filter((row) => (row.leaseUntil ?? 0) > now).length;

    snapshot.pipelines[chain] = {
      chain: {
        run: runFields(await fetchChainRun(chain)),
        mintDiscover: await fetchMintDiscoverState(chain),
        inProcess: await isChainIndexerInProcess(chain, now),
        blocked: await isChainIndexerBlocked(chain, now),
        shards: shards.map((row, i) => ({
          shard: POLICY_SHARDS[i]!,
          after: row.after,
          leaseUntil: row.leaseUntil,
          idleUntil: row.idleUntil,
          currentPolicy: row.currentPolicy,
        })),
        busyShards,
        discoverLeases: Object.values(discover).filter((row) => row.leaseUntil > now).length,
      },
      market: {
        run: runFields(await fetchMarketRun(chain)),
        watchAddresses: addresses.length,
        inProcess: addresses.length
          ? await isMarketIndexerInProcess(chain, addresses, now)
          : false,
        ...summarizeMarketAddresses(addressMap, now),
        addressRows: Object.fromEntries(
          Object.entries(addressMap).map(([address, row]) => [
            address,
            {
              market: row.market,
              marketCursor: row.marketCursor,
              marketLeaseUntil: row.marketLeaseUntil,
              marketWindow: row.marketWindow,
            },
          ]),
        ),
      },
      home: home
        ? {
            collections: home.collections ?? 0,
            assets: home.assets ?? 0,
            listings: home.listings ?? 0,
            sales: home.sales ?? 0,
            volumeLovelace: home.volumeLovelace ?? 0,
          }
        : null,
    };
  }

  return snapshot;
}

/** Compact one-line summary for watch.jsonl / agent ticks. */
export function compactHealth(
  snapshot: HealthSnapshot,
  prevAddressRows?: Record<string, AddressSnapshot>,
) {
  const cardano = snapshot.pipelines.cardano;
  if (!cardano) return { at: snapshot.at, error: "no cardano pipeline" };
  const { chain, market, home } = cardano;
  const leasedShards = chain.shards
    .filter((s) => s.leaseUntil > snapshot.atMs)
    .map((s) => ({
      shard: s.shard,
      policy: s.currentPolicy?.slice(0, 8),
      after: s.after?.slice(0, 12),
    }));
  const activeVenue = Object.entries(market.addressRows).find(
    ([, row]) => row.marketLeaseUntil > snapshot.atMs,
  );
  const stallSuspects = marketStallSuspects(
    market.addressRows,
    prevAddressRows,
    snapshot.atMs,
  );
  return {
    at: snapshot.at,
    external: snapshot.external,
    syncFailures: snapshot.syncFailures,
    chain: {
      runId: chain.run?.runId,
      phase: chain.run?.phase,
      assets: chain.run?.assets ?? 0,
      scanned: chain.run?.scanned ?? 0,
      mintDiscover: chain.mintDiscover,
      inProcess: chain.inProcess,
      blocked: chain.blocked,
      busyShards: chain.busyShards,
      leasedShards,
    },
    market: {
      runId: market.run?.runId,
      phase: market.run?.phase,
      byKind: market.byKind,
      idleListings: market.idleListings,
      activeLeases: market.activeLeases,
      openWindows: market.openWindows,
      pendingUnits: market.pendingUnits,
      inProcess: market.inProcess,
      scanned: market.run?.scanned ?? 0,
      listings: market.run?.listings ?? 0,
      sales: market.run?.sales ?? 0,
      activeVenue: activeVenue
        ? {
            address: `${activeVenue[0].slice(0, 12)}…`,
            market: activeVenue[1].market,
            cursor: activeVenue[1].marketCursor,
            pending: activeVenue[1].marketWindow?.pending ?? 0,
          }
        : null,
      /** Deadlock regression: inProcess true with 0 leases/windows. */
      deadlockSuspect: market.inProcess && market.activeLeases === 0 && market.openWindows === 0,
      /** Lease held with flat cursor vs prior tick — check Phase 2 heal logs. */
      marketStallSuspect: stallSuspects.length > 0,
      marketStallSuspects: stallSuspects.map((row) => ({
        address: `${row.address.slice(0, 12)}…`,
        market: row.market,
        cursor: row.marketCursor,
      })),
    },
    home,
  };
}

async function main(): Promise<void> {
  if (!firebaseConfigured()) {
    console.error("Firebase not configured");
    process.exit(1);
  }
  const full = process.argv.includes("--full");
  const snapshot = await collectHealthSnapshot();
  console.log(JSON.stringify(full ? snapshot : compactHealth(snapshot), null, 2));
}

const isDirect =
  process.argv[1]?.endsWith("monitor-indexer-health.ts") ||
  process.argv[1]?.endsWith("monitor-indexer-health.js");

if (isDirect) {
  main().catch((error) => {
    console.error(error);
    process.exit(1);
  });
}
