import { describe, expect, it } from "vitest";
import { MARKET_PROFILES, marketComposition, marketOrderCan, marketProfileByHash, marketProfileById, sourceOfferCompatibility } from "./market-profile.ts";
import { marketAddressIdentity } from "./market-address.ts";
import { VENUE_ADDRESSES, defaultWatchAddresses, venueFromAddress } from "./venues.ts";

describe("reviewed marketplace deployments", () => {
  it("pins every version and separates dependencies from order contracts", () => {
    expect(MARKET_PROFILES).toHaveLength(28);
    const ask = marketProfileById("jpg-v3-ask")!;
    expect(marketProfileByHash(ask.paymentHash, "PlutusV2", "mainnet")).toBe(ask);
    expect(marketProfileByHash(ask.paymentHash, "PlutusV1", "mainnet")).toBeNull();
    expect(marketProfileByHash(ask.paymentHash, "PlutusV2", "preprod")).toBeNull();
    for (const p of MARKET_PROFILES) {
      expect(Object.keys(p.actions).filter(action => action !== "settleAuction").sort()).toEqual(["acceptOffer", "buy", "cancelOffer", "migrate", "unlist"]);
      if (p.actions.settleAuction) expect(p.id).toBe("cnft-v3-auction");
      expect(p.evidence.ticket).toMatch(/^(?:NFT-|#)\d+$/);
      if (["fee", "treasury", "configuration", "mint"].includes(p.role)) expect(Object.values(p.actions)).not.toContain(true);
    }
    expect(marketProfileById("jpg-fee-collector")?.role).toBe("fee");
    expect(venueFromAddress("addr1xxzvcf02fs5e282qk3pmjkau2emtcsj5wrukxak3np90n2evjel5h55fgjcxgchp830r7h2l5msrlpt8262r3nvr8eksg6pw3p")).toBeNull();
  });

  it("never exposes mutable capability or provenance state", () => {
    const p = marketProfileById("tokhun-v1")!;
    expect(() => Reflect.set(p.actions, "buy", true)).not.toThrow();
    expect(p.actions.buy).toBe(false);
    expect(Object.isFrozen(p.evidence.vectors)).toBe(true);
    expect(Object.isFrozen(MARKET_PROFILES)).toBe(true);
  });

  it("admits qualified CNFT branches while keeping auctions, counters and creation separate", () => {
    const allowed: Record<string, string[]> = {
      "cnft-v1": ["buy", "unlist"], "cnft-v2": ["buy", "unlist"],
      "cnft-v3-direct": ["buy", "unlist", "acceptOffer", "cancelOffer"],
      "cnft-v3-escrow": ["cancelOffer"], "cnft-v3-exchanger": ["cancelOffer"],
    };
    for (const [id, actions] of Object.entries(allowed)) {
      const profile = marketProfileById(id)!;
      expect(profile.maxOrders).toBe(id === "cnft-v3-escrow" ? 16 : 1);
      for (const [action, enabled] of Object.entries(profile.actions)) expect(enabled).toBe(actions.includes(action));
      expect(profile.actions.migrate).toBe(false);
    }
    expect(marketProfileById("cnft-v3-exchanger")?.role).toBe("market");
  });

  it("matches complete checksummed credentials and rejects address prefixes", () => {
    const base = VENUE_ADDRESSES["jpg-v3"], enterprise = VENUE_ADDRESSES["jpg-v3-ask-v1"];
    expect(marketAddressIdentity(base)).toEqual(marketAddressIdentity(enterprise));
    expect(venueFromAddress(base)).toBe("jpg-v3");
    expect(venueFromAddress(base.toUpperCase())).toBe("jpg-v3");
    expect(marketAddressIdentity(base.slice(0, -1) + "q")).toBeNull();
    expect(marketAddressIdentity("addr_test" + base.slice(4))).toBeNull();
    expect(marketAddressIdentity(base.slice(0, 40) + "q".repeat(63))).toBeNull();
    expect(marketAddressIdentity("ADDR" + base.slice(4))).toBeNull();
    for (const address of defaultWatchAddresses()) expect(marketAddressIdentity(address)).not.toBeNull();
  });

  it("fails closed for missing, mismatched and unverified order identities", () => {
    expect(marketOrderCan({ venue: "jpg-v3" }, "buy")).toBe(false);
    expect(marketOrderCan({ venue: "aggro" }, "migrate")).toBe(false);
    expect(marketOrderCan({ venue: "aggro" }, "acceptOffer")).toBe(true);
    expect(marketOrderCan({ venue: "tokhun", marketProfile: "tokhun-v1", marketAddress: VENUE_ADDRESSES.tokhun }, "buy")).toBe(false);
    expect(marketOrderCan({ venue: "jpg-v3", marketProfile: "jpg-v3-ask", marketAddress: VENUE_ADDRESSES["jpg-v2"] }, "buy")).toBe(false);
  });

  it("enforces input restrictions for cancellations as well as fills", () => {
    const swap = { venue: "jpg-v2", marketProfile: "jpg-v2-swap" };
    const ask = { venue: "jpg-v3", marketProfile: "jpg-v3-ask" };
    for (const action of ["buy", "unlist", "cancelOffer"] as const) {
      expect(marketComposition([swap, ask], action).compatible).toBe(false);
      expect(marketComposition([swap, swap], action).compatible).toBe(true);
    }
    expect(marketComposition([ask, { venue: "aggro" }], "buy").compatible).toBe(true);
    expect(marketComposition([swap, swap, swap], "buy").compatible).toBe(false);
    expect(marketComposition(Array.from({ length: 10 }, () => ask), "buy").compatible).toBe(true);
    expect(marketComposition([{ venue: "jamonbread", marketProfile: "jab-instant-buy" }, { venue: "jamonbread", marketProfile: "jab-instant-buy" }], "unlist").compatible).toBe(false);
  });

  it("admits qualified Genesis, Flipr and JOB V1 actions without widening composition or offers", () => {
    for (const [venue, profile] of [["genesishouse", "genesis-v1"], ["genesishouse", "genesis-v2"], ["genesishouse", "genesis-v4"], ["flipr", "flipr-v1"], ["flipr", "flipr-v2"], ["jamonbread", "jab-legacy"]]) {
      const order = { venue, marketProfile: profile };
      for (const action of ["buy", "unlist"] as const) {
        expect(marketComposition([order], action).compatible).toBe(true);
        expect(marketComposition([order, order], action).compatible).toBe(false);
        expect(marketComposition([order, { venue: "aggro" }], action).compatible).toBe(false);
      }
      for (const action of ["migrate", "acceptOffer", "cancelOffer"] as const) expect(marketComposition([order], action).compatible).toBe(false);
      expect(marketProfileById(profile)?.migration).toBe("staged");
    }
  });

  it("binds every composition to verified actions, venue identity and the aggregate cap", () => {
    const aggro = { venue: "aggro" }, jpg = { venue: "jpg-v3", marketProfile: "jpg-v3-ask" };
    expect(marketComposition([aggro, jpg], "unlist").compatible).toBe(true);
    expect(marketComposition([jpg], "acceptOffer").compatible).toBe(false);
    expect(marketComposition([{ venue: "tokhun", marketProfile: "tokhun-v1" }], "buy").compatible).toBe(false);
    expect(marketComposition([{ venue: "wayup", marketProfile: "jpg-v3-ask" }], "buy").compatible).toBe(false);
    expect(marketComposition([{ venue: "aggro", marketProfile: "jpg-v3-ask" }], "buy").compatible).toBe(false);
    expect(marketComposition([{ venue: "aggro", marketProfile: "" }], "buy").compatible).toBe(true);
    expect(marketComposition(Array.from({ length: 10 }, () => aggro), "buy").compatible).toBe(true);
    expect(marketComposition(Array.from({ length: 11 }, () => aggro), "buy").compatible).toBe(false);
    expect(marketComposition([aggro, ...Array.from({ length: 9 }, () => jpg)], "buy").compatible).toBe(true);
    expect(marketComposition([aggro, ...Array.from({ length: 10 }, () => jpg)], "buy").compatible).toBe(false);
  });

  it("allows listed offer fills only for the exact proven source and offer pair", () => {
    const aggro = { venue: "aggro" }, swap = { venue: "jpg-v2", marketProfile: "jpg-v2-swap" };
    expect(sourceOfferCompatibility(undefined, aggro).compatible).toBe(true);
    expect(sourceOfferCompatibility(undefined, swap).compatible).toBe(true);
    expect(sourceOfferCompatibility(aggro, aggro).compatible).toBe(true);
    expect(sourceOfferCompatibility(swap, swap).compatible).toBe(true);
    const tokenriot = { venue: "tokenriot", marketProfile: "tokenriot-market" };
    expect(sourceOfferCompatibility(tokenriot, tokenriot).compatible).toBe(true);
    for (const source of [aggro, swap, { venue: "jpg-v3", marketProfile: "jpg-v3-ask" }, { venue: "wayup", marketProfile: "wayup-ask" }, { venue: "tokenriot", marketProfile: "tokenriot-market" }]) {
      expect(sourceOfferCompatibility(source, source === aggro ? swap : aggro).compatible).toBe(false);
    }
    expect(sourceOfferCompatibility(undefined, { venue: "jpg-v2", marketProfile: "jpg-v3-ask" }).compatible).toBe(false);
    expect(sourceOfferCompatibility(undefined, { venue: "tokenriot", marketProfile: "tokenriot-market" }).compatible).toBe(false);
  });

  it("admits proven exact profile sets while retaining per-profile and incompatible input rules", () => {
    const aggro = { venue: "aggro" }, jpg = { venue: "jpg-v3", marketProfile: "jpg-v3-ask" }, wayup = { venue: "wayup", marketProfile: "wayup-ask" };
    for (const action of ["buy", "unlist"] as const) {
      for (const orders of [[aggro, jpg], [aggro, wayup], [jpg, wayup], [aggro, jpg, wayup]]) expect(marketComposition(orders, action).compatible).toBe(true);
      expect(marketComposition([aggro, wayup, wayup], action).compatible).toBe(true);
      expect(marketComposition([jpg, ...Array.from({ length: 8 }, () => aggro), wayup], action).compatible).toBe(true);
      for (const order of [{ venue: "jamonbread", marketProfile: "jab-instant-buy" }, { venue: "tokenriot", marketProfile: "tokenriot-market" }, { venue: "jpg-v2", marketProfile: "jpg-v2-swap" }, { venue: "jpg-v2", marketProfile: "jpg-legacy-buysell" }]) expect(marketComposition([aggro, order], action).compatible).toBe(false);
    }
    expect(marketComposition([jpg, wayup], "acceptOffer").compatible).toBe(false);
    expect(marketComposition([aggro, wayup], "migrate").compatible).toBe(false);
  });
});
