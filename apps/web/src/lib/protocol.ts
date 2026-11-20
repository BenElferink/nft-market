import type { components } from "@aggro/api";
import { JPG_VENUES, VENUE_CAPABILITIES, VENUE_LABEL, type Venue, type VenueAction } from "@aggro/types";

export type ProtocolOverview = components["schemas"]["ProtocolOverview"];
export type ProtocolChain = components["schemas"]["ProtocolChain"];
export type ProtocolTip = components["schemas"]["ProtocolTip"];
export type ProtocolVenue = components["schemas"]["ProtocolVenue"];
export type ProtocolProfile = components["schemas"]["ProtocolProfile"];
export type ProtocolLiquidity = components["schemas"]["ProtocolLiquidity"];
export type VenueStatus = ProtocolVenue["status"];
export type TipStatus = ProtocolTip["status"];

const UNKNOWN = "—";

/** Groups a decimal-integer string with thin separators without leaving exact BigInt arithmetic. */
export function groupDigits(digits: string): string {
  return digits.replace(/\B(?=(\d{3})+(?!\d))/g, ",");
}

/** Slots arrive as decimal strings; they are grouped as text so no precision is lost. Null is unknown, never 0. */
export function formatSlot(slot: string | null | undefined): string {
  if (slot == null || !/^\d+$/.test(slot)) return UNKNOWN;
  return groupDigits(BigInt(slot).toString());
}

export function formatSlotDistance(distance: string | null | undefined): string {
  const slots = formatSlot(distance);
  return slots === UNKNOWN ? UNKNOWN : `${slots} slots`;
}

/** Exact lovelace to ADA with grouping and no rounding. Null or malformed input stays unknown. */
export function formatLovelaceAda(lovelace: bigint | string | null | undefined): string {
  if (lovelace == null) return UNKNOWN;
  let value: bigint;
  try { value = BigInt(lovelace); } catch { return UNKNOWN; }
  const negative = value < 0n;
  const abs = negative ? -value : value;
  const whole = abs / 1_000_000n;
  const fraction = (abs % 1_000_000n).toString().padStart(6, "0").replace(/0+$/, "");
  return `${negative ? "-" : ""}₳${groupDigits(whole.toString())}${fraction ? `.${fraction}` : ""}`;
}

/** Observed age in whole seconds/minutes/hours; unknown or future timestamps return null. */
export function formatObservedAge(observedAt: string | null | undefined, now: number): string | null {
  if (!observedAt) return null;
  const at = Date.parse(observedAt);
  if (!Number.isFinite(at) || at > now) return null;
  const seconds = Math.floor((now - at) / 1000);
  if (seconds < 60) return `Observed ${seconds} s ago`;
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60) return `Observed ${minutes} min ago`;
  const hours = Math.floor(minutes / 60);
  if (hours < 24) return `Observed ${hours} h ago`;
  return `Observed ${Math.floor(hours / 24)} d ago`;
}

export const TIP_STATUS_LABEL: Record<TipStatus, string> = { ok: "Synced", stale: "Stale", unavailable: "Unavailable" };
export const VENUE_STATUS_LABEL: Record<VenueStatus, string> = { active: "Active", pending: "Pending activation", disabled: "Disabled" };

const ACTION_LABEL: Record<string, string> = {
  buy: "Buy",
  unlist: "Unlist",
  list: "List",
  offer: "Offer",
  collectionOffer: "Collection offer",
  acceptOffer: "Accept offer",
  cancelOffer: "Cancel offer",
  updatePrice: "Update price",
  migrate: "Migrate",
  settleAuction: "Settle auction",
};

export function actionLabel(action: string): string {
  const known = ACTION_LABEL[action];
  if (known) return known;
  const words = action.replace(/([a-z0-9])([A-Z])/g, "$1 $2").replace(/[-_]+/g, " ").trim().toLowerCase();
  return words ? words[0].toUpperCase() + words.slice(1) : action;
}

const AGGRO_ACTION_ORDER: readonly VenueAction[] = ["buy", "unlist", "list", "offer", "collectionOffer", "acceptOffer", "cancelOffer", "updatePrice", "migrate"];

/** The API reports registry capability only; Aggro's own contracts come from the shared capability matrix. */
export function aggroActions(): string[] {
  return AGGRO_ACTION_ORDER.filter(action => VENUE_CAPABILITIES.aggro[action]);
}

