export type Vec = { x: number; y: number };

export type NexusTheme = {
  accent: string;
  cardano: string;
  midnight: string;
  foreground: string;
  muted: string;
  background: string;
  dark: boolean;
};

export type NexusHandle = {
  start: () => void;
  stop: () => void;
  resize: () => void;
  setPointer: (nx: number, ny: number) => void;
  setFocusChain: (chain: HeroChainId | null) => void;
};

type Kind = "list" | "buy" | "sell" | "offer";
type Role = "hub" | "chain" | "venue" | "soon";
type Tint = "accent" | "cardano" | "midnight" | "muted";

const CHAIN_MARK_SRC: Record<string, string> = {
  cardano: "/brands/chains/cardano.svg",
  midnight: "/brands/chains/midnight.svg",
};

type Body = {
  id: string;
  label: string;
  role: Role;
  parentId: string | null;
  /** Angle around the parent at rest. Motion adds HERO_ORBIT spin. */
  angle: number;
  orbit: number;
  tint: Tint;
};

type Packet = {
  /** Aggro → chain → desk → chain → Aggro. */
  path: string[];
  chainId: HeroChainId;
  /** 0–1 over the whole round trip. */
  t: number;
  speed: number;
  color: string;
  kind: Kind;
};

/** Cardano desk for Aggro Ask/Bid. Distinct from the hub node `aggro`. */
export const HERO_AGGRO_DESK = "aggro-desk";

/**
 * Native Aggro Ask/Bid plus Cardano desks that already route through Aggro.
 * JPG v2/v3 share one node. Third-party desks are oldest-first by the first
 * marketplace script we watch.
 */
export const NEXUS_VENUES = [
  { id: HERO_AGGRO_DESK, label: "Aggro", tint: "accent" },
  { id: "tokhun", label: "Tokhun" },
  { id: "genesis", label: "Genesis House" },
  { id: "jpg", label: "JPG Store" },
  { id: "cnft", label: "CNFT.io" },
  { id: "jam", label: "Jam on Bread" },
  { id: "flipr", label: "Flipr" },
  { id: "tokenriot", label: "Token Riot" },
  { id: "wayup", label: "Wayup" },
  { id: "crashr", label: "Crashr" },
] as const;

export const HERO_CHAINS = ["midnight", "cardano"] as const;
export type HeroChainId = (typeof HERO_CHAINS)[number];

export const HERO_FOCUS_PACKETS = 5;
export const HERO_PACKET_SPEED = 0.48;

export function heroPacketSlots(focus: HeroChainId | null): number {
  return focus ? HERO_FOCUS_PACKETS : 0;
}

/** Even progress around the round trip so packets never bunch on a cable. */
export function heroPacketPhases(count: number): number[] {
  if (count <= 0) return [];
  return Array.from({ length: count }, (_, index) => (index + 0.4) / count);
}

export function lerp(a: number, b: number, t: number): number {
  return a + (b - a) * t;
}

/** Sample a packet on the straight cable between two nodes. */
export function alongCable(from: Vec, to: Vec, t: number): Vec {
  return { x: lerp(from.x, to.x, t), y: lerp(from.y, to.y, t) };
}

/** Aggro ↔ chain hops use a wavy cable; everything else stays straight. */
export function isHubChainHop(fromId: string, toId: string): boolean {
  if (fromId === toId) return false;
  const chains = HERO_CHAINS as readonly string[];
  return (
    (fromId === "aggro" && chains.includes(toId)) ||
    (toId === "aggro" && chains.includes(fromId))
  );
}

export function trimToRadius(from: Vec, to: Vec, radius: number): Vec {
  const dx = to.x - from.x;
  const dy = to.y - from.y;
  const dist = Math.hypot(dx, dy) || 1;
  return {
    x: from.x + (dx / dist) * radius,
    y: from.y + (dy / dist) * radius,
  };
}

/** Trimmed ends for the Aggro ↔ chain cable (chain edge → hub edge). */
export function hubChainCableEnds(
  chain: Vec,
  hub: Vec,
  chainRadius: number,
  hubRadius: number,
): { chain: Vec; hub: Vec } {
  return {
    chain: trimToRadius(chain, hub, chainRadius),
    hub: trimToRadius(hub, chain, hubRadius),
  };
}

export type HubChainCable = {
  points: Vec[];
  at: (t: number) => Vec;
};

/** Outer ring of the Aggro crest mark — matches drawMark arc(16,16,13.95). */
export function heroHubCableRadius(markSize: number): number {
  return (13.95 / 32) * markSize + 0.85;
}

/** Chain node outline where the cable should meet the stroke. */
export function heroChainCableRadius(): number {
  return HERO_CHAIN_NODE.radius + HERO_CHAIN_NODE.lineWidth / 2;
}

/** Offset along the chord normal; zero value and slope at both ends. */
export function hubChainWaveOffset(
  t: number,
  span: number,
  waves = 2,
  amplitude = 0.09,
): number {
  if (t <= 0 || t >= 1) return 0;
  const envelope = Math.sin(Math.PI * t) ** 2;
  return amplitude * span * envelope * Math.sin(Math.PI * t * 2 * waves);
}

/** Double wave on the chord between trimmed endpoints; tangents stay radial. */
export function buildHubChainCable(from: Vec, to: Vec): HubChainCable {
  const dx = to.x - from.x;
  const dy = to.y - from.y;
  const len = Math.hypot(dx, dy) || 1;
  const nx = -dy / len;
  const ny = dx / len;

  const samples = 80;
  const points: Vec[] = [];
  for (let i = 0; i <= samples; i += 1) {
    const t = i / samples;
    const base = alongCable(from, to, t);
    const offset = hubChainWaveOffset(t, len);
    points.push({ x: base.x + nx * offset, y: base.y + ny * offset });
  }
  points[0] = from;
  points[points.length - 1] = to;

  const cumulative = [0];
  for (let i = 1; i < points.length; i += 1) {
    const prev = points[i - 1]!;
    const next = points[i]!;
    cumulative.push(
      cumulative[i - 1]! + Math.hypot(next.x - prev.x, next.y - prev.y),
    );
  }
  const total = cumulative.at(-1)! || 1;

  function at(t: number): Vec {
    if (t <= 0) return points[0]!;
    if (t >= 1) return points.at(-1)!;
    const target = t * total;
    let lo = 0;
    let hi = cumulative.length - 1;
    while (lo < hi - 1) {
      const midIdx = (lo + hi) >> 1;
      if (cumulative[midIdx]! <= target) lo = midIdx;
      else hi = midIdx;
    }
    const segLen = cumulative[hi]! - cumulative[lo]!;
    const local = segLen > 1e-6 ? (target - cumulative[lo]!) / segLen : 0;
    return alongCable(points[lo]!, points[hi]!, local);
  }

  return { points, at };
}

