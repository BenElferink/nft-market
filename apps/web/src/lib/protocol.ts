import type { components } from "@aggro/api";
import { JPG_VENUES, VENUE_CAPABILITIES, VENUE_LABEL, type Venue, type VenueAction } from "@aggro/types";

export type ProtocolOverview = components["schemas"]["ProtocolOverview"];
export type ProtocolChain = components["schemas"]["ProtocolChain"];
export type ProtocolTip = components["schemas"]["ProtocolTip"];
export type ProtocolVenue = components["schemas"]["ProtocolVenue"];
export type ProtocolProfile = components["schemas"]["ProtocolProfile"];
export type ProtocolLiquidity = components["schemas"]["ProtocolLiquidity"];
export type VenueStatus = ProtocolVenue["status"];
/** What the protocol page shows: the API status, or "comingSoon" for a disabled venue whose trading is planned. */
export type VenueDisplayStatus = VenueStatus | "comingSoon";
export type TipStatus = ProtocolTip["status"];
export type ProtocolTipSample = components["schemas"]["ProtocolTipSample"];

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

// The age follows the browser's clock, which can trail the API's slightly (the API allows the same skew).
const CLOCK_SKEW_MS = 5000;

/** Observed age in whole seconds/minutes/hours; unknown or future timestamps return null. */
export function formatObservedAge(observedAt: string | null | undefined, now: number): string | null {
  if (!observedAt) return null;
  const at = Date.parse(observedAt);
  if (!Number.isFinite(at) || at - now >= CLOCK_SKEW_MS) return null;
  const seconds = Math.max(0, Math.floor((now - at) / 1000));
  if (seconds < 60) return `Observed ${seconds} s ago`;
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60) return `Observed ${minutes} min ago`;
  const hours = Math.floor(minutes / 60);
  if (hours < 24) return `Observed ${hours} h ago`;
  return `Observed ${Math.floor(hours / 24)} d ago`;
}

export const TIP_STATUS_LABEL: Record<TipStatus, string> = { ok: "Synced", stale: "Stale", unavailable: "Unavailable" };
export const VENUE_STATUS_LABEL: Record<VenueDisplayStatus, string> = {
  active: "Active",
  pending: "Pending activation",
  comingSoon: "Coming soon",
  disabled: "Disabled",
};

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

/** Every action any venue can support, buy-side first; each card renders this same fixed list. */
const ACTION_DISPLAY_ORDER = {
  buy: 0, offer: 1, collectionOffer: 2, cancelOffer: 3, list: 4, updatePrice: 5, unlist: 6, acceptOffer: 7, migrate: 8,
} satisfies Record<VenueAction, number>; // a new VenueAction fails to compile until it is placed here
export const ALL_ACTIONS: readonly VenueAction[] = (Object.keys(ACTION_DISPLAY_ORDER) as VenueAction[]).sort(
  (a, b) => ACTION_DISPLAY_ORDER[a] - ACTION_DISPLAY_ORDER[b],
);

export interface VenueLogo {
  src: string;
  /** Logos drawn for light backgrounds need a light tile in dark mode too. */
  tile: "any" | "light";
  /** One-colour marks render as a mask in the foreground colour, so they follow the light and dark theme. */
  mono?: boolean;
}
/** Venue row key (JPG v2/v3 merge under "jpg") to its logo. Venues without an entry keep the initials tile. */
export const VENUE_LOGO: Record<string, VenueLogo> = {
  aggro: { src: "/brands/aggro.svg", tile: "any" },
  jpg: { src: "/brands/venues/jpg-store.svg", tile: "any" },
  "jpg-v2": { src: "/brands/venues/jpg-store.svg", tile: "any" },
  "jpg-v3": { src: "/brands/venues/jpg-store.svg", tile: "any" },
  wayup: { src: "/brands/venues/wayup.svg", tile: "any" },
  flipr: { src: "/brands/venues/flipr.svg", tile: "any" },
  tokhun: { src: "/brands/venues/tokhun.svg", tile: "light" },
  genesishouse: { src: "/brands/venues/genesishouse.svg", tile: "any" },
  tokenriot: { src: "/brands/venues/tokenriot.svg", tile: "any" },
  jamonbread: { src: "/brands/venues/jamonbread.png", tile: "any" },
  crashr: { src: "/brands/venues/crashr.png", tile: "light" },
  cnftio: { src: "/brands/venues/cnftio.png", tile: "any" },
  spacebudz: { src: "/brands/venues/spacebudz.svg", tile: "any", mono: true },
};

