/** Security parameter k. Blocks inside this many slots of the tip are not committed. */
export const BLOCK_STABILITY_SLOTS = 2160;

/** Stop a queue message before the coordinator's 150s limit. */
export const BLOCK_DISCOVER_BUDGET_MS = 90_000;

/** After a block queues at least this many asset syncs, let workers catch up. */
export const MINT_HEAVY_UNITS = 48;

export const BLOCK_CURSOR_ORIGIN: BlockPoint = { height: -1, slot: 0, blockHash: "" };

export type BlockPoint = {
  height: number;
  slot: number;
  blockHash: string;
};

export type MintUnit = {
  policyId: string;
  assetName: string;
  unit: string;
  quantity: string;
};

export type ChainTransaction = {
  id: string;
  mints: Array<{ policyId: string; assetName: string; quantity: bigint }>;
};

export type ChainBlock = {
  height: number;
  slot: number;
  hash: string;
  transactions: ChainTransaction[];
};

export type ChainTip = { slot: number; hash: string };

export type ChainSyncPoint = { origin: true } | { slot: number; hash: string };

export type PullEvent =
  | { type: "forward"; block: ChainBlock; tip: ChainTip }
  | { type: "backward"; point: ChainSyncPoint; tip: ChainTip }
  | { type: "intersection-miss" }
  | { type: "error"; message: string };

export type WalkStop =
  | "tip"
  | "backward"
  | "intersection"
  | "gap"
  | "parse"
  | "enqueue"
  | "budget"
  | "mint-heavy"
  | "backpressure"
  | "stale"
  | "commit-rejected";

const BLOCK_HASH = /^[0-9a-f]{64}$/;

export function blockDiscoverJobIsStale(storedHeight: number, fromHeight: number): boolean {
  return fromHeight < storedHeight;
}

/** Apply `proposed` only when it is the next height. Never rewinds and never wraps to 0. */
export function applyBlockPoint(stored: BlockPoint, proposed: BlockPoint): BlockPoint | null {
  if (!Number.isInteger(proposed.height) || proposed.height < 0) return null;
  if (proposed.height !== stored.height + 1) return null;
  if (!BLOCK_HASH.test(proposed.blockHash)) return null;
  if (!Number.isInteger(proposed.slot) || proposed.slot < 0) return null;
  if (stored.height >= 0 && proposed.slot < stored.slot) return null;
  return { height: proposed.height, slot: proposed.slot, blockHash: proposed.blockHash };
}

/**
 * Resume at the higher saved point. A missing pair means genesis (next block is 0).
 * A higher height without a block hash is unreadable — callers must not restart at 0.
 */
export function resumeBlockPoint(
  cursor: BlockPoint | null,
  mirror: BlockPoint | null,
): BlockPoint | "unreadable" {
  const points = [cursor, mirror].filter((point): point is BlockPoint => point != null && point.height >= 0);
  if (!points.length) return BLOCK_CURSOR_ORIGIN;
  const best = points.reduce((left, right) => (right.height > left.height ? right : left));
  if (!BLOCK_HASH.test(best.blockHash)) return "unreadable";
  return best;
}

export function parentInsideStabilityWindow(
  stored: BlockPoint,
  tipSlot: number,
  stability = BLOCK_STABILITY_SLOTS,
): boolean {
  if (stored.height < 0) return false;
  return tipSlot - stored.slot <= stability;
}

export function blockInsideStabilityWindow(
  blockSlot: number,
  tipSlot: number,
  stability = BLOCK_STABILITY_SLOTS,
): boolean {
  return tipSlot - blockSlot < stability;
}

export function heightContinues(storedHeight: number, nextHeight: number): boolean {
  return nextHeight === storedHeight + 1;
}

/** A backward step to the point we already stored confirms the intersection. Any other point is a fork. */
export function rollBackwardAction(stored: BlockPoint, point: ChainSyncPoint): "confirm" | "fork" {
  if ("origin" in point) return stored.height < 0 ? "confirm" : "fork";
  if (stored.height < 0) return "fork";
  if (point.slot === stored.slot && point.hash === stored.blockHash) return "confirm";
  return "fork";
}

export function blockDiscoverBackpressured(input: {
  retryableFailures: number;
  leasedShards: number;
  shardCap: number;
}): boolean {
  return input.retryableFailures > input.shardCap || input.leasedShards >= input.shardCap;
}

export function bumpCatalogEpoch(current: number | undefined): number {
  if (typeof current !== "number" || !Number.isInteger(current) || current < 0) return 1;
  return current + 1;
}

/** A newer block's epoch wins. Retryable asset failures keep the collection incomplete. */
export function finishPolicyEpochAllowed(
  storedEpoch: number,
  capturedEpoch: number,
  retryable: number,
): boolean {
  return storedEpoch === capturedEpoch && retryable === 0;
}

export type AssetSyncState = { complete?: boolean; createdAtSlot?: number };