/** Cable is stored chain → hub; flip when the hop starts at Aggro. */
export function sampleHubChainCable(
  cable: HubChainCable,
  fromId: string,
  t: number,
): Vec {
  return fromId === "aggro" ? cable.at(1 - t) : cable.at(t);
}

function mixHex(
  hex: string,
  t: number,
  tr: number,
  tg: number,
  tb: number,
): string {
  const h = hex.trim();
  if (h[0] !== "#" || h.length !== 7) return hex;
  const r = Number.parseInt(h.slice(1, 3), 16);
  const g = Number.parseInt(h.slice(3, 5), 16);
  const b = Number.parseInt(h.slice(5, 7), 16);
  const m = (c: number, x: number) => Math.round(c + (x - c) * t);
  return `rgb(${m(r, tr)}, ${m(g, tg)}, ${m(b, tb)})`;
}

function aggroCrest(ctx: CanvasRenderingContext2D) {
  ctx.beginPath();
  ctx.moveTo(16, 5.9);
  ctx.lineTo(23.7, 22.4);
  ctx.lineTo(22.15, 24.15);
  ctx.lineTo(9.85, 24.15);
  ctx.lineTo(8.3, 22.4);
  ctx.closePath();
  ctx.moveTo(16, 11.2);
  ctx.lineTo(19.15, 18.5);
  ctx.lineTo(12.85, 18.5);
  ctx.closePath();
}

function aggroCrestRight(ctx: CanvasRenderingContext2D) {
  ctx.beginPath();
  ctx.moveTo(16, 5.9);
  ctx.lineTo(23.7, 22.4);
  ctx.lineTo(22.15, 24.15);
  ctx.lineTo(16, 24.15);
  ctx.closePath();
  ctx.moveTo(16, 11.2);
  ctx.lineTo(19.15, 18.5);
  ctx.lineTo(16, 18.5);
  ctx.closePath();
}

export function withAlpha(color: string, alpha: number): string {
  const hex = color.trim();
  if (hex[0] === "#" && hex.length === 7) {
    const r = Number.parseInt(hex.slice(1, 3), 16);
    const g = Number.parseInt(hex.slice(3, 5), 16);
    const b = Number.parseInt(hex.slice(5, 7), 16);
    return `rgba(${r}, ${g}, ${b}, ${alpha})`;
  }
  const rgb = hex.match(/rgba?\(([^)]+)\)/);
  if (rgb) {
    const [r, g, b] = rgb[1].split(",").map((part) => Number.parseFloat(part));
    return `rgba(${r}, ${g}, ${b}, ${alpha})`;
  }
  return hex;
}

export function heroDeskChain(id: string): HeroChainId | null {
  if ((HERO_CHAINS as readonly string[]).includes(id)) return id as HeroChainId;
  if (NEXUS_VENUES.some((venue) => venue.id === id)) return "cardano";
  const soon = /^(midnight|cardano)-soon-\d+$/.exec(id);
  if (soon?.[1] === "midnight" || soon?.[1] === "cardano") {
    return soon[1];
  }
  return null;
}

/** Packets run Aggro ↔ a traffic chain and that chain ↔ its desks. */
export function isLiveTxHop(
  fromId: string,
  toId: string,
  traffic: readonly HeroChainId[] = HERO_CHAINS,
): boolean {
  if (fromId === toId) return false;
  const live = new Set<string>(traffic);
  if (fromId === "aggro") return live.has(toId);
  if (toId === "aggro") return live.has(fromId);
  if (live.has(fromId)) return heroDeskChain(toId) === fromId;
  if (live.has(toId)) return heroDeskChain(fromId) === toId;
  return false;
}

/** One TX: Aggro → chain → desk → chain → Aggro. */
export function heroRoundTrip(
  deskId: string,
  chainId: HeroChainId = "cardano",
): string[] {
  return ["aggro", chainId, deskId, chainId, "aggro"];
}

/** Which cable a round-trip packet is on at progress `t` in [0, 1). */
export function hopAtProgress(
  path: readonly string[],
  t: number,
): { fromId: string; toId: string; localT: number } | null {
  if (path.length < 2 || t >= 1) return null;
  const legs = path.length - 1;
  const scaled = Math.max(0, t) * legs;
  const index = Math.min(Math.floor(scaled), legs - 1);
  const fromId = path[index];
  const toId = path[index + 1];
  if (!fromId || !toId) return null;
  return { fromId, toId, localT: scaled - index };
}

/** Purple on Aggro ↔ chain and Aggro’s own desk; the chain’s color on other venues. */
export function hopTrafficTint(fromId: string, toId: string): Tint {
  if (fromId === "aggro" || toId === "aggro") return "accent";
  if (fromId === HERO_AGGRO_DESK || toId === HERO_AGGRO_DESK) return "accent";
  const ids = [fromId, toId];
  if (ids.some((id) => id === "midnight" || id.startsWith("midnight-")))
    return "midnight";
  return "cardano";
}

export function readNexusTheme(el: HTMLElement): NexusTheme {
  const styles = getComputedStyle(el);
  return {
    accent: styles.getPropertyValue("--accent").trim() || "#6d4aff",
    cardano: styles.getPropertyValue("--cardano").trim() || "#3d6cf0",
    midnight: styles.getPropertyValue("--midnight-blob").trim() || "#161221",
    foreground: styles.getPropertyValue("--foreground").trim() || "#f5f2ff",
    muted: styles.getPropertyValue("--muted").trim() || "#a8a2bd",
    background: styles.getPropertyValue("--background").trim() || "#07060b",
    dark:
      typeof document !== "undefined" &&
      document.documentElement.classList.contains("dark"),
  };
}

