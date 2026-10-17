import type {
  ChainHistory,
  ChainRepair,
  ChainShard,
  ChainSnapshot,
  ClusterSnapshot,
  DeploymentResource,
  ErrorCounts,
  ErrorPage,
  IndexerErrorRow,
  IndexersSnapshot,
  MarketAddress,
  MarketDetail,
  MarketSnapshot,
  NamespaceResource,
  PodResource,
  PolicyDetail,
  PolicyPage,
  PolicySummary,
  PostgresDisk,
  QueueCounts,
  SeriesPoint,
  SeriesRange,
  SeriesSnapshot,
  SeriesSource,
  WorkWindow,
} from "@/lib/types";

export class ParseError extends Error {
  constructor(message: string) {
    super(message);
    this.name = "ParseError";
  }
}

function asRecord(value: unknown): Record<string, unknown> | null {
  if (typeof value !== "object" || value === null || Array.isArray(value)) return null;
  return value as Record<string, unknown>;
}

function requireRecord(value: unknown, label: string): Record<string, unknown> {
  const row = asRecord(value);
  if (!row) throw new ParseError(`${label} is missing`);
  return row;
}

export function num(value: unknown): number | null {
  return typeof value === "number" && Number.isFinite(value) ? value : null;
}

export function str(value: unknown): string | null {
  return typeof value === "string" && value ? value : null;
}

function bool(value: unknown): boolean | null {
  return typeof value === "boolean" ? value : null;
}

function cursorValue(value: unknown): string | null {
  if (typeof value === "string" && value) return value;
  if (typeof value === "number" && Number.isFinite(value)) return String(value);
  return null;
}

function timeValue(value: unknown): string | null {
  if (typeof value === "string" && value) return value;
  if (typeof value === "number" && Number.isFinite(value)) return new Date(value).toISOString();
  return null;
}

function mapRecords<T>(value: unknown, label: string, map: (row: Record<string, unknown>) => T | null): { rows: T[] | null; dropped: number } {
  if (value == null) return { rows: null, dropped: 0 };
  if (!Array.isArray(value)) throw new ParseError(`${label} is not a list`);
  const rows: T[] = [];
  let dropped = 0;
  for (const item of value) {
    const row = asRecord(item);
    if (!row) {
      dropped += 1;
      continue;
    }
    const mapped = map(row);
    if (mapped == null) dropped += 1;
    else rows.push(mapped);
  }
  return { rows, dropped };
}

function parseQueue(value: unknown): QueueCounts {
  const row = asRecord(value);
  if (!row) return { ready: null, leased: null, delayed: null, unfinished: null };
  return {
    ready: num(row.ready),
    leased: num(row.leased),
    delayed: num(row.delayed),
    unfinished: num(row.unfinished),
  };
}

function parseErrorCounts(value: unknown): ErrorCounts {
  const row = asRecord(value);
  if (!row) return { retryable: null, parked: null };
  return { retryable: num(row.retryable), parked: num(row.parked) };
}

function parseErrorRow(row: Record<string, unknown>): IndexerErrorRow | null {
  const parsed: IndexerErrorRow = {
    source: str(row.source),
    pipeline: str(row.pipeline),
    entityType: str(row.entityType),
    policy: str(row.policy),
    address: str(row.address),
    message: str(row.message),
    failedAt: timeValue(row.failedAt),
    parked: bool(row.parked),
    retryable: bool(row.retryable),
  };
  if (!parsed.source && !parsed.pipeline && !parsed.message && !parsed.policy && !parsed.address && parsed.failedAt == null && parsed.parked == null && parsed.retryable == null) {
    return null;
  }
  return parsed;
}

function parseWindow(row: Record<string, unknown>, index: number): WorkWindow | null {
  const rawId = row.id;
  const id =
    str(rawId) ??
    (typeof rawId === "number" && Number.isFinite(rawId) ? String(rawId) : null) ??
    (num(row.startSlot) != null || num(row.endSlot) != null ? `slots-${num(row.startSlot) ?? "unknown"}-${num(row.endSlot) ?? "unknown"}-${index}` : null);
  if (!id) return null;
  return {
    id,
    startSlot: num(row.startSlot),
    endSlot: num(row.endSlot),
    pending: num(row.pending),
    completed: num(row.completed),
    progress: num(row.progress),
  };
}

function parsePod(row: Record<string, unknown>): PodResource | null {
  const name = str(row.name);
  if (!name) return null;
  return {
    name,
    cpuMillis: num(row.cpuMillis),
    memoryBytes: num(row.memoryBytes),
    cpuRequestMillis: num(row.cpuRequestMillis),
    memoryRequestBytes: num(row.memoryRequestBytes),
    ready: bool(row.ready),
  };
}

