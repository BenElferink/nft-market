import WebSocket from "ws";
import {
  type ChainBlock,
  type ChainSyncPoint,
  type ChainTip,
  type ChainTransaction,
  type PullEvent,
} from "./block-discover.ts";

const REQUEST_TIMEOUT_MS = 20_000;
const CONNECT_TIMEOUT_MS = 10_000;
const BLOCK_HASH = /^[0-9a-fA-F]{64}$/;

export type OgmiosConfig = {
  url: string;
  apiKey?: string;
};

export type OgmiosIntersection = {
  point: ChainSyncPoint;
  tip: ChainTip;
};

export function ogmiosConfig(env: NodeJS.ProcessEnv = process.env): OgmiosConfig | null {
  const raw = env.OGMIOS_URL?.trim();
  if (!raw) return null;
  const apiKey = env.OGMIOS_API_KEY?.trim();
  return { url: ogmiosWsUrl(raw), ...(apiKey ? { apiKey } : {}) };
}

export function ogmiosWsUrl(url: string): string {
  const trimmed = url.trim().replace(/\/+$/, "");
  if (trimmed.startsWith("https://")) return `wss://${trimmed.slice("https://".length)}`;
  if (trimmed.startsWith("http://")) return `ws://${trimmed.slice("http://".length)}`;
  return trimmed;
}

export function intersectionPoints(
  stored: { height: number; slot: number; blockHash: string },
): Array<{ slot: number; id: string } | "origin"> {
  if (stored.height < 0 || !BLOCK_HASH.test(stored.blockHash)) return ["origin"];
  return [{ slot: stored.slot, id: stored.blockHash }];
}

type ParseFailure = { ok: false; reason: "short tx list" | "parse error" };

export function parseChainBlock(input: unknown): { ok: true; block: ChainBlock } | ParseFailure {
  if (!input || typeof input !== "object") return { ok: false, reason: "parse error" };
  const row = input as Record<string, unknown>;
  const hash = stringField(row.id) ?? stringField(row.hash);
  const height = integerField(row.height);
  const slot = integerField(row.slot);
  if (!hash || !BLOCK_HASH.test(hash) || height == null || height < 0 || slot == null || slot < 0) {
    return { ok: false, reason: "parse error" };
  }
  if (row.transactions == null) {
    const declared = declaredTransactionCount(row);
    if (declared != null && declared !== 0) return { ok: false, reason: "short tx list" };
    return { ok: true, block: { height, slot, hash: hash.toLowerCase(), transactions: [] } };
  }
  if (!Array.isArray(row.transactions)) return { ok: false, reason: "parse error" };
  const declared = declaredTransactionCount(row);
  if (declared != null && declared !== row.transactions.length) return { ok: false, reason: "short tx list" };
  const transactions: ChainTransaction[] = [];
  for (const entry of row.transactions) {
    const parsed = parseTransaction(entry);
    if (!parsed) return { ok: false, reason: "parse error" };
    transactions.push(parsed);
  }
  return { ok: true, block: { height, slot, hash: hash.toLowerCase(), transactions } };
}

export type OgmiosEvent =
  | { type: "intersection"; point: ChainSyncPoint; tip: ChainTip }
  | PullEvent;

export function parseOgmiosEnvelope(input: unknown): OgmiosEvent {
  if (!input || typeof input !== "object") return { type: "error", message: "parse error" };
  const row = input as { error?: { code?: unknown; message?: unknown }; result?: unknown };
  if (row.error && typeof row.error === "object") {
    if (row.error.code === 1000) return { type: "intersection-miss" };
    const message = typeof row.error.message === "string" ? row.error.message : "ogmios error";
    return { type: "error", message };
  }
  const result = row.result && typeof row.result === "object" ? (row.result as Record<string, unknown>) : (row as Record<string, unknown>);
  if ("intersection" in result || result.intersection === null) {
    if (result.intersection == null) return { type: "intersection-miss" };
    const point = parsePoint(result.intersection);
    const tip = parseTip(result.tip);
    if (!point || !tip) return { type: "error", message: "parse error" };
    return { type: "intersection", point, tip };
  }
  if (result.direction === "backward") {
    const point = parsePoint(result.point);
    const tip = parseTip(result.tip);
    if (!point || !tip) return { type: "error", message: "parse error" };
    return { type: "backward", point, tip };
  }
  if (result.direction === "forward") {
    const parsed = parseChainBlock(result.block);
    const tip = parseTip(result.tip);
    if (!parsed.ok) return { type: "error", message: parsed.reason };
    if (!tip) return { type: "error", message: "parse error" };
    return { type: "forward", block: parsed.block, tip };
  }
  return { type: "error", message: "parse error" };
}

export type ChainSyncSession = {
  tip: ChainTip;
  next: () => Promise<PullEvent>;
  close: () => void;
};

export async function connectChainSync(
  cfg: OgmiosConfig,
  stored: { height: number; slot: number; blockHash: string },
): Promise<ChainSyncSession | { ok: false; reason: "intersection" | "error"; message: string }> {
  const ws = await openSocket(cfg);
  const rpc = createRpc(ws);
  try {
    const raw = await rpc("findIntersection", { points: intersectionPoints(stored) });
    const event = parseOgmiosEnvelope(raw);
    if (event.type === "intersection-miss") {
      ws.close();
      return { ok: false, reason: "intersection", message: "intersection not found" };
    }
    if (event.type !== "intersection") {
      ws.close();
      const message = event.type === "error" ? event.message : "parse error";
      return { ok: false, reason: "error", message };
    }
    return {
      tip: event.tip,
      next: async () => {
        const nextRaw = await rpc("nextBlock", {});
        const nextEvent = parseOgmiosEnvelope(nextRaw);
        if (nextEvent.type === "intersection") return { type: "error", message: "parse error" };
        return nextEvent;
      },
      close: () => ws.close(),
    };
  } catch (error) {
    ws.close();
    const message = error instanceof Error ? error.message : "ogmios failed";
    return { ok: false, reason: "error", message };
  }
}

