export const POLL_MS = 10_000;
export const STALE_SAMPLE_MS = 90_000;

export type SeriesRange = "1h" | "24h" | "7d";
export type SeriesSource = "monitoring" | "samples" | "unavailable";

export interface QueueCounts {
  ready: number | null;
  leased: number | null;
  delayed: number | null;
  unfinished: number | null;
}

export interface ErrorCounts {
  retryable: number | null;
  parked: number | null;
}

export interface IndexerErrorRow {
  source: string | null;
  pipeline: string | null;
  entityType: string | null;
  policy: string | null;
  address: string | null;
  message: string | null;
  failedAt: string | null;
  parked: boolean | null;
  retryable: boolean | null;
}

export interface WorkWindow {
  id: string;
  startSlot: number | null;
  endSlot: number | null;
  pending: number | null;
  completed: number | null;
  progress: number | null;
}

export interface PodResource {
  name: string;
  cpuMillis: number | null;
  memoryBytes: number | null;
  cpuRequestMillis: number | null;
  memoryRequestBytes: number | null;
  ready: boolean | null;
}

export interface DeploymentResource {
  name: string;
  replicas: number | null;
  ready: number | null;
  cpuMillis: number | null;
  memoryBytes: number | null;
  cpuRequestMillis: number | null;
  memoryRequestBytes: number | null;
  pods: PodResource[] | null;
}

export interface NamespaceResource {
  name: string;
  cpuMillis: number | null;
  memoryBytes: number | null;
  deployments: DeploymentResource[] | null;
}

export interface PostgresDisk {
  logicalBytes: number | null;
  pvcCapacityBytes: number | null;
  volumeUsedBytes: number | null;
  coverage: string | null;
}

export interface ClusterSnapshot {
  sampledAt: string | null;
  coverage: {
    metrics: string | null;
    monitoring: string | null;
    tip: string | null;
  };
  totals: {
    cpuMillis: number | null;
    memoryBytes: number | null;
    cpuRequestMillis: number | null;
    memoryRequestBytes: number | null;
  };
  disk: { postgres: PostgresDisk };
  namespaces: NamespaceResource[] | null;
  omitted: number;
}

export interface SeriesPoint {
  t: string | null;
  cpuMillis: number | null;
  memoryBytes: number | null;
  diskUsedBytes: number | null;
}

export interface SeriesSnapshot {
  range: SeriesRange | null;
  source: SeriesSource;
  points: SeriesPoint[] | null;
  omitted: number;
}

export interface ChainHistory {
  height: number | null;
  slot: number | null;
  coveredSlot: number | null;
  hash: string | null;
}

export interface ChainRepair {
  state: string | null;
  height: number | null;
  slot: number | null;
  targetHeight: number | null;
  targetSlot: number | null;
}

export interface ChainShard {
  shard: string;
  currentPolicy: string | null;
  leaseUntil: string | null;
}

export interface ChainSnapshot {
  height: number | null;
  slot: number | null;
  hash: string | null;
  updatedAt: string | null;
  tipSlot: number | null;
  lagSlots: number | null;
  stabilitySlots: number | null;
  history: ChainHistory;
  repair: ChainRepair;
  shards: ChainShard[] | null;
  queues: {
    discover: QueueCounts;
    policy: QueueCounts;
    asset: QueueCounts;
  };
  windows: { open: number | null; pendingAssets: number | null };
  errors: ErrorCounts;
  catalog: { incomplete: number | null; gapParked: number | null };
}

export interface MarketAddress {
  address: string;
  createdSlot: number | null;
  spentSlot: number | null;
  targetSlot: number | null;
  openWindows: number | null;
  pending: number | null;
}

export interface MarketSnapshot {
  queues: { market: QueueCounts; item: QueueCounts };
  errors: ErrorCounts;
  addresses: MarketAddress[] | null;
}

export interface IndexersSnapshot {
  chain: ChainSnapshot | null;
  market: MarketSnapshot | null;
  omitted: number;
}

export interface PolicySummary {
  policy: string;
  pendingAssets: number | null;
  openWindows: number | null;
  progress: number | null;
  assetsComplete: number | null;
  cursorSlot: number | null;
  gapParked: number | null;
  syncStatus: string | null;
  errors: number | null;
}

export interface PolicyPage {
  policies: PolicySummary[] | null;
  nextCursor: string | null;
  omitted: number;
}

export interface PolicyDetail {
  policy: string;
  windows: WorkWindow[] | null;
  errors: IndexerErrorRow[] | null;
  omitted: number;
}

export interface MarketDetail {
  address: string;
  createdSlot: number | null;
  spentSlot: number | null;
  tipSlot: number | null;
  windows: WorkWindow[] | null;
  errors: IndexerErrorRow[] | null;
  omitted: number;
}

export interface ErrorPage {
  errors: IndexerErrorRow[] | null;
  omitted: number;
}

export type PollStatus = "loading" | "ready" | "stale" | "error";

export interface PollSnapshot<T> {
  status: PollStatus;
  data: T | null;
  error: string | null;
  updatedAt: number | null;
}