function tintColor(theme: NexusTheme, tint: Tint): string {
  if (tint === "cardano") return theme.cardano;
  if (tint === "midnight") return theme.midnight;
  if (tint === "muted") return theme.muted;
  return theme.accent;
}

/** Live chain keeps its brand aura; reserved chains stay on muted glass. */
export function heroChainTint(
  chainId: HeroChainId,
  focus: HeroChainId | null,
): Tint {
  if (focus === chainId) return chainId;
  if (chainId === "midnight") return "muted";
  return chainId;
}

function chainBackdropColor(
  theme: NexusTheme,
  chainId: HeroChainId,
  focus: HeroChainId | null,
): string {
  return tintColor(theme, heroChainTint(chainId, focus));
}

/** Cardano node recipe — shared glow, fill, stroke, and mark layout. */
export const HERO_CHAIN_NODE = {
  radius: 44,
  unknownRadius: 52,
  inset: 12,
  glowScale: 2.1,
  glowAlphaDark: 0.22,
  glowAlphaLight: 0.16,
  fillAlphaDark: 0.32,
  fillAlphaLight: 0.2,
  strokeAlpha: 0.95,
  lineWidth: 1.7,
} as const;

export type HeroChainNodePaint = {
  /** Soft glow + tinted fill (Cardano recipe). */
  aura: string;
  /** Ring color; defaults to aura. Midnight uses brand on a muted aura. */
  stroke?: string;
  ink: string;
  unknown: boolean;
  radius: number;
  glowAlpha?: { dark: number; light: number };
  fillAlpha?: { dark: number; light: number };
  strokeAlpha?: number;
  dashStroke: boolean;
  markKey: string | null;
  fallbackLetter: string;
  fallbackFontSize: number;
};

function heroChainNodeAlphas(paint: HeroChainNodePaint, dark: boolean) {
  return {
    glow: dark
      ? (paint.glowAlpha?.dark ?? HERO_CHAIN_NODE.glowAlphaDark)
      : (paint.glowAlpha?.light ?? HERO_CHAIN_NODE.glowAlphaLight),
    fill: dark
      ? (paint.fillAlpha?.dark ?? HERO_CHAIN_NODE.fillAlphaDark)
      : (paint.fillAlpha?.light ?? HERO_CHAIN_NODE.fillAlphaLight),
    stroke: paint.strokeAlpha ?? HERO_CHAIN_NODE.strokeAlpha,
  };
}

/** Chain logo + color overrides on top of the shared Cardano node recipe. */
export function heroChainNodePaint(
  theme: NexusTheme,
  chainId: HeroChainId,
): HeroChainNodePaint {
  if (chainId === "midnight") {
    return {
      aura: theme.muted,
      stroke: theme.midnight,
      strokeAlpha: 0.48,
      ink: theme.midnight,
      unknown: false,
      radius: HERO_CHAIN_NODE.radius,
      dashStroke: false,
      markKey: "midnight",
      fallbackLetter: "M",
      fallbackFontSize: 11,
    };
  }
  return {
    aura: theme.cardano,
    ink: theme.dark ? "#f5f2ff" : "#ffffff",
    unknown: false,
    radius: HERO_CHAIN_NODE.radius,
    dashStroke: false,
    markKey: "cardano",
    fallbackLetter: "C",
    fallbackFontSize: 11,
  };
}

function pick<T>(items: readonly T[], random: () => number): T {
  return items[Math.floor(random() * items.length) % items.length]!;
}

/** Rest pose: Midnight left, Cardano right — parallel through Aggro. */
export const HERO_CHAIN_ANGLE = {
  midnight: Math.PI,
  cardano: 0,
} as const;

/** rad/s. Chains clockwise around Aggro; desks counter-spin around their chain. */
export const HERO_ORBIT = {
  chain: 0.07,
  venue: -0.2,
} as const;

/** Unknown desks on every chain until the wallet’s chain expands. */
export const HERO_SHRUNK_UNKNOWNS = 3;

export function heroUnknownCount(
  chainId: HeroChainId,
  focus: HeroChainId | null,
): number {
  if (focus === chainId) return 0;
  return HERO_SHRUNK_UNKNOWNS;
}

/** Guest: no traffic. Connected: only the wallet’s chain. */
export function heroTrafficChains(
  focus: HeroChainId | null,
): readonly HeroChainId[] {
  return focus ? [focus] : [];
}

export function heroFocusChain(
  connected: boolean,
  chain: string | null | undefined,
): HeroChainId | null {
  if (!connected || !chain) return null;
  return (HERO_CHAINS as readonly string[]).includes(chain)
    ? (chain as HeroChainId)
    : null;
}

export function heroSoonDeskId(chainId: HeroChainId, index: number): string {
  return `${chainId}-soon-${index}`;
}

export type HeroDeskSpec = {
  id: string;
  label: string;
  role: "venue" | "soon";
};

/** Named desks only on the connected chain; others keep compact unknowns. */
export function heroDesksForChain(
  chainId: HeroChainId,
  focus: HeroChainId | null,
): HeroDeskSpec[] {
  if (focus === chainId) {
    if (chainId !== "cardano") return [];
    return NEXUS_VENUES.map((venue) => ({
      id: venue.id,
      label: venue.label,
      role: "venue",
    }));
  }
  const count = heroUnknownCount(chainId, focus);
  return Array.from({ length: count }, (_, index) => ({
    id: heroSoonDeskId(chainId, index),
    label: "?",
    role: "soon",
  }));
}

/**
 * Composition at scale 1. Smaller canvases apply one uniform scale so
 * desks, type, and strokes shrink together instead of crowding.
 */
export const HERO_DESIGN = {
  chainR: 270,
  /** Tighter Aggro → chain orbit while guest; keeps inward unknown desks off the mark. */
  guestChainR: 240,
  /** Live chain desk orbit (Cardano). */
  leafR: 150,
  /** Placeholder orbit on reserved chains; use leafR once that desk is live. */
  soonLeafR: 100,
  hubMark: 68,
  guestHubMark: 58,
  hubGlow: 88,
  guestHubGlow: 74,
} as const;