function openSocket(cfg: OgmiosConfig): Promise<WebSocket> {
  return new Promise((resolve, reject) => {
    const headers = cfg.apiKey ? { "dmtr-api-key": cfg.apiKey } : undefined;
    const ws = new WebSocket(cfg.url, { headers });
    const timer = setTimeout(() => {
      ws.terminate();
      reject(new Error("Ogmios connect timeout"));
    }, CONNECT_TIMEOUT_MS);
    ws.once("open", () => {
      clearTimeout(timer);
      resolve(ws);
    });
    ws.once("error", (error: Error) => {
      clearTimeout(timer);
      reject(error);
    });
  });
}

function createRpc(ws: WebSocket): (method: string, params: object) => Promise<unknown> {
  let nextId = 1;
  const pending = new Map<number, { resolve: (value: unknown) => void; reject: (error: Error) => void; timer: ReturnType<typeof setTimeout> }>();
  ws.on("message", (data: WebSocket.RawData) => {
    let parsed: { id?: unknown };
    try {
      parsed = JSON.parse(data.toString()) as { id?: unknown };
    } catch {
      for (const waiter of pending.values()) {
        clearTimeout(waiter.timer);
        waiter.reject(new Error("parse error"));
      }
      pending.clear();
      return;
    }
    if (typeof parsed.id !== "number") return;
    const waiter = pending.get(parsed.id);
    if (!waiter) return;
    pending.delete(parsed.id);
    clearTimeout(waiter.timer);
    waiter.resolve(parsed);
  });
  ws.on("close", () => {
    for (const waiter of pending.values()) {
      clearTimeout(waiter.timer);
      waiter.reject(new Error("Ogmios socket closed"));
    }
    pending.clear();
  });
  return (method, params) =>
    new Promise((resolve, reject) => {
      const id = nextId;
      nextId += 1;
      const timer = setTimeout(() => {
        pending.delete(id);
        reject(new Error(`Ogmios ${method} timeout`));
      }, REQUEST_TIMEOUT_MS);
      pending.set(id, { resolve, reject, timer });
      ws.send(JSON.stringify({ jsonrpc: "2.0", method, params, id }));
    });
}

function parseTransaction(input: unknown): ChainTransaction | null {
  if (!input || typeof input !== "object") return null;
  const row = input as Record<string, unknown>;
  const id = stringField(row.id);
  if (!id) return null;
  const body = row.body && typeof row.body === "object" ? (row.body as Record<string, unknown>) : undefined;
  const mint = row.mint ?? body?.mint;
  if (mint == null) return { id, mints: [] };
  const mints = parseMintMap(mint);
  if (!mints) return null;
  return { id, mints };
}

function parseMintMap(input: unknown): ChainTransaction["mints"] | null {
  if (!input || typeof input !== "object" || Array.isArray(input)) return null;
  const mints: ChainTransaction["mints"] = [];
  for (const [policyKey, assets] of Object.entries(input as Record<string, unknown>)) {
    if (!/^[0-9a-fA-F]{56}$/.test(policyKey)) return null;
    if (!assets || typeof assets !== "object" || Array.isArray(assets)) return null;
    for (const [nameKey, quantity] of Object.entries(assets as Record<string, unknown>)) {
      if (nameKey !== "" && !/^[0-9a-fA-F]+$/.test(nameKey)) return null;
      if (nameKey.length % 2 !== 0) return null;
      const parsed = parseQuantity(quantity);
      if (parsed == null) return null;
      mints.push({
        policyId: policyKey.toLowerCase(),
        assetName: nameKey.toLowerCase(),
        quantity: parsed,
      });
    }
  }
  return mints;
}

function parseQuantity(value: unknown): bigint | null {
  if (typeof value === "bigint") return value;
  if (typeof value === "number" && Number.isInteger(value)) return BigInt(value);
  if (typeof value === "string" && /^-?\d+$/.test(value)) return BigInt(value);
  return null;
}

function declaredTransactionCount(row: Record<string, unknown>): number | null {
  const count = integerField(row.transactionCount) ?? integerField(row.txCount);
  return count;
}

function parsePoint(value: unknown): ChainSyncPoint | null {
  if (value === "origin") return { origin: true };
  if (!value || typeof value !== "object") return null;
  const row = value as { slot?: unknown; id?: unknown; hash?: unknown };
  const slot = integerField(row.slot);
  const hash = stringField(row.id) ?? stringField(row.hash);
  if (slot == null || slot < 0 || !hash || !BLOCK_HASH.test(hash)) return null;
  return { slot, hash: hash.toLowerCase() };
}

function parseTip(value: unknown): ChainTip | null {
  const point = parsePoint(value);
  if (!point || "origin" in point) return null;
  return { slot: point.slot, hash: point.hash };
}

function stringField(value: unknown): string | null {
  return typeof value === "string" && value ? value : null;
}

function integerField(value: unknown): number | null {
  return typeof value === "number" && Number.isInteger(value) ? value : null;
}
