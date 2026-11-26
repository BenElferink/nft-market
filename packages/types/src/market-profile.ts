import catalog from "../../../backend/registry/market-profiles.json";
import compositionCatalog from "../../../backend/registry/market-composition.json";
import { marketAddressIdentity } from "./market-address.ts";

type CoreMarketAction = "buy" | "unlist" | "migrate" | "acceptOffer" | "cancelOffer";
export type MarketAction = CoreMarketAction | "settleAuction";
export type MarketProfile = {
  id: string; venue: string; network: "mainnet" | "preprod" | "preview";
  paymentHash: string; language: "PlutusV1" | "PlutusV2" | "PlutusV3" | "Native";
  role: "ask" | "offer" | "swap" | "market" | "fee" | "treasury" | "configuration" | "mint";
  abi: string; actions: Readonly<Record<CoreMarketAction, boolean> & { settleAuction?: boolean }>;
  migration: "atomic" | "staged" | "none";
  composition: "open" | "same-script" | "single-order";
  maxOrders: number;
  evidence: { source?: string; revision?: string; vectors: readonly string[]; ticket: string; reason: string };
};

const coreActions: readonly CoreMarketAction[] = ["buy", "unlist", "migrate", "acceptOffer", "cancelOffer"];
const actions: readonly MarketAction[] = [...coreActions, "settleAuction"];
function record(value: unknown): value is Record<string, unknown> { return typeof value === "object" && value !== null && !Array.isArray(value); }
function profile(value: unknown): value is MarketProfile {
  if (!record(value) || !record(value.actions) || !record(value.evidence)) return false;
  const gates = value.actions;
  return typeof value.id === "string" && typeof value.venue === "string" && typeof value.abi === "string" &&
    typeof value.paymentHash === "string" && /^[a-f0-9]{56}$/.test(value.paymentHash) &&
    ["mainnet", "preprod", "preview"].includes(String(value.network)) &&
    ["PlutusV1", "PlutusV2", "PlutusV3", "Native"].includes(String(value.language)) &&
    ["ask", "offer", "swap", "market", "fee", "treasury", "configuration", "mint"].includes(String(value.role)) &&
    ["atomic", "staged", "none"].includes(String(value.migration)) &&
    ["open", "same-script", "single-order"].includes(String(value.composition)) &&
    Number.isInteger(value.maxOrders) && Number(value.maxOrders) >= 1 && (Number(value.maxOrders) <= 10 || value.id === "cnft-v3-escrow" && Number(value.maxOrders) <= 16) &&
    Object.keys(gates).every(action => actions.some(known => known === action) && typeof gates[action] === "boolean") && coreActions.every(action => typeof gates[action] === "boolean") &&
    typeof value.evidence.ticket === "string" && /^(?:NFT-|#)[0-9]+$/.test(value.evidence.ticket) &&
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
export function marketOrderCan(order: { venue: string; marketProfile?: string; marketAddress?: string; recoveryOnly?: boolean }, action: MarketAction): boolean {
  if (order.recoveryOnly && action !== "unlist" && action !== "cancelOffer") return false;
  if (order.venue === "aggro") return action !== "migrate" && action !== "settleAuction";
  if (!order.marketProfile) return false;
  const p = marketProfileById(order.marketProfile);
  const identity = order.marketAddress ? marketAddressIdentity(order.marketAddress) : null;
  return p?.venue === order.venue && p.actions[action] === true && identity?.network === p.network && identity.paymentHash === p.paymentHash;
}

export function marketActionReason(order: { venue: string; marketProfile?: string; marketAddress?: string; recoveryOnly?: boolean }, action: MarketAction): string | undefined {
  if (marketOrderCan(order, action)) return undefined;
  if (order.recoveryOnly && action !== "unlist" && action !== "cancelOffer") return "This order supports owner recovery only.";
  const p = order.marketProfile ? marketProfileById(order.marketProfile) : null;
  if (p?.venue === order.venue && p.id === "tokhun-v1") return "This contract does not authenticate safe trading or owner recovery.";
  if (p?.venue === order.venue && p.id === "crashr-market") return "This contract has no authenticated mainnet deployment binding.";
  return p?.venue === order.venue ? "This action is unavailable for this contract version." : "Trading is unavailable for this order.";
}

export type MarketComposition = { compatible: true } | { compatible: false; reason: string };
export type MarketOrderIdentity = { venue: string; marketProfile?: string };

const compositionRules = (() => {
  if (compositionCatalog.version !== 1 || !Number.isInteger(compositionCatalog.maxOrders) || compositionCatalog.maxOrders < 1 || compositionCatalog.maxOrders > 10) throw new Error("Invalid marketplace composition catalog.");
  const known = (id: string) => id === "aggro" || marketProfileById(id) !== null;
  const keys = new Set<string>();
  for (const rule of compositionCatalog.mixed) {
    const key = [...rule.profiles].sort().join(",");
    if (rule.profiles.length < 2 || new Set(rule.profiles).size !== rule.profiles.length || rule.profiles.some(id => !known(id)) || keys.has(key) || rule.actions.length === 0 || rule.actions.some(action => action !== "buy" && action !== "unlist") || !Number.isInteger(rule.maxOrders) || rule.maxOrders < 2 || rule.maxOrders > compositionCatalog.maxOrders) throw new Error("Invalid mixed marketplace composition rule.");
    keys.add(key);
  }
  for (const rule of compositionCatalog.sourceOffers) if (!known(rule.source) || !known(rule.offer)) throw new Error("Invalid listed NFT offer composition rule.");
  return compositionCatalog;
})();

function compositionProfile(order: MarketOrderIdentity): MarketProfile | null | undefined {
  if (order.venue === "aggro") return order.marketProfile === undefined || order.marketProfile === "" ? null : undefined;
  const profile = order.marketProfile ? marketProfileById(order.marketProfile) : null;
  return profile?.venue === order.venue ? profile : undefined;
}

/** Presentation only; live builders and Go independently authenticate each source. */
export function sourceOfferCompatibility(source: MarketOrderIdentity | undefined, offer: MarketOrderIdentity): MarketComposition {
  const target = compositionProfile(offer);
  if (target === undefined || target && !target.actions.acceptOffer) return { compatible: false, reason: "This existing offer has no verified acceptance profile." };
  if (!source) return target?.id === "tokenriot-market" ? { compatible: false, reason: "This offer requires its exact live Token Riot source listing." } : { compatible: true };
  const origin = compositionProfile(source);
  if (origin === undefined || origin && (!origin.actions.unlist || origin.role !== "ask" && origin.role !== "swap")) return { compatible: false, reason: "This listed NFT has no verified recovery profile." };
  if (compositionRules.sourceOffers.some(pair => pair.source === (origin?.id ?? "aggro") && pair.offer === (target?.id ?? "aggro"))) return { compatible: true };
  return { compatible: false, reason: "These source and offer contracts cannot be filled together. Review recovery to your wallet, then accept the offer separately." };
}

/** No automatic partition/submission: the caller must review each separate transaction. */
export function marketComposition(orders: readonly MarketOrderIdentity[], action: MarketAction): MarketComposition {
  if (!orders.length) return { compatible: false, reason: "Choose at least one order." };
  if (orders.length > compositionRules.maxOrders) return { compatible: false, reason: `Choose at most ${compositionRules.maxOrders} orders for one transaction. Review a smaller separate transaction.` };
  const profiles = orders.map(compositionProfile);
  if (profiles.some(p => p === undefined)) return { compatible: false, reason: "An order has no verified contract profile." };
  if (profiles.some(p => p ? !p.actions[action] : action === "migrate" || action === "settleAuction")) return { compatible: false, reason: "This contract action is awaiting verification." };
  for (const p of profiles) if (p && profiles.filter(other => other?.id === p.id).length > p.maxOrders) return { compatible: false, reason: `This contract supports at most ${p.maxOrders} order${p.maxOrders === 1 ? "" : "s"} per transaction. Review separate transactions.` };
  if (orders.length > 1 && profiles.some(p => p?.composition === "single-order")) return { compatible: false, reason: "This contract requires a separate transaction for each order." };
  {
    const restricted = profiles.find(p => p?.composition === "same-script");
    if (restricted && profiles.some(p => p?.id !== restricted.id)) return { compatible: false, reason: "These contracts cannot be spent together. Review separate transactions." };
  }
  if (profiles.some(p => p?.language === "PlutusV1") && profiles.some(p => p?.language !== "PlutusV1")) return { compatible: false, reason: "Legacy contracts require a separate transaction without inline datums." };
  const identities = [...new Set(profiles.map(p => p?.id ?? "aggro"))].sort();
  if (identities.length > 1) {
    const rule = compositionRules.mixed.find(rule => [...rule.profiles].sort().join(",") === identities.join(",") && rule.actions.includes(action) && orders.length <= rule.maxOrders);
    if (!rule) return { compatible: false, reason: "This contract combination is awaiting verification. Review separate transactions." };
  }
  return { compatible: true };
}
