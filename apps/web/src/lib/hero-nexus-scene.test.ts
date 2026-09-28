import { describe, expect, it } from "vitest";
import {
  evenRingAngle,
  HERO_AGGRO_DESK,
  HERO_CHAIN_ANGLE,
  HERO_CHAINS,
  HERO_DESIGN,
  HERO_FOCUS_PACKETS,
  HERO_GUEST_HUB_KEEPOUT,
  HERO_HUB_KEEPOUT,
  HERO_ORBIT,
  buildHubChainCable,
  heroChainCableRadius,
  heroChainNodePaint,
  heroChainR,
  heroHubCableRadius,
  hubChainCableEnds,
  hubChainWaveOffset,
  isHubChainHop,
  sampleHubChainCable,
  heroChainTint,
  heroHubGlow,
  heroHubMark,
  HERO_PACKET_SPEED,
  HERO_SHRUNK_UNKNOWNS,
  heroDesksForChain,
  heroFocusChain,
  heroLeafR,
  heroPacketPhases,
  heroPacketSlots,
  heroSoonDeskId,
  heroTrafficChains,
  heroUnknownCount,
  hopAtProgress,
  hopTrafficTint,
  alongCable,
  heroDeskChain,
  heroLayout,
  heroRoundTrip,
  isLiveTxHop,
  lerp,
  NEXUS_VENUES,
  spunAngle,
  stadiumReach,
  withAlpha,
} from "./hero-nexus-scene";