function parseDeployment(row: Record<string, unknown>): { deployment: DeploymentResource; dropped: number } | null {
  const name = str(row.name);
  if (!name) return null;
  const pods = mapRecords(row.pods, "Pods", parsePod);
  return {
    dropped: pods.dropped,
    deployment: {
      name,
      replicas: num(row.replicas),
      ready: num(row.ready),
      cpuMillis: num(row.cpuMillis),
      memoryBytes: num(row.memoryBytes),
      cpuRequestMillis: num(row.cpuRequestMillis),
      memoryRequestBytes: num(row.memoryRequestBytes),
      pods: pods.rows,
    },
  };
}

function parseDisk(value: unknown): PostgresDisk {
  const postgres = asRecord(asRecord(value)?.postgres);
  if (!postgres) {
    return { logicalBytes: null, pvcCapacityBytes: null, volumeUsedBytes: null, coverage: null };
  }
  return {
    logicalBytes: num(postgres.logicalBytes),
    pvcCapacityBytes: num(postgres.pvcCapacityBytes),
    volumeUsedBytes: num(postgres.volumeUsedBytes),
    coverage: str(postgres.coverage),
  };
}

export function parseCluster(value: unknown): ClusterSnapshot {
  const raw = requireRecord(value, "Cluster");
  const coverage = asRecord(raw.coverage);
  const totals = asRecord(raw.totals);
  let omitted = 0;
  const namespaces = mapRecords(raw.namespaces, "Namespaces", (row) => {
    const name = str(row.name);
    if (!name) return null;
    const deployments = mapRecords(row.deployments, "Deployments", parseDeployment);
    omitted += deployments.dropped;
    for (const item of deployments.rows ?? []) omitted += item.dropped;
    return {
      name,
      cpuMillis: num(row.cpuMillis),
      memoryBytes: num(row.memoryBytes),
      deployments: deployments.rows?.map((item) => item.deployment) ?? null,
    } satisfies NamespaceResource;
  });
  omitted += namespaces.dropped;
  return {
    sampledAt: timeValue(raw.sampledAt),
    coverage: {
      metrics: str(coverage?.metrics),
      monitoring: str(coverage?.monitoring),
      tip: str(coverage?.tip),
    },
    totals: {
      cpuMillis: num(totals?.cpuMillis),
      memoryBytes: num(totals?.memoryBytes),
      cpuRequestMillis: num(totals?.cpuRequestMillis),
      memoryRequestBytes: num(totals?.memoryRequestBytes),
    },
    disk: { postgres: parseDisk(raw.disk) },
    namespaces: namespaces.rows,
    omitted,
  };
}

function seriesSource(value: unknown): SeriesSource {
  if (value === "monitoring" || value === "samples" || value === "unavailable") return value;
  return "unavailable";
}

function seriesRange(value: unknown): SeriesRange | null {
  if (value === "1h" || value === "24h" || value === "7d") return value;
  return null;
}

export function parseSeries(value: unknown): SeriesSnapshot {
  const raw = requireRecord(value, "Series");
  const points = mapRecords(raw.points, "Points", (row) => {
    const point: SeriesPoint = {
      t: timeValue(row.t),
      cpuMillis: num(row.cpuMillis),
      memoryBytes: num(row.memoryBytes),
      diskUsedBytes: num(row.diskUsedBytes),
    };
    return point;
  });
  return {
    range: seriesRange(raw.range),
    source: seriesSource(raw.source),
    points: points.rows,
    omitted: points.dropped,
  };
}

function parseHistory(value: unknown): ChainHistory {
  const row = asRecord(value);
  if (!row) return { height: null, slot: null, coveredSlot: null, hash: null };
  return {
    height: num(row.height),
    slot: num(row.slot),
    coveredSlot: num(row.coveredSlot),
    hash: str(row.hash),
  };
}

function parseRepair(value: unknown): ChainRepair {
  const row = asRecord(value);
  if (!row) return { state: null, height: null, slot: null, targetHeight: null, targetSlot: null };
  return {
    state: str(row.state),
    height: num(row.height),
    slot: num(row.slot),
    targetHeight: num(row.targetHeight),
    targetSlot: num(row.targetSlot),
  };
}

function parseShard(row: Record<string, unknown>): ChainShard | null {
  const shard = typeof row.shard === "number" && Number.isFinite(row.shard) ? String(row.shard) : str(row.shard);
  if (!shard) return null;
  return { shard, currentPolicy: str(row.currentPolicy), leaseUntil: timeValue(row.leaseUntil) };
}