/** Skip assets already indexed unless this block is a later supply change. */
export function unitsNeedingSync(
  units: MintUnit[],
  existing: Map<string, AssetSyncState>,
  blockSlot: number,
): MintUnit[] {
  const needed: MintUnit[] = [];
  for (const unit of units) {
    const row = existing.get(unit.unit);
    if (!row || row.complete !== true) {
      needed.push(unit);
      continue;
    }
    if (row.createdAtSlot != null && blockSlot > row.createdAtSlot) needed.push(unit);
  }
  return needed;
}

export function coalesceMintDeltas(
  deltas: Array<{ policyId: string; assetName: string; quantity: bigint }>,
): MintUnit[] {
  const sums = new Map<string, { policyId: string; assetName: string; quantity: bigint }>();
  for (const delta of deltas) {
    const policyId = delta.policyId.toLowerCase();
    const assetName = delta.assetName.toLowerCase();
    const unit = `${policyId}${assetName}`;
    const prev = sums.get(unit);
    if (prev) prev.quantity += delta.quantity;
    else sums.set(unit, { policyId, assetName, quantity: delta.quantity });
  }
  return [...sums.values()]
    .sort((left, right) => `${left.policyId}${left.assetName}`.localeCompare(`${right.policyId}${right.assetName}`))
    .map((row) => ({
      policyId: row.policyId,
      assetName: row.assetName,
      unit: `${row.policyId}${row.assetName}`,
      quantity: row.quantity.toString(),
    }));
}

export function mintsInBlock(block: ChainBlock): MintUnit[] {
  return coalesceMintDeltas(block.transactions.flatMap((tx) => tx.mints));
}

export function groupHandoffByPolicy(
  units: MintUnit[],
  batchSize: number,
): Array<{ policyId: string; batches: MintUnit[][] }> {
  const byPolicy = new Map<string, MintUnit[]>();
  for (const unit of units) {
    const list = byPolicy.get(unit.policyId) ?? [];
    list.push(unit);
    byPolicy.set(unit.policyId, list);
  }
  return [...byPolicy.entries()]
    .sort((left, right) => left[0].localeCompare(right[0]))
    .map(([policyId, rows]) => {
      const batches: MintUnit[][] = [];
      const size = Math.max(1, batchSize);
      for (let index = 0; index < rows.length; index += size) batches.push(rows.slice(index, index + size));
      return { policyId, batches };
    });
}

export function shouldSelfChainBlockDiscovery(stop: WalkStop, committed: number): boolean {
  if (stop === "budget" || stop === "mint-heavy") return true;
  if (committed > 0 && (stop === "enqueue" || stop === "parse" || stop === "commit-rejected")) return true;
  return false;
}

export type WalkDeps = {
  stored: BlockPoint;
  fromHeight: number;
  tipSlot: number;
  now: () => number;
  deadline: number;
  backpressured: boolean;
  pull: () => Promise<PullEvent>;
  /** Returns how many asset syncs were queued for this block. */
  handoff: (block: ChainBlock, units: MintUnit[]) => Promise<number>;
  commit: (point: BlockPoint) => Promise<boolean>;
};

export type WalkResult = {
  stop: WalkStop;
  committed: BlockPoint[];
  pulled: number;
};

export async function walkBlockDiscovery(deps: WalkDeps): Promise<WalkResult> {
  const committed: BlockPoint[] = [];
  if (blockDiscoverJobIsStale(deps.stored.height, deps.fromHeight)) {
    return { stop: "stale", committed, pulled: 0 };
  }
  if (deps.backpressured) return { stop: "backpressure", committed, pulled: 0 };
  let cursor = deps.stored;
  if (parentInsideStabilityWindow(cursor, deps.tipSlot)) {
    return { stop: "tip", committed, pulled: 0 };
  }
  let pulled = 0;
  while (deps.now() < deps.deadline) {
    let event: PullEvent;
    try {
      event = await deps.pull();
    } catch {
      return { stop: "parse", committed, pulled };
    }
    pulled += 1;
    if (event.type === "error") return { stop: "parse", committed, pulled };
    if (event.type === "intersection-miss") return { stop: "intersection", committed, pulled };
    if (event.type === "backward") {
      if (rollBackwardAction(cursor, event.point) === "confirm") continue;
      return { stop: "backward", committed, pulled };
    }
    if (!heightContinues(cursor.height, event.block.height)) {
      return { stop: "gap", committed, pulled };
    }
    if (blockInsideStabilityWindow(event.block.slot, event.tip.slot)) {
      return { stop: "tip", committed, pulled };
    }
    const units = mintsInBlock(event.block);
    const point: BlockPoint = {
      height: event.block.height,
      slot: event.block.slot,
      blockHash: event.block.hash,
    };
    let enqueued = 0;
    try {
      enqueued = await deps.handoff(event.block, units);
    } catch {
      return { stop: "enqueue", committed, pulled };
    }
    let applied = false;
    try {
      applied = await deps.commit(point);
    } catch {
      return { stop: "enqueue", committed, pulled };
    }
    if (!applied) return { stop: "commit-rejected", committed, pulled };
    committed.push(point);
    cursor = point;
    if (enqueued >= MINT_HEAVY_UNITS) return { stop: "mint-heavy", committed, pulled };
    if (parentInsideStabilityWindow(cursor, event.tip.slot)) return { stop: "tip", committed, pulled };
  }
  return { stop: "budget", committed, pulled };
}