export interface VenueSales { count: number; volumeLovelace: bigint }
export interface VenueLiquidity {
  listingCount: number;
  sales: { "1d": VenueSales; "7d": VenueSales; "30d": VenueSales };
}
export interface VenueProfileRow extends ProtocolProfile { venue: string }
export interface VenueRow {
  key: string;
  label: string;
  status: VenueStatus;
  actions: string[];
  profiles: VenueProfileRow[];
  liquidity: VenueLiquidity | null;
  /** Per-mille of total 30d volume (integer), or null when the total is unknown or zero. */
  sharePermille: number | null;
}

type Window = "1d" | "7d" | "30d";
const STATUS_RANK: Record<VenueStatus, number> = { active: 0, pending: 1, disabled: 2 };

function parseSales(sales: ProtocolLiquidity["sales"][Window]): VenueSales {
  return { count: sales.count, volumeLovelace: BigInt(sales.volumeLovelace) };
}

function addLiquidity(a: VenueLiquidity | null, b: VenueLiquidity | null): VenueLiquidity | null {
  // Unknown stays unknown: a partial sum would read as a complete total.
  if (!a || !b) return null;
  const sum = (window: Window): VenueSales => ({
    count: a.sales[window].count + b.sales[window].count,
    volumeLovelace: a.sales[window].volumeLovelace + b.sales[window].volumeLovelace,
  });
  return { listingCount: a.listingCount + b.listingCount, sales: { "1d": sum("1d"), "7d": sum("7d"), "30d": sum("30d") } };
}

function toLiquidity(value: ProtocolLiquidity | null): VenueLiquidity | null {
  if (!value) return null;
  // A malformed volume makes the whole venue unknown rather than failing the page.
  try {
    return parseLiquidity(value);
  } catch {
    return null;
  }
}

function parseLiquidity(value: ProtocolLiquidity): VenueLiquidity {
  return { listingCount: value.listingCount, sales: { "1d": parseSales(value.sales["1d"]), "7d": parseSales(value.sales["7d"]), "30d": parseSales(value.sales["30d"]) } };
}

function mergeStatus(a: VenueStatus, b: VenueStatus): VenueStatus {
  return STATUS_RANK[a] <= STATUS_RANK[b] ? a : b;
}

const isJpg = (venue: string): boolean => (JPG_VENUES as readonly string[]).includes(venue);

/** One row per displayed venue: JPG Store v2/v3 share a label and are merged with exact sums. */
export function buildVenueRows(venues: readonly ProtocolVenue[]): VenueRow[] {
  const merged = new Map<string, VenueRow>();
  for (const venue of venues) {
    const key = isJpg(venue.venue) ? "jpg" : venue.venue;
    const actions = venue.venue === "aggro" ? aggroActions() : venue.actions;
    const profiles = venue.profiles.map(profile => ({ ...profile, venue: venue.venue }));
    const liquidity = toLiquidity(venue.liquidity);
    const existing = merged.get(key);
    if (!existing) {
      merged.set(key, {
        key,
        label: VENUE_LABEL[venue.venue as Venue] ?? venue.venue,
        status: venue.status,
        actions: [...actions],
        profiles,
        liquidity,
        sharePermille: null,
      });
      continue;
    }
    existing.status = mergeStatus(existing.status, venue.status);
    existing.actions = [...new Set([...existing.actions, ...actions])];
    existing.profiles = [...existing.profiles, ...profiles];
    existing.liquidity = addLiquidity(existing.liquidity, liquidity);
  }
  const rows = [...merged.values()];
  const known = rows.every(row => row.liquidity);
  const total = known ? rows.reduce((sum, row) => sum + row.liquidity!.sales["30d"].volumeLovelace, 0n) : 0n;
  for (const row of rows) {
    row.sharePermille = known && total > 0n ? Number((row.liquidity!.sales["30d"].volumeLovelace * 1000n) / total) : null;
  }
  return rows.sort((a, b) => {
    const disabled = Number(a.status === "disabled") - Number(b.status === "disabled");
    if (disabled) return disabled;
    const volume = (row: VenueRow): bigint => row.liquidity?.sales["30d"].volumeLovelace ?? -1n;
    const by = volume(b) - volume(a);
    if (by !== 0n) return by > 0n ? 1 : -1;
    return a.label.localeCompare(b.label);
  });
}

export function formatShare(permille: number | null, hasVolume = false): string {
  if (permille == null) return UNKNOWN;
  if (permille === 0 && hasVolume) return "<0.1%";
  return `${Math.floor(permille / 10)}.${permille % 10}%`;
}