/**
 * Only the connected chain uses the full desk ring. Guest and unrelated chains
 * stay compact until that wallet is the one in session.
 */
export function heroLeafR(
  chainId: HeroChainId,
  focus: HeroChainId | null,
): number {
  if (focus === chainId) return HERO_DESIGN.leafR;
  return HERO_DESIGN.soonLeafR;
}

/** Aggro → chain orbit radius; guest compacts inward without crowding unknown desks. */
export function heroChainR(focus: HeroChainId | null): number {
  return focus ? HERO_DESIGN.chainR : HERO_DESIGN.guestChainR;
}

export function heroHubMark(focus: HeroChainId | null): number {
  return focus ? HERO_DESIGN.hubMark : HERO_DESIGN.guestHubMark;
}

export function heroHubGlow(focus: HeroChainId | null): number {
  return focus ? HERO_DESIGN.hubGlow : HERO_DESIGN.guestHubGlow;
}

/** Minimum gap from Aggro’s mark to an inward venue center, at scale 1. */
export const HERO_HUB_KEEPOUT = HERO_DESIGN.chainR - HERO_DESIGN.leafR;

/** Guest unknown desks stay outside the compact hub mark. */
export const HERO_GUEST_HUB_KEEPOUT =
  HERO_DESIGN.guestChainR - HERO_DESIGN.soonLeafR;

const HERO_SCENE_PAD = 24;
const HERO_FADE_X = 0.045;
const HERO_FADE_Y = 0.028;
const HERO_LEAF_EASE = 6;

export type HeroLayout = {
  cx: number;
  cy: number;
  /** Uniform scale of HERO_DESIGN to fit the canvas. */
  scale: number;
  /** Design-space radius of the Aggro → chain orbit. */
  chainR: number;
  /** Design-space radius of each chain → desk orbit. */
  leafR: number;
};

/** Place the designed scene, then scale it to the unfaded frame. */
export function heroLayout(
  width: number,
  height: number,
  pointer = { x: 0, y: 0 },
): HeroLayout {
  const wide = width > height * 1.15;
  const baseX = width * (wide ? 0.54 : 0.5);
  const baseY = height * 0.5;
  const cx = baseX + pointer.x * 14;
  const cy = baseY + pointer.y * 10;
  const fadeX = Math.max(16, width * HERO_FADE_X);
  const fadeY = Math.max(12, height * HERO_FADE_Y);
  const roomX = Math.max(40, Math.min(baseX, width - baseX) - fadeX);
  const roomY = Math.max(40, Math.min(baseY, height - baseY) - fadeY);
  const room = Math.min(roomX, roomY);
  const designed = HERO_DESIGN.chainR + HERO_DESIGN.leafR + HERO_SCENE_PAD;
  const scale = Math.min(1, room / designed);
  return {
    cx,
    cy,
    scale,
    chainR: HERO_DESIGN.chainR,
    leafR: HERO_DESIGN.leafR,
  };
}

export function evenRingAngle(
  index: number,
  count: number,
  offset = 0,
): number {
  if (count <= 0) return offset;
  return offset + (index / count) * Math.PI * 2;
}

/** Distance from a pill's center to its outline in direction `(dx, dy)`. */
export function stadiumReach(
  width: number,
  height: number,
  dx: number,
  dy: number,
): number {
  const len = Math.hypot(dx, dy);
  if (len < 1e-8) return height / 2;
  const ux = dx / len;
  const uy = dy / len;
  const r = height / 2;
  const cap = Math.max(0, width / 2 - r);
  let best = Number.POSITIVE_INFINITY;
  const consider = (t: number) => {
    if (t > 1e-6 && t < best) best = t;
  };
  if (Math.abs(uy) > 1e-8) {
    const t = r / Math.abs(uy);
    if (Math.abs(ux * t) <= cap + 1e-6) consider(t);
  }
  for (const cx of [-cap, cap]) {
    const b = -2 * ux * cx;
    const c = cx * cx - r * r;
    const disc = b * b - 4 * c;
    if (disc < 0) continue;
    const s = Math.sqrt(disc);
    for (const t of [(-b - s) / 2, (-b + s) / 2]) {
      if (t <= 1e-6) continue;
      const x = ux * t;
      if (cx <= 0 && x > -cap + 1e-6) continue;
      if (cx > 0 && x < cap - 1e-6) continue;
      consider(t);
    }
  }
  return Number.isFinite(best) ? best : r;
}

export function spunAngle(
  base: number,
  rate: number,
  t: number,
  reduced = false,
): number {
  return reduced ? base : base + rate * t;
}

function deskTint(
  chainId: HeroChainId,
  desk: HeroDeskSpec,
  focus: HeroChainId | null,
): Tint {
  if (desk.id === HERO_AGGRO_DESK) return "accent";
  if (chainId === "midnight" && focus !== "midnight") return "muted";
  return chainId;
}

function buildBodies(focus: HeroChainId | null): Body[] {
  const nodes: Body[] = [
    {
      id: "aggro",
      label: "Aggro",
      role: "hub",
      parentId: null,
      angle: 0,
      orbit: 0,
      tint: "accent",
    },
  ];
  for (const chain of HERO_CHAINS) {
    nodes.push({
      id: chain,
      label: chain === "midnight" ? "Midnight" : "Cardano",
      role: "chain",
      parentId: "aggro",
      angle: HERO_CHAIN_ANGLE[chain],
      orbit: 1,
      tint: heroChainTint(chain, focus),
    });
    const desks = heroDesksForChain(chain, focus);
    desks.forEach((desk, index) => {
      nodes.push({
        id: desk.id,
        label: desk.label,
        role: desk.role,
        parentId: chain,
        angle: evenRingAngle(index, desks.length),
        orbit: 1,
        tint: deskTint(chain, desk, focus),
      });
    });
  }
  return nodes;
}