describe("hero nexus math", () => {
  it("samples packets on the straight cable, not a curve", () => {
    expect(lerp(0, 10, 0.5)).toBe(5);
    const from = { x: 0, y: 0 };
    const to = { x: 100, y: 50 };
    expect(alongCable(from, to, 0)).toEqual(from);
    expect(alongCable(from, to, 1)).toEqual(to);
    expect(alongCable(from, to, 0.4)).toEqual({ x: 40, y: 20 });
    const mid = alongCable(from, to, 0.5);
    expect(
      (mid.x - from.x) * (to.y - from.y) - (mid.y - from.y) * (to.x - from.x),
    ).toBe(0);
  });

  it("turns hex into rgba", () => {
    expect(withAlpha("#6d4aff", 0.5)).toBe("rgba(109, 74, 255, 0.5)");
  });

  it("places Midnight and Cardano parallel through Aggro", () => {
    expect(HERO_CHAIN_ANGLE.midnight).toBeCloseTo(Math.PI);
    expect(HERO_CHAIN_ANGLE.cardano).toBeCloseTo(0);
  });

  it("draws and animates Aggro ↔ chain cables on the same arc-length path", () => {
    const chain = { x: -200, y: 0 };
    const hub = { x: 0, y: 0 };
    const chainR = heroChainCableRadius();
    const hubR = heroHubCableRadius(68);
    const ends = hubChainCableEnds(chain, hub, chainR, hubR);
    const cable = buildHubChainCable(ends.chain, ends.hub);
    expect(isHubChainHop("aggro", "cardano")).toBe(true);
    expect(isHubChainHop("cardano", "aggro")).toBe(true);
    expect(isHubChainHop("cardano", "jpg")).toBe(false);
    expect(hubChainWaveOffset(0, 100)).toBe(0);
    expect(hubChainWaveOffset(1, 100)).toBe(0);
    expect(cable.at(0)).toEqual(ends.chain);
    expect(cable.at(1)).toEqual(ends.hub);
    const span = Math.hypot(ends.hub.x - ends.chain.x, ends.hub.y - ends.chain.y);
    expect(Math.abs(hubChainWaveOffset(0.001, span))).toBeLessThan(
      Math.abs(hubChainWaveOffset(0.22, span)) * 0.08,
    );
    expect(cable.at(0.15).y).toBeGreaterThan(ends.chain.y);
    expect(cable.at(0.35).y).toBeLessThan(ends.chain.y);
    expect(sampleHubChainCable(cable, "aggro", 0)).toEqual(ends.hub);
    expect(sampleHubChainCable(cable, "aggro", 1)).toEqual(ends.chain);
    expect(sampleHubChainCable(cable, "cardano", 0)).toEqual(ends.chain);
    expect(sampleHubChainCable(cable, "cardano", 1)).toEqual(ends.hub);
  });

  it("spaces Cardano venues evenly around the chain", () => {
    const count = NEXUS_VENUES.length;
    const step = (Math.PI * 2) / count;
    const angles = NEXUS_VENUES.map((_, index) => evenRingAngle(index, count));
    for (let i = 1; i < angles.length; i += 1) {
      expect(angles[i]! - angles[i - 1]!).toBeCloseTo(step);
    }
    expect(angles[0]! + Math.PI * 2 - angles.at(-1)!).toBeCloseTo(step);
    const chord = 2 * HERO_DESIGN.leafR * Math.sin(step / 2);
    expect(chord).toBeGreaterThan(90);
  });

  it("spins chains and desks in opposite directions", () => {
    expect(HERO_ORBIT.chain).toBeGreaterThan(0);
    expect(HERO_ORBIT.venue).toBeLessThan(0);
    expect(spunAngle(HERO_CHAIN_ANGLE.midnight, HERO_ORBIT.chain, 10)).not.toBe(HERO_CHAIN_ANGLE.midnight);
    expect(spunAngle(HERO_CHAIN_ANGLE.midnight, HERO_ORBIT.chain, 10, true)).toBe(HERO_CHAIN_ANGLE.midnight);
    expect(spunAngle(0, HERO_ORBIT.venue, 10)).not.toBe(0);
  });

  it("shows Aggro and every live Cardano desk on the map", () => {
    expect(NEXUS_VENUES.map((venue) => venue.label)).toEqual([
      "Aggro",
      "Tokhun",
      "Genesis House",
      "JPG Store",
      "CNFT.io",
      "Jam on Bread",
      "Flipr",
      "Token Riot",
      "Wayup",
      "Crashr",
    ]);
    expect(HERO_AGGRO_DESK).not.toBe("aggro");
    expect(heroDeskChain(HERO_AGGRO_DESK)).toBe("cardano");
  });

  it("animates Aggro ↔ a traffic chain ↔ that chain’s desks", () => {
    const guest = heroTrafficChains(null);
    const cardano = heroTrafficChains("cardano");
    expect(guest).toEqual([]);
    expect(isLiveTxHop("aggro", "cardano", guest)).toBe(false);
    expect(isLiveTxHop("cardano", "jpg", cardano)).toBe(true);
    expect(isLiveTxHop("jpg", "cardano", cardano)).toBe(true);
    expect(isLiveTxHop("cardano", "tokhun", cardano)).toBe(true);
    expect(isLiveTxHop("cardano", "cnft", cardano)).toBe(true);
    expect(isLiveTxHop("cardano", "genesis", cardano)).toBe(true);
    expect(isLiveTxHop("genesis", "cardano", cardano)).toBe(true);
    expect(isLiveTxHop("cardano", "tokenriot", cardano)).toBe(true);
    expect(isLiveTxHop("cardano", HERO_AGGRO_DESK, cardano)).toBe(true);
    expect(isLiveTxHop("aggro", HERO_AGGRO_DESK, cardano)).toBe(false);
    expect(isLiveTxHop("aggro", "jpg", cardano)).toBe(false);
    expect(isLiveTxHop("aggro", "midnight", guest)).toBe(false);
    expect(isLiveTxHop("midnight", "midnight-soon-0", guest)).toBe(false);
    expect(isLiveTxHop("aggro", "midnight", cardano)).toBe(false);
    expect(isLiveTxHop("midnight", "midnight-soon-0", cardano)).toBe(false);
    expect(isLiveTxHop("cardano", "cardano-soon-0", guest)).toBe(false);
  });

  it("sends each packet Aggro → Cardano → a desk → Cardano → Aggro", () => {
    expect(heroRoundTrip("jpg")).toEqual([
      "aggro",
      "cardano",
      "jpg",
      "cardano",
      "aggro",
    ]);
    const path = heroRoundTrip("tokhun");
    expect(hopAtProgress(path, 0)?.fromId).toBe("aggro");
    expect(hopAtProgress(path, 0)?.toId).toBe("cardano");
    expect(hopAtProgress(path, 0.3)?.fromId).toBe("cardano");
    expect(hopAtProgress(path, 0.3)?.toId).toBe("tokhun");
    expect(hopAtProgress(path, 0.55)?.fromId).toBe("tokhun");
    expect(hopAtProgress(path, 0.55)?.toId).toBe("cardano");
    expect(hopAtProgress(path, 0.8)?.fromId).toBe("cardano");
    expect(hopAtProgress(path, 0.8)?.toId).toBe("aggro");
    expect(hopAtProgress(path, 1)).toBeNull();
    for (const venue of NEXUS_VENUES) {
      const trip = heroRoundTrip(venue.id);
      for (let i = 0; i < trip.length - 1; i += 1) {
        expect(isLiveTxHop(trip[i]!, trip[i + 1]!, heroTrafficChains("cardano"))).toBe(
          true,
        );
      }
    }
    expect(heroRoundTrip("midnight-soon-0", "midnight")).toEqual([
      "aggro",
      "midnight",
      "midnight-soon-0",
      "midnight",
      "aggro",
    ]);
    expect(heroDeskChain("jpg")).toBe("cardano");
    expect(heroDeskChain(HERO_AGGRO_DESK)).toBe("cardano");
    expect(heroDeskChain("aggro")).toBeNull();
    expect(heroDeskChain("midnight-soon-2")).toBe("midnight");
    expect(heroDeskChain("cardano-soon-0")).toBe("cardano");
  });

  it("uses accent on Aggro hops and the chain color on venue hops", () => {
    expect(hopTrafficTint("aggro", "cardano")).toBe("accent");
    expect(hopTrafficTint("cardano", "aggro")).toBe("accent");
    expect(hopTrafficTint("cardano", "jpg")).toBe("cardano");
    expect(hopTrafficTint("tokhun", "cardano")).toBe("cardano");
    expect(hopTrafficTint("genesis", "cardano")).toBe("cardano");
    expect(hopTrafficTint("cardano", HERO_AGGRO_DESK)).toBe("accent");
    expect(hopTrafficTint(HERO_AGGRO_DESK, "cardano")).toBe("accent");
    expect(hopTrafficTint("aggro", "midnight")).toBe("accent");
    expect(hopTrafficTint("midnight", "midnight-soon-0")).toBe("midnight");
  });

  it("spaces three compact unknown desks around every chain until a wallet connects", () => {
    expect(HERO_SHRUNK_UNKNOWNS).toBe(3);
    const step = (Math.PI * 2) / HERO_SHRUNK_UNKNOWNS;
    const angles = [0, 1, 2].map((index) =>
      evenRingAngle(index, HERO_SHRUNK_UNKNOWNS),
    );
    for (let i = 1; i < angles.length; i += 1) {
      expect(angles[i]! - angles[i - 1]!).toBeCloseTo(step);
    }
    for (const chain of HERO_CHAINS) {
      expect(heroUnknownCount(chain, null)).toBe(HERO_SHRUNK_UNKNOWNS);
      const desks = heroDesksForChain(chain, null);
      expect(desks).toHaveLength(HERO_SHRUNK_UNKNOWNS);
      expect(desks.every((desk) => desk.role === "soon" && desk.label === "?")).toBe(
        true,
      );
      expect(desks.map((desk) => desk.id)).toEqual(
        [0, 1, 2].map((index) => heroSoonDeskId(chain, index)),
      );
    }
  });

  it("reveals named desks only on the connected chain and shrinks the others", () => {
    expect(heroFocusChain(false, "cardano")).toBeNull();
    expect(heroFocusChain(true, null)).toBeNull();
    expect(heroFocusChain(true, "cardano")).toBe("cardano");
    expect(heroDesksForChain("cardano", "cardano").map((desk) => desk.id)).toEqual(
      NEXUS_VENUES.map((venue) => venue.id),
    );
    expect(heroUnknownCount("cardano", "cardano")).toBe(0);
    expect(heroUnknownCount("midnight", "cardano")).toBe(HERO_SHRUNK_UNKNOWNS);
    expect(heroDesksForChain("midnight", "cardano")).toHaveLength(HERO_SHRUNK_UNKNOWNS);
    expect(heroDesksForChain("midnight", "midnight")).toEqual([]);
    expect(heroLeafR("cardano", null)).toBe(HERO_DESIGN.soonLeafR);
    expect(heroLeafR("midnight", null)).toBe(HERO_DESIGN.soonLeafR);
    expect(heroLeafR("cardano", "cardano")).toBe(HERO_DESIGN.leafR);
    expect(heroLeafR("midnight", "cardano")).toBe(HERO_DESIGN.soonLeafR);
    expect(HERO_DESIGN.soonLeafR).toBeLessThan(HERO_DESIGN.leafR);
    expect(HERO_DESIGN.soonLeafR).toBeGreaterThan(70);
  });

  it("keeps parallel packets evenly spaced on a chain", () => {
    expect(HERO_FOCUS_PACKETS).toBe(5);
    expect(heroPacketSlots(null)).toBe(0);
    expect(heroPacketSlots("cardano")).toBe(5);
    expect(HERO_PACKET_SPEED).toBeGreaterThan(0.3);
    const gap = (times: number[]) => {
      const sorted = [...times].sort((a, b) => a - b);
      let min = 1 - (sorted.at(-1)! - sorted[0]!);
      for (let i = 1; i < sorted.length; i += 1) {
        min = Math.min(min, sorted[i]! - sorted[i - 1]!);
      }
      return min;
    };
    expect(gap(heroPacketPhases(3))).toBeCloseTo(1 / 3);
    expect(gap(heroPacketPhases(5))).toBeCloseTo(1 / 5);
    for (const count of [3, 5]) {
      for (const t of heroPacketPhases(count)) {
        const local = (t * 4) % 1;
        expect(Math.min(local, 1 - local)).toBeGreaterThanOrEqual(0.08);
      }
    }
    expect([...heroTrafficChains(null)]).toEqual([]);
    expect([...heroTrafficChains("cardano")]).toEqual(["cardano"]);
    expect([...heroTrafficChains("midnight")]).toEqual(["midnight"]);
  });

  it("measures a pill from center to its outline", () => {
    expect(stadiumReach(80, 18, 1, 0)).toBeCloseTo(40);
    expect(stadiumReach(80, 18, -1, 0)).toBeCloseTo(40);
    expect(stadiumReach(80, 18, 0, 1)).toBeCloseTo(9);
    expect(stadiumReach(18, 18, 1, 0)).toBeCloseTo(9);
  });

  it("keeps inward desks outside the Aggro mark", () => {
    expect(HERO_DESIGN.chainR - HERO_DESIGN.leafR).toBe(HERO_HUB_KEEPOUT);
    expect(HERO_HUB_KEEPOUT).toBeGreaterThanOrEqual(100);
    expect(HERO_GUEST_HUB_KEEPOUT).toBe(
      HERO_DESIGN.guestChainR - HERO_DESIGN.soonLeafR,
    );
    expect(HERO_GUEST_HUB_KEEPOUT).toBeGreaterThan(HERO_DESIGN.guestHubMark / 2);
  });

  it("paints chain nodes from one Cardano recipe with chain overrides", () => {
    const theme = {
      accent: "#6d4aff",
      cardano: "#3d6cf0",
      midnight: "#000000",
      foreground: "#f5f2ff",
      muted: "#a8a2bd",
      background: "#07060b",
      dark: true,
    };
    const cardano = heroChainNodePaint(theme, "cardano");
    const midnight = heroChainNodePaint(theme, "midnight");
    expect(cardano.aura).toBe(theme.cardano);
    expect(cardano.stroke).toBeUndefined();
    expect(cardano.markKey).toBe("cardano");
    expect(midnight.aura).toBe(theme.muted);
    expect(midnight.stroke).toBe(theme.midnight);
    expect(midnight.ink).toBe(theme.midnight);
    expect(midnight.strokeAlpha).toBe(0.48);
    expect(midnight.markKey).toBe("midnight");
    const lightMidnight = heroChainNodePaint(
      { ...theme, midnight: "#000000", dark: false },
      "midnight",
    );
    expect(lightMidnight.ink).toBe("#000000");
    const darkMidnight = heroChainNodePaint(
      { ...theme, midnight: "#ffffff", dark: true },
      "midnight",
    );
    expect(darkMidnight.ink).toBe("#ffffff");
    expect(cardano.unknown).toBe(false);
    expect(midnight.unknown).toBe(false);
  });

  it("keeps Midnight muted until that chain is in session", () => {
    expect(heroChainTint("midnight", null)).toBe("muted");
    expect(heroChainTint("midnight", "cardano")).toBe("muted");
    expect(heroChainTint("midnight", "midnight")).toBe("midnight");
    expect(heroChainTint("cardano", "cardano")).toBe("cardano");
    expect(heroChainTint("cardano", null)).toBe("cardano");
  });

  it("compacts the guest hub orbit and mark without touching connected sizing", () => {
    expect(heroChainR(null)).toBe(HERO_DESIGN.guestChainR);
    expect(heroChainR("cardano")).toBe(HERO_DESIGN.chainR);
    expect(heroHubMark(null)).toBe(HERO_DESIGN.guestHubMark);
    expect(heroHubMark("midnight")).toBe(HERO_DESIGN.hubMark);
    expect(heroHubGlow(null)).toBeLessThan(heroHubGlow("cardano"));
  });

  it("keeps Aggro and chain orbits large", () => {
    expect(HERO_DESIGN.chainR).toBeGreaterThan(250);
    expect(HERO_DESIGN.leafR).toBeGreaterThan(140);
  });

  it("scales the whole designed scene down on smaller canvases", () => {
    const desktop = heroLayout(948, 768);
    const phone = heroLayout(390, 576);
    expect(desktop.chainR).toBe(HERO_DESIGN.chainR);
    expect(desktop.leafR).toBe(HERO_DESIGN.leafR);
    expect(phone.chainR).toBe(desktop.chainR);
    expect(phone.leafR).toBe(desktop.leafR);
    expect(desktop.scale).toBeLessThanOrEqual(1);
    expect(phone.scale).toBeLessThan(desktop.scale);
    expect(phone.scale * phone.leafR).toBeLessThan(desktop.scale * desktop.leafR);
  });

  it("centers Aggro on the canvas x axis", () => {
    for (const width of [390, 768, 948, 1280]) {
      const { cx } = heroLayout(width, 576);
      expect(cx).toBe(width / 2);
    }
  });

  it("keeps the scaled scene inside the unfaded frame", () => {
    const samples = [
      { width: 948, height: 768 },
      { width: 390, height: 576 },
      { width: 1280, height: 768 },
    ];
    for (const size of samples) {
      const { cy, scale, chainR, leafR } = heroLayout(size.width, size.height);
      const reachY = (chainR + leafR) * scale;
      expect(cy - reachY).toBeGreaterThan(size.height * 0.02);
      expect(cy + reachY).toBeLessThan(size.height * 0.98);
    }
  });
});