function parseChain(value: unknown): { chain: ChainSnapshot; dropped: number } | null {
  const row = asRecord(value);
  if (!row) return null;
  const queues = asRecord(row.queues);
  const windows = asRecord(row.windows);
  const catalog = asRecord(row.catalog);
  const shards = mapRecords(row.shards, "Shards", parseShard);
  return {
    dropped: shards.dropped,
    chain: {
      height: num(row.height),
      slot: num(row.slot),
      hash: str(row.hash),
      updatedAt: timeValue(row.updatedAt),
      tipSlot: num(row.tipSlot),
      lagSlots: num(row.lagSlots),
      stabilitySlots: num(row.stabilitySlots),
      history: parseHistory(row.history),
      repair: parseRepair(row.repair),
      shards: shards.rows,
      queues: {
        discover: parseQueue(queues?.discover),
        policy: parseQueue(queues?.policy),
        asset: parseQueue(queues?.asset),
      },
      windows: { open: num(windows?.open), pendingAssets: num(windows?.pendingAssets) },
      errors: parseErrorCounts(row.errors),
      catalog: { incomplete: num(catalog?.incomplete), gapParked: num(catalog?.gapParked) },
    },
  };
}

function parseAddress(row: Record<string, unknown>): MarketAddress | null {
  const address = str(row.address);
  if (!address) return null;
  return {
    address,
    createdSlot: num(row.createdSlot),
    spentSlot: num(row.spentSlot),
    targetSlot: num(row.targetSlot),
    openWindows: num(row.openWindows),
    pending: num(row.pending),
  };
}

function parseMarket(value: unknown): { market: MarketSnapshot; dropped: number } | null {
  const row = asRecord(value);
  if (!row) return null;
  const queues = asRecord(row.queues);
  const addresses = mapRecords(row.addresses, "Addresses", parseAddress);
  return {
    dropped: addresses.dropped,
    market: {
      queues: { market: parseQueue(queues?.market), item: parseQueue(queues?.item) },
      errors: parseErrorCounts(row.errors),
      addresses: addresses.rows,
    },
  };
}

export function parseIndexers(value: unknown): IndexersSnapshot {
  const raw = requireRecord(value, "Indexers");
  const chain = parseChain(raw.chain);
  const market = parseMarket(raw.market);
  return {
    chain: chain?.chain ?? null,
    market: market?.market ?? null,
    omitted: (chain?.dropped ?? 0) + (market?.dropped ?? 0),
  };
}

function parsePolicySummary(row: Record<string, unknown>): PolicySummary | null {
  const policy = str(row.policy);
  if (!policy) return null;
  return {
    policy,
    pendingAssets: num(row.pendingAssets),
    openWindows: num(row.openWindows),
    progress: num(row.progress),
    assetsComplete: num(row.assetsComplete),
    cursorSlot: num(row.cursorSlot),
    gapParked: num(row.gapParked),
    syncStatus: str(row.syncStatus),
    errors: num(row.errors),
  };
}

export function parsePolicyPage(value: unknown): PolicyPage {
  const raw = requireRecord(value, "Policies");
  const policies = mapRecords(raw.policies, "Policies", parsePolicySummary);
  return {
    policies: policies.rows,
    nextCursor: cursorValue(raw.nextCursor),
    omitted: policies.dropped,
  };
}

export function parsePolicyDetail(value: unknown): PolicyDetail {
  const raw = requireRecord(value, "Policy");
  const policy = str(raw.policy);
  if (!policy) throw new ParseError("Policy id is missing");
  let index = 0;
  const windows = mapRecords(raw.windows, "Windows", (row) => parseWindow(row, index++));
  const errors = mapRecords(raw.errors, "Errors", parseErrorRow);
  return {
    policy,
    windows: windows.rows,
    errors: errors.rows,
    omitted: windows.dropped + errors.dropped,
  };
}

export function parseMarketDetail(value: unknown): MarketDetail {
  const raw = requireRecord(value, "Venue");
  const address = str(raw.address);
  if (!address) throw new ParseError("Venue address is missing");
  let index = 0;
  const windows = mapRecords(raw.windows, "Windows", (row) => parseWindow(row, index++));
  const errors = mapRecords(raw.errors, "Errors", parseErrorRow);
  return {
    address,
    createdSlot: num(raw.createdSlot),
    spentSlot: num(raw.spentSlot),
    tipSlot: num(raw.tipSlot),
    windows: windows.rows,
    errors: errors.rows,
    omitted: windows.dropped + errors.dropped,
  };
}

export function parseErrors(value: unknown): ErrorPage {
  const raw = requireRecord(value, "Errors");
  const errors = mapRecords(raw.errors, "Errors", parseErrorRow);
  return { errors: errors.rows, omitted: errors.dropped };
}