export function createNexus(options: {
  canvas: HTMLCanvasElement;
  host: HTMLElement;
  reduced: boolean;
  random?: () => number;
  focusChain?: HeroChainId | null;
}): NexusHandle {
  const ctx = options.canvas.getContext("2d");
  const random = options.random ?? Math.random;
  let theme = readNexusTheme(options.host);
  let raf = 0;
  let running = false;
  let width = 0;
  let height = 0;
  let dpr = 1;
  let time = 0;
  let pointer = { x: 0, y: 0 };
  let focus: HeroChainId | null = options.focusChain ?? null;
  const packets: Packet[] = [];
  let bodies = buildBodies(focus);
  const leafRNow = Object.fromEntries(
    HERO_CHAINS.map((chain) => [chain, heroLeafR(chain, focus)]),
  ) as Record<HeroChainId, number>;
  let chainRNow = heroChainR(focus);
  let hubMarkNow = heroHubMark(focus);
  let hubGlowNow = heroHubGlow(focus);
  const stamp = document.createElement("canvas");
  const logos = new Map<string, HTMLImageElement>();

  function traffic(): readonly HeroChainId[] {
    return heroTrafficChains(focus);
  }

  function layout(): HeroLayout {
    return heroLayout(width, height, pointer);
  }

  function byId(id: string): Body {
    return bodies.find((body) => body.id === id) ?? bodies[0]!;
  }

  function bodyAngle(body: Body): number {
    if (body.role === "chain")
      return spunAngle(body.angle, HERO_ORBIT.chain, time, options.reduced);
    if (body.role === "venue" || body.role === "soon")
      return spunAngle(body.angle, HERO_ORBIT.venue, time, options.reduced);
    return body.angle;
  }

  function placeAll(cx: number, cy: number, chainR: number): Map<string, Vec> {
    const pos = new Map<string, Vec>();
    const visit = (body: Body): Vec => {
      const cached = pos.get(body.id);
      if (cached) return cached;
      if (!body.parentId) {
        const origin = { x: cx, y: cy };
        pos.set(body.id, origin);
        return origin;
      }
      const parent = byId(body.parentId);
      const origin = visit(parent);
      const chain = heroDeskChain(body.parentId) ?? heroDeskChain(body.id);
      const ring =
        body.role === "chain"
          ? chainR
          : leafRNow[chain ?? "cardano"];
      const angle = bodyAngle(body);
      const next = {
        x: origin.x + Math.cos(angle) * body.orbit * ring,
        y: origin.y + Math.sin(angle) * body.orbit * ring,
      };
      pos.set(body.id, next);
      return next;
    };
    for (const body of bodies) visit(body);
    return pos;
  }

  function paintSize() {
    const rect = options.canvas.getBoundingClientRect();
    if (rect.width < 4 || rect.height < 4) return;
    dpr = Math.min(window.devicePixelRatio || 1, 2);
    width = Math.max(1, Math.round(rect.width));
    height = Math.max(1, Math.round(rect.height));
    const nextW = Math.round(width * dpr);
    const nextH = Math.round(height * dpr);
    if (options.canvas.width !== nextW || options.canvas.height !== nextH) {
      options.canvas.width = nextW;
      options.canvas.height = nextH;
    }
    if (ctx) ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
  }

  function chainDesks(chainId: HeroChainId): Body[] {
    return bodies.filter(
      (body) =>
        (body.role === "venue" || body.role === "soon") &&
        body.parentId === chainId,
    );
  }

  function pushPacket(chainId: HeroChainId, t: number) {
    const desks = chainDesks(chainId);
    if (!desks.length) return;
    const desk = pick(desks, random);
    const path = heroRoundTrip(desk.id, chainId);
    for (let i = 0; i < path.length - 1; i += 1) {
      if (!isLiveTxHop(path[i]!, path[i + 1]!, traffic())) return;
    }
    const kind: Kind =
      random() < 0.34
        ? "list"
        : random() < 0.5
          ? "buy"
          : random() < 0.5
            ? "offer"
            : "sell";
    packets.push({
      path,
      chainId,
      t,
      speed: HERO_PACKET_SPEED,
      color: theme.accent,
      kind,
    });
  }

  function reroute(packet: Packet) {
    const desks = chainDesks(packet.chainId);
    if (!desks.length) return;
    const desk = pick(desks, random);
    packet.path = heroRoundTrip(desk.id, packet.chainId);
  }

  function syncConvoy() {
    const live = new Set<string>(traffic());
    const slots = heroPacketSlots(focus);
    const phases = heroPacketPhases(slots);
    for (let i = packets.length - 1; i >= 0; i -= 1) {
      if (!live.has(packets[i]!.chainId)) packets.splice(i, 1);
    }
    for (const chain of traffic()) {
      const onChain = packets.filter((packet) => packet.chainId === chain);
      if (onChain.length === slots) continue;
      for (let i = packets.length - 1; i >= 0; i -= 1) {
        if (packets[i]!.chainId === chain) packets.splice(i, 1);
      }
      for (const t of phases) pushPacket(chain, t);
    }
  }

  function glow(
    x: number,
    y: number,
    radius: number,
    color: string,
    alpha: number,
  ) {
    if (!ctx) return;
    const fill = ctx.createRadialGradient(x, y, 0, x, y, radius);
    fill.addColorStop(0, withAlpha(color, alpha));
    fill.addColorStop(1, withAlpha(color, 0));
    ctx.fillStyle = fill;
    ctx.beginPath();
    ctx.arc(x, y, radius, 0, Math.PI * 2);
    ctx.fill();
  }

  function roundRect(x: number, y: number, w: number, h: number, r: number) {
    if (!ctx) return;
    ctx.beginPath();
    ctx.roundRect(x, y, w, h, r);
  }

  function drawMark(cx: number, cy: number, size: number) {
    if (!ctx) return;
    const s = size / 32;
    ctx.save();
    ctx.translate(cx - size / 2, cy - size / 2);
    ctx.scale(s, s);
    ctx.strokeStyle = withAlpha(theme.accent, 0.55);
    ctx.lineWidth = 1.2;
    ctx.beginPath();
    ctx.arc(16, 16, 13.95, 0, Math.PI * 2);
    ctx.stroke();
    ctx.strokeStyle = withAlpha(theme.accent, 0.28);
    ctx.lineWidth = 0.55;
    ctx.beginPath();
    ctx.arc(16, 16, 12.2, 0, Math.PI * 2);
    ctx.stroke();
    aggroCrest(ctx);
    ctx.fillStyle = mixHex(theme.accent, 0.45, 26, 18, 51);
    ctx.fill("evenodd");
    aggroCrestRight(ctx);
    ctx.fillStyle = theme.accent;
    ctx.fill("evenodd");
    ctx.strokeStyle = withAlpha(theme.accent, 0.38);
    ctx.lineWidth = 0.4;
    ctx.lineJoin = "miter";
    ctx.beginPath();
    ctx.moveTo(16, 5.9);
    ctx.lineTo(23.7, 22.4);
    ctx.lineTo(22.15, 24.15);
    ctx.lineTo(9.85, 24.15);
    ctx.lineTo(8.3, 22.4);
    ctx.closePath();
    ctx.stroke();
    ctx.beginPath();
    ctx.moveTo(16, 13.85);
    ctx.lineTo(17.4, 15.7);
    ctx.lineTo(16, 17.55);
    ctx.lineTo(14.6, 15.7);
    ctx.closePath();
    ctx.fillStyle = mixHex(theme.accent, 0.55, 245, 242, 255);
    ctx.fill();
    ctx.restore();
  }

  function drawOrbit(
    x: number,
    y: number,
    radius: number,
    color: string,
    alpha: number,
  ) {
    if (!ctx || radius < 8) return;
    ctx.beginPath();
    ctx.arc(x, y, radius, 0, Math.PI * 2);
    ctx.strokeStyle = withAlpha(color, alpha);
    ctx.lineWidth = 1;
    ctx.setLineDash([2.5, 7]);
    ctx.stroke();
    ctx.setLineDash([]);
  }

  function venueBadge(label: string): { tw: number; pw: number; ph: number } {
    if (!ctx) return { tw: 0, pw: 14, ph: 18 };
    ctx.font = "600 10px ui-sans-serif, system-ui, sans-serif";
    const tw = Math.min(108, ctx.measureText(label).width);
    return { tw, pw: tw + 14, ph: 18 };
  }

  function strokeCable(
    points: Vec[] | null,
    from: Vec,
    to: Vec,
    color: string,
    dashed: boolean,
  ) {
    if (!ctx) return;
    ctx.beginPath();
    if (points && points.length > 1) {
      ctx.lineCap = "round";
      ctx.lineJoin = "round";
      ctx.moveTo(points[0]!.x, points[0]!.y);
      for (let i = 1; i < points.length; i += 1) {
        ctx.lineTo(points[i]!.x, points[i]!.y);
      }
    } else {
      ctx.moveTo(from.x, from.y);
      ctx.lineTo(to.x, to.y);
    }
    ctx.strokeStyle = withAlpha(
      color,
      dashed
        ? theme.dark
          ? 0.2
          : 0.24
        : theme.dark
          ? 0.3
          : 0.34,
    );
    ctx.lineWidth = dashed ? 1.15 : 1.45;
    ctx.setLineDash(dashed ? [5, 6] : []);
    ctx.stroke();
    ctx.setLineDash([]);
    ctx.lineCap = "butt";
    ctx.lineJoin = "miter";
  }

  function hubChainCables(
    pos: Map<string, Vec>,
  ): Map<HeroChainId, HubChainCable> {
    const hubRadius = heroHubCableRadius(hubMarkNow);
    const chainRadius = heroChainCableRadius();
    const cables = new Map<HeroChainId, HubChainCable>();
    for (const chain of HERO_CHAINS) {
      const chainPos = pos.get(chain);
      if (!chainPos) continue;
      const ends = hubChainCableEnds(
        chainPos,
        { x: 0, y: 0 },
        chainRadius,
        hubRadius,
      );
      cables.set(chain, buildHubChainCable(ends.chain, ends.hub));
    }
    return cables;
  }

  function drawCables(
    pos: Map<string, Vec>,
    hubCables: Map<HeroChainId, HubChainCable>,
  ) {
    if (!ctx) return;
    for (const body of bodies) {
      if (!body.parentId) continue;
      const a = pos.get(body.id);
      const b = pos.get(body.parentId);
      if (!a || !b) continue;
      const color = tintColor(theme, body.tint);
      const soon = body.role === "soon";
      const compactChain =
        body.role === "chain" && focus !== (body.id as HeroChainId);
      const dashed = soon || compactChain;
      const hubChain = body.role === "chain" && body.parentId === "aggro";
      let from = a;
      let to = b;
      let curve: Vec[] | null = null;
      if (body.role === "venue") {
        const { pw, ph } = venueBadge(body.label);
        const dist = Math.hypot(b.x - a.x, b.y - a.y) || 1;
        const reach = stadiumReach(pw, ph, b.x - a.x, b.y - a.y);
        from = {
          x: a.x + ((b.x - a.x) / dist) * reach,
          y: a.y + ((b.y - a.y) / dist) * reach,
        };
      } else if (hubChain) {
        const cable = hubCables.get(body.id as HeroChainId);
        if (cable) {
          curve = cable.points;
          from = cable.points[0]!;
          to = cable.points.at(-1)!;
        }
      }
      strokeCable(curve, from, to, color, dashed);
    }
  }

  function stampLogo(
    img: HTMLImageElement | undefined,
    x: number,
    y: number,
    size: number,
    fill: string | null,
  ) {
    if (!ctx || !img || !img.complete || img.naturalWidth < 1) return false;
    const contain = (
      target: CanvasRenderingContext2D,
      dx: number,
      dy: number,
      dw: number,
      dh: number,
    ) => {
      const scale = Math.min(dw / img.naturalWidth, dh / img.naturalHeight);
      const w = img.naturalWidth * scale;
      const h = img.naturalHeight * scale;
      target.drawImage(img, dx + (dw - w) / 2, dy + (dh - h) / 2, w, h);
    };
    ctx.save();
    ctx.beginPath();
    ctx.arc(x, y, size / 2, 0, Math.PI * 2);
    ctx.clip();
    if (!fill) {
      contain(ctx, x - size / 2, y - size / 2, size, size);
      ctx.restore();
      return true;
    }
    const tctx = stamp.getContext("2d");
    if (!tctx) {
      ctx.restore();
      return false;
    }
    const px = Math.max(16, Math.round(size));
    stamp.width = px;
    stamp.height = px;
    tctx.clearRect(0, 0, px, px);
    contain(tctx, 0, 0, px, px);
    tctx.globalCompositeOperation = "source-in";
    tctx.fillStyle = fill;
    tctx.fillRect(0, 0, px, px);
    tctx.globalCompositeOperation = "source-over";
    ctx.drawImage(stamp, x - size / 2, y - size / 2, size, size);
    ctx.restore();
    return true;
  }

  function drawChainNode(chainId: HeroChainId, loc: Vec) {
    if (!ctx) return;
    const paint = heroChainNodePaint(theme, chainId);
    const { radius: r } = paint;
    const inset = HERO_CHAIN_NODE.inset;
    const alphas = heroChainNodeAlphas(paint, theme.dark);

    glow(loc.x, loc.y, r * HERO_CHAIN_NODE.glowScale, paint.aura, alphas.glow);
    ctx.beginPath();
    ctx.arc(loc.x, loc.y, r, 0, Math.PI * 2);
    ctx.fillStyle = withAlpha(paint.aura, alphas.fill);
    ctx.fill();

    const markSize = (r - inset) * 2;
    if (paint.markKey && !paint.unknown) {
      if (
        !stampLogo(logos.get(paint.markKey), loc.x, loc.y, markSize, paint.ink)
      ) {
        ctx.font = `700 ${paint.fallbackFontSize}px ui-sans-serif, system-ui, sans-serif`;
        ctx.textAlign = "center";
        ctx.textBaseline = "middle";
        ctx.fillStyle = withAlpha(paint.ink, 0.92);
        ctx.fillText(paint.fallbackLetter, loc.x, loc.y + 0.5);
      }
    } else {
      ctx.font = `700 ${paint.fallbackFontSize}px ui-sans-serif, system-ui, sans-serif`;
      ctx.textAlign = "center";
      ctx.textBaseline = "middle";
      ctx.fillStyle = withAlpha(paint.ink, 0.88);
      ctx.fillText(paint.fallbackLetter, loc.x, loc.y + (paint.unknown ? 1 : 0.5));
    }

    ctx.beginPath();
    ctx.arc(loc.x, loc.y, r, 0, Math.PI * 2);
    ctx.strokeStyle = withAlpha(
      paint.stroke ?? paint.aura,
      alphas.stroke,
    );
    ctx.lineWidth = HERO_CHAIN_NODE.lineWidth;
    if (paint.dashStroke) ctx.setLineDash([5, 4]);
    ctx.stroke();
    ctx.setLineDash([]);
  }

  function drawNode(body: Body, loc: Vec) {
    if (!ctx || body.role === "hub") return;
    const color = tintColor(theme, body.tint);
    if (body.role === "soon") {
      ctx.beginPath();
      ctx.arc(loc.x, loc.y, 11, 0, Math.PI * 2);
      ctx.fillStyle = withAlpha(theme.background, theme.dark ? 0.55 : 0.7);
      ctx.fill();
      ctx.strokeStyle = withAlpha(color, 0.7);
      ctx.lineWidth = 1.15;
      ctx.setLineDash([3, 3]);
      ctx.stroke();
      ctx.setLineDash([]);
      ctx.font = "600 12px ui-sans-serif, system-ui, sans-serif";
      ctx.textAlign = "center";
      ctx.textBaseline = "middle";
      ctx.fillStyle = withAlpha(color, 0.92);
      ctx.fillText("?", loc.x, loc.y + 0.5);
      return;
    }
    if (body.role === "chain") {
      drawChainNode(body.id as HeroChainId, loc);
      return;
    }
    const { tw, pw, ph } = venueBadge(body.label);
    roundRect(loc.x - pw / 2, loc.y - ph / 2, pw, ph, ph / 2);
    ctx.fillStyle = withAlpha(color, theme.dark ? 0.28 : 0.2);
    ctx.fill();
    ctx.strokeStyle = withAlpha(color, 0.95);
    ctx.lineWidth = 1.15;
    ctx.stroke();
    ctx.textAlign = "center";
    ctx.textBaseline = "middle";
    ctx.fillStyle = withAlpha(theme.foreground, 0.92);
    ctx.fillText(body.label, loc.x, loc.y + 0.5, tw);
  }

  function fadeEdges() {
    if (!ctx) return;
    ctx.save();
    ctx.globalCompositeOperation = "destination-in";
    const padX = Math.max(28, width * 0.055);
    const padY = Math.max(24, height * 0.05);
    ctx.translate(width * 0.52, height * 0.5);
    ctx.scale(
      Math.max(1, width / 2 - padX * 0.2),
      Math.max(1, height / 2 - padY * 0.2),
    );
    const fade = ctx.createRadialGradient(0, 0, 0.62, 0, 0, 1);
    fade.addColorStop(0, "rgba(0,0,0,1)");
    fade.addColorStop(0.88, "rgba(0,0,0,1)");
    fade.addColorStop(1, "rgba(0,0,0,0)");
    ctx.fillStyle = fade;
    ctx.beginPath();
    ctx.arc(0, 0, 1, 0, Math.PI * 2);
    ctx.fill();
    ctx.restore();
  }

  function drawPacket(packet: Packet, loc: Vec, localT: number) {
    if (!ctx) return;
    const edge = Math.min(localT, 1 - localT);
    if (edge < 0.08) return;
    ctx.beginPath();
    ctx.arc(loc.x, loc.y, 3.1, 0, Math.PI * 2);
    ctx.fillStyle = packet.color;
    ctx.fill();
  }

  function draw(dt: number) {
    if (!ctx) return;
    theme = readNexusTheme(options.host);
    if (!options.reduced) {
      time += dt;
      const hubEase = 1 - Math.exp(-dt * HERO_LEAF_EASE);
      for (const chain of HERO_CHAINS) {
        const target = heroLeafR(chain, focus);
        leafRNow[chain] = lerp(leafRNow[chain], target, hubEase);
        if (Math.abs(leafRNow[chain] - target) < 0.2) leafRNow[chain] = target;
      }
      const chainTarget = heroChainR(focus);
      chainRNow = lerp(chainRNow, chainTarget, hubEase);
      if (Math.abs(chainRNow - chainTarget) < 0.2) chainRNow = chainTarget;
      const markTarget = heroHubMark(focus);
      hubMarkNow = lerp(hubMarkNow, markTarget, hubEase);
      if (Math.abs(hubMarkNow - markTarget) < 0.2) hubMarkNow = markTarget;
      const glowTarget = heroHubGlow(focus);
      hubGlowNow = lerp(hubGlowNow, glowTarget, hubEase);
      if (Math.abs(hubGlowNow - glowTarget) < 0.2) hubGlowNow = glowTarget;
      for (const packet of packets) {
        const legs = Math.max(1, packet.path.length - 1);
        packet.t += (packet.speed * dt) / legs;
        while (packet.t >= 1) {
          packet.t -= 1;
          reroute(packet);
        }
      }
    } else {
      for (const chain of HERO_CHAINS) {
        leafRNow[chain] = heroLeafR(chain, focus);
      }
      chainRNow = heroChainR(focus);
      hubMarkNow = heroHubMark(focus);
      hubGlowNow = heroHubGlow(focus);
    }
    const { cx, cy, scale } = layout();
    const pos = placeAll(0, 0, chainRNow);

    ctx.clearRect(0, 0, width, height);
    ctx.save();
    ctx.translate(cx, cy);
    ctx.scale(scale, scale);
    glow(0, 0, chainRNow * 1.12, theme.accent, theme.dark ? 0.13 : 0.08);
    drawOrbit(0, 0, chainRNow, theme.accent, theme.dark ? 0.16 : 0.14);
    for (const body of bodies) {
      if (body.role !== "chain") continue;
      const loc = pos.get(body.id);
      if (!loc) continue;
      const chainId = body.id as HeroChainId;
      const deskR = leafRNow[chainId];
      const aura = chainBackdropColor(theme, chainId, focus);
      glow(
        loc.x,
        loc.y,
        deskR * 0.85,
        aura,
        theme.dark ? 0.12 : 0.08,
      );
      drawOrbit(
        loc.x,
        loc.y,
        deskR,
        aura,
        theme.dark ? 0.28 : 0.22,
      );
    }
    const hubCables = hubChainCables(pos);
    drawCables(pos, hubCables);

    for (const packet of packets) {
      const hop = hopAtProgress(packet.path, Math.min(1, packet.t));
      if (!hop) continue;
      packet.color = tintColor(theme, hopTrafficTint(hop.fromId, hop.toId));
      const from = pos.get(hop.fromId);
      const to = pos.get(hop.toId);
      if (!from || !to) continue;
      let loc: Vec;
      if (isHubChainHop(hop.fromId, hop.toId)) {
        const chainId = (
          hop.fromId === "aggro" ? hop.toId : hop.fromId
        ) as HeroChainId;
        const cable = hubCables.get(chainId);
        loc = cable
          ? sampleHubChainCable(cable, hop.fromId, hop.localT)
          : alongCable(from, to, hop.localT);
      } else {
        loc = alongCable(from, to, hop.localT);
      }
      drawPacket(packet, loc, hop.localT);
    }

    for (const body of bodies) {
      if (body.role === "hub") continue;
      const loc = pos.get(body.id);
      if (loc) drawNode(body, loc);
    }

    const pulse = options.reduced ? 1 : 1 + Math.sin(time * 2.1) * 0.05;
    glow(0, 0, hubGlowNow * pulse, theme.accent, 0.24);
    drawMark(0, 0, hubMarkNow * pulse);
    ctx.font = "700 12px ui-sans-serif, system-ui, sans-serif";
    ctx.textAlign = "center";
    ctx.textBaseline = "top";
    ctx.fillStyle = withAlpha(theme.foreground, 0.9);
    ctx.fillText("Aggro", 0, 38);
    ctx.restore();
    fadeEdges();
  }

  for (const [id, src] of Object.entries(CHAIN_MARK_SRC)) {
    const img = new Image();
    img.decoding = "async";
    img.src = src;
    img.onload = () => {
      if (running) draw(0);
    };
    logos.set(id, img);
  }

  let last = 0;
  function tick(now: number) {
    if (!running) return;
    const dt = Math.min(0.033, (now - last) / 1000 || 0.016);
    last = now;
    draw(dt);
    raf = window.requestAnimationFrame(tick);
  }

  function prunePackets() {
    const ids = new Set(bodies.map((body) => body.id));
    const live = new Set<string>(traffic());
    for (let i = packets.length - 1; i >= 0; i -= 1) {
      const packet = packets[i]!;
      if (!live.has(packet.chainId) || packet.path.some((id) => !ids.has(id))) {
        packets.splice(i, 1);
      }
    }
  }

  function applyFocus(next: HeroChainId | null) {
    const resolved =
      next && (HERO_CHAINS as readonly string[]).includes(next) ? next : null;
    if (resolved === focus) return;
    focus = resolved;
    bodies = buildBodies(focus);
    prunePackets();
    syncConvoy();
    if (options.reduced || !running) {
      for (const chain of HERO_CHAINS) {
        leafRNow[chain] = heroLeafR(chain, focus);
      }
      chainRNow = heroChainR(focus);
      hubMarkNow = heroHubMark(focus);
      hubGlowNow = heroHubGlow(focus);
    }
    if (running) draw(0);
  }

  function seed() {
    packets.length = 0;
    syncConvoy();
  }

  return {
    start() {
      if (running) return;
      running = true;
      paintSize();
      if (packets.length === 0) seed();
      last = performance.now();
      draw(0);
      if (options.reduced) return;
      raf = window.requestAnimationFrame(tick);
    },
    stop() {
      running = false;
      window.cancelAnimationFrame(raf);
    },
    resize() {
      paintSize();
      draw(0);
    },
    setPointer(nx: number, ny: number) {
      pointer = {
        x: Math.max(-1, Math.min(1, nx)),
        y: Math.max(-1, Math.min(1, ny)),
      };
    },
    setFocusChain(chain) {
      applyFocus(chain);
    },
  };
}
