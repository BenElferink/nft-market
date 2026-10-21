import catalog from "../../../backend/registry/market-profiles.json";
import { marketAddressIdentity } from "./market-address.ts";

export type MarketAction = "buy" | "unlist" | "migrate" | "acceptOffer" | "cancelOffer";
export type MarketProfile = {
  id: string; venue: string; network: "mainnet" | "preprod" | "preview";
  paymentHash: string; language: "PlutusV1" | "PlutusV2" | "PlutusV3" | "Native";
  role: "ask" | "offer" | "swap" | "market" | "fee" | "treasury" | "configuration" | "mint";
  abi: string; actions: Readonly<Record<MarketAction, boolean>>;
  migration: "atomic" | "staged" | "none";
  composition: "open" | "same-script" | "single-order";
  maxOrders: number;
  evidence: { source?: string; revision?: string; vectors: readonly string[]; ticket: string; reason: string };
};

const actions: readonly MarketAction[] = ["buy", "unlist", "migrate", "acceptOffer", "cancelOffer"];
function record(value: unknown): value is Record<string, unknown> { return typeof value === "object" && value !== null && !Array.isArray(value); }
function profile(value: unknown): value is MarketProfile {
  if (!record(value) || !record(value.actions) || !record(value.evidence)) return false;
  return typeof value.id === "string" && typeof value.venue === "string" && typeof value.abi === "string" &&
    typeof value.paymentHash === "string" && /^[a-f0-9]{56}$/.test(value.paymentHash) &&
    ["mainnet", "preprod", "preview"].includes(String(value.network)) &&
    ["PlutusV1", "PlutusV2", "PlutusV3", "Native"].includes(String(value.language)) &&
    ["ask", "offer", "swap", "market", "fee", "treasury", "configuration", "mint"].includes(String(value.role)) &&
    ["atomic", "staged", "none"].includes(String(value.migration)) &&
    ["open", "same-script", "single-order"].includes(String(value.composition)) &&
    Number.isInteger(value.maxOrders) && Number(value.maxOrders) >= 1 && Number(value.maxOrders) <= 10 &&
    Object.keys(value.actions).length === actions.length && actions.every(action => typeof value.actions === "object" && value.actions !== null && action in value.actions && typeof Reflect.get(value.actions, action) === "boolean") &&
    typeof value.evidence.ticket === "string" && /^NFT-[0-9]+$/.test(value.evidence.ticket) &&
    typeof value.evidence.reason === "string" && value.evidence.reason.length > 0 &&
    Array.isArray(value.evidence.vectors) && value.evidence.vectors.every(vector => typeof vector === "string" && /^[a-f0-9]{64}$/.test(vector));
}

/** The same reviewed deployment catalog is embedded in Go and bundled in the browser. */
export const MARKET_PROFILES: readonly MarketProfile[] = (() => {
  if (catalog.version !== 1) throw new Error("Unsupported marketplace deployment catalog.");
  const ids = new Set<string>(), hashes = new Set<string>();
  return Object.freeze(catalog.profiles.map(raw => {
    if (!profile(raw)) throw new Error("Invalid marketplace deployment profile.");
    const key = `${raw.network}:${raw.paymentHash}`;
    if (ids.has(raw.id) || hashes.has(key)) throw new Error("Duplicate marketplace deployment profile.");
    ids.add(raw.id); hashes.add(key);
    if (["fee", "treasury", "configuration", "mint"].includes(raw.role) && actions.some(action => raw.actions[action])) throw new Error("Marketplace dependency cannot authorize orders.");
    return Object.freeze({ ...raw, actions: Object.freeze({ ...raw.actions }), evidence: Object.freeze({ ...raw.evidence, vectors: Object.freeze([...raw.evidence.vectors]) }) });
  }));
})();

export function marketProfileById(id: string): MarketProfile | null { return MARKET_PROFILES.find(item => item.id === id) ?? null; }
export function marketProfileByHash(hash: string, language: string, network: string): MarketProfile | null { return MARKET_PROFILES.find(item => item.paymentHash === hash && item.language === language && item.network === network) ?? null; }
export function marketProfileCan(id: string, action: MarketAction): boolean { return marketProfileById(id)?.actions[action] === true; }

/** Presentation only. Builders/validators independently authenticate live script and datum. */
export function marketOrderCan(order: { venue: string; marketProfile?: string; marketAddress?: string }, action: MarketAction): boolean {
  if (order.venue === "aggro") return action !== "migrate";
  if (!order.marketProfile) return false;
  const p = marketProfileById(order.marketProfile);
  const identity = order.marketAddress ? marketAddressIdentity(order.marketAddress) : null;
  return p?.venue === order.venue && p.actions[action] === true && identity?.network === p.network && identity.paymentHash === p.paymentHash;
}

export function marketActionReason(order: { venue: string; marketProfile?: string; marketAddress?: string }, action: MarketAction): string | undefined {
  if (marketOrderCan(order, action)) return undefined;
  const p = order.marketProfile ? marketProfileById(order.marketProfile) : null;
  return p?.venue === order.venue ? "Trading on this contract version is awaiting verification." : "Trading is unavailable for this order.";
}

export type MarketComposition = { compatible: true } | { compatible: false; reason: string };
/** No automatic partition/submission: the caller must review each separate transaction. */
export function marketComposition(orders: readonly { venue: string; marketProfile?: string }[], _action: MarketAction): MarketComposition {
  if (!orders.length) return { compatible: false, reason: "Choose at least one order." };
  const profiles = orders.map(order => order.venue === "aggro" ? null : order.marketProfile ? marketProfileById(order.marketProfile) : undefined);
  if (profiles.some(p => p === undefined)) return { compatible: false, reason: "An order has no verified contract profile." };
  for (const p of profiles) if (p && profiles.filter(other => other?.id === p.id).length > p.maxOrders) return { compatible: false, reason: `This contract supports at most ${p.maxOrders} order${p.maxOrders === 1 ? "" : "s"} per transaction. Review separate transactions.` };
  if (orders.length > 1 && profiles.some(p => p?.composition === "single-order")) return { compatible: false, reason: "This contract requires a separate transaction for each order." };
  {
    const restricted = profiles.find(p => p?.composition === "same-script");
    if (restricted && profiles.some(p => p?.id !== restricted.id)) return { compatible: false, reason: "These contracts cannot be spent together. Review separate transactions." };
  }
  if (orders.some(order => order.venue === "aggro") && orders.some(order => order.venue !== "aggro")) return { compatible: false, reason: "Aggro and third-party orders require separate confirmations." };
  if (profiles.some(p => p?.language === "PlutusV1") && profiles.some(p => p?.language !== "PlutusV1")) return { compatible: false, reason: "Legacy contracts require a separate transaction without inline datums." };
  return { compatible: true };
}