/** Why a venue is disabled; mirrors docs/third-party-venues.md. */
const DISABLED_REASON: Record<string, string> = {
  tokhun: "Disabled for safety. Tokhun's on-chain contract doesn't verify ownership, price, payment or delivery, so trades can't be routed through it safely.",
  crashr: "Disabled until verified. No verified mainnet deployment matches Crashr's audited contract source.",
};
/**
 * Venues the API reports disabled only because Aggro doesn't trade through them yet, with trading planned.
 * They show as coming soon, without a disabled reason; mirrors docs/third-party-venues.md.
 */
const COMING_SOON_VENUES: ReadonlySet<string> = new Set(["spacebudz"]); // trading: #344
export function disabledReason(venue: string): string {
  return DISABLED_REASON[venue] ?? "Not supported on Aggro yet.";
}

export interface TipPoint { at: number; value: number | null }
/** One series from the tip history; slots fit a double, malformed or null samples become gaps. */
export function tipSeries(history: readonly ProtocolTipSample[] | undefined, field: "coveredSlot" | "distanceSlots"): TipPoint[] {
  return (history ?? []).map(sample => {
    const raw = sample[field];
    const value = raw != null && /^\d+$/.test(raw) ? Number(raw) : null;
    return { at: Date.parse(sample.at), value: value != null && Number.isFinite(value) ? value : null };
  });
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
  logo: VenueLogo | null;
  disabledReason: string | null;
  status: VenueDisplayStatus;
  actions: string[];
  profiles: VenueProfileRow[];
  liquidity: VenueLiquidity | null;
  /** Per-mille of total 30d volume (integer), or null when the total is unknown or zero. */
  sharePermille: number | null;
}

type Window = "1d" | "7d" | "30d";
const STATUS_RANK: Record<VenueDisplayStatus, number> = { active: 0, pending: 1, comingSoon: 2, disabled: 3 };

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

function mergeStatus(a: VenueDisplayStatus, b: VenueDisplayStatus): VenueDisplayStatus {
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
        logo: VENUE_LOGO[key] ?? null,
        disabledReason: null,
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
  for (const row of rows) {
    if (row.status === "disabled" && COMING_SOON_VENUES.has(row.key)) row.status = "comingSoon";
    row.disabledReason = row.status === "disabled" ? disabledReason(row.key) : null;
  }
  const known = rows.every(row => row.liquidity);
  const total = known ? rows.reduce((sum, row) => sum + row.liquidity!.sales["30d"].volumeLovelace, 0n) : 0n;
  for (const row of rows) {
    row.sharePermille = known && total > 0n ? Number((row.liquidity!.sales["30d"].volumeLovelace * 1000n) / total) : null;
  }
  return rows.sort((a, b) => {
    // Live and pending venues first, then coming soon, then disabled.
    const rank = (row: VenueRow): number => Math.max(1, STATUS_RANK[row.status]);
    const byStatus = rank(a) - rank(b);
    if (byStatus) return byStatus;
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

// Cardano mainnet slot to wall-clock: Byron slots last 20 s until the Shelley hard fork (slot 4,492,800 at
// 2020-07-29T21:44:51Z); later slots last 1 s. Other networks have different origins, so this is mainnet only.
const SHELLEY_SLOT = 4_492_800n;
const BYRON_START_S = 1_506_203_091n;
const SHELLEY_START_S = 1_596_059_091n;

/** UTC calendar date ("27 Jan 2022") of a mainnet slot; null for a missing or malformed slot. */
export function mainnetSlotDate(slot: string | null | undefined): string | null {
  if (slot == null || !/^\d+$/.test(slot)) return null;
  const value = BigInt(slot);
  const seconds = value < SHELLEY_SLOT ? BYRON_START_S + value * 20n : SHELLEY_START_S + value - SHELLEY_SLOT;
  return new Date(Number(seconds) * 1000).toLocaleDateString("en-GB", { day: "numeric", month: "short", year: "numeric", timeZone: "UTC" });
}
