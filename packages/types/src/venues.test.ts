import { describe, expect, it } from "vitest";
import { SERVICE_ADDRESS } from "./constants.ts";
import {
  CNFTIO_ADDRESSES,
  CRASHR_ADDRESSES,
  FLIPR_ADDRESSES,
  GENESISHOUSE_ADDRESSES,
  JAMONBREAD_ADDRESSES,
  TOKENRIOT_ADDRESSES,
  TOKHUN_ADDRESSES,
  VENUE_ADDRESSES,
  VENUE_CAPABILITIES,
  VENUE_LABEL,
  WAYUP_ADDRESSES,
  defaultWatchAddresses,
  isVenueScriptAddress,
  venueCan,
  venueFromAddress,
  venueActionUnavailable,
  matchesVenue,
  VENUE_FILTER_ORDER,
} from "./venues.ts";

describe("third-party venues", () => {
  it("labels listing badges by venue", () => {
    expect(VENUE_LABEL.flipr).toBe("Flipr");
    expect(VENUE_LABEL.jamonbread).toBe("Jam on Bread");
    expect(VENUE_LABEL.crashr).toBe("Crashr");
    expect(VENUE_LABEL.tokhun).toBe("Tokhun");
    expect(VENUE_LABEL.cnftio).toBe("CNFT.io");
    expect(VENUE_LABEL.genesishouse).toBe("Genesis House");
    expect(VENUE_LABEL.tokenriot).toBe("Token Riot");
  });

  it("maps Flipr, Jam on Bread, Crashr, Tokhun, Wayup, CNFT.io, Genesis House, and Token Riot script addresses", () => {
    expect(venueFromAddress(FLIPR_ADDRESSES[0])).toBe("flipr");
    expect(venueFromAddress(FLIPR_ADDRESSES[1])).toBe("flipr");
    expect(venueFromAddress(VENUE_ADDRESSES.jamonbread)).toBe("jamonbread");
    expect(venueFromAddress(JAMONBREAD_ADDRESSES[2])).toBe("jamonbread");
    expect(venueFromAddress(CRASHR_ADDRESSES[0])).toBe("crashr");
    expect(venueFromAddress(CRASHR_ADDRESSES[1])).toBe("crashr");
    expect(venueFromAddress(TOKHUN_ADDRESSES[0])).toBe("tokhun");
    expect(venueFromAddress(VENUE_ADDRESSES.wayup)).toBe("wayup");
    expect(venueFromAddress(WAYUP_ADDRESSES[1])).toBe("wayup");
    expect(
      venueFromAddress(
        "addr1zxnk7racqx3f7kg7npc4weggmpdskheu8pm57egr9av0mtqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqq",
      ),
    ).toBe("wayup");
    expect(venueFromAddress(VENUE_ADDRESSES["jpg-v3-ask-v1"])).toBe("jpg-v3");
    expect(venueFromAddress(VENUE_ADDRESSES["jpg-v2-enterprise"])).toBe("jpg-v2");
    expect(venueFromAddress(CNFTIO_ADDRESSES[0])).toBe("cnftio");
    expect(venueFromAddress(CNFTIO_ADDRESSES[2])).toBe("cnftio");
    expect(venueFromAddress(GENESISHOUSE_ADDRESSES[0])).toBe("genesishouse");
    expect(venueFromAddress(TOKENRIOT_ADDRESSES[0])).toBe("tokenriot");
    expect(isVenueScriptAddress(VENUE_ADDRESSES["jpg-v3"])).toBe(true);
    expect(isVenueScriptAddress(SERVICE_ADDRESS)).toBe(false);
  });

  it("scans extra (Aggro) addresses before third-party scripts", () => {
    const extra = ["addr1qwatch-extra-first"];
    expect(defaultWatchAddresses(extra)[0]).toBe(extra[0]);
  });

  it("watches the new scripts by default", () => {
    const watched = new Set(defaultWatchAddresses());
    for (const address of [
      ...FLIPR_ADDRESSES,
      ...TOKHUN_ADDRESSES,
      ...CRASHR_ADDRESSES,
      ...JAMONBREAD_ADDRESSES,
      ...WAYUP_ADDRESSES,
      ...CNFTIO_ADDRESSES,
      ...GENESISHOUSE_ADDRESSES,
      ...TOKENRIOT_ADDRESSES,
      VENUE_ADDRESSES["jpg-v3-ask-v1"],
      VENUE_ADDRESSES["jpg-v2-enterprise"],
    ]) {
      expect(watched.has(address)).toBe(true);
    }
  });

  it("shows JPG Store once in the venue filter and matches both contracts", () => {
    const jpgLabels = VENUE_FILTER_ORDER.filter((venue) => venue.startsWith("jpg")).map(
      (venue) => VENUE_LABEL[venue],
    );
    expect(jpgLabels).toEqual(["JPG Store"]);
    expect(matchesVenue("jpg-v2", "jpg-v3")).toBe(true);
    expect(matchesVenue("jpg-v3", "jpg-v3")).toBe(true);
    expect(matchesVenue("aggro", "jpg-v3")).toBe(false);
  });

  it("gates actions by scripts we actually watch", () => {
    expect(venueCan("aggro", "list")).toBe(true);
    expect(venueCan("aggro", "offer")).toBe(true);
    expect(venueCan("aggro", "collectionOffer")).toBe(true);
    expect(venueCan("aggro", "updatePrice")).toBe(true);
    expect(venueCan("aggro", "migrate")).toBe(false);
    expect(venueCan("jpg-v2", "offer")).toBe(false);
    expect(venueCan("jamonbread", "offer")).toBe(false);
    expect(venueCan("jpg-v3", "offer")).toBe(false);
    expect(venueCan("crashr", "offer")).toBe(false);
    expect(venueCan("flipr", "offer")).toBe(false);
    expect(venueCan("tokhun", "offer")).toBe(false);
    expect(venueCan("wayup", "offer")).toBe(false);
    expect(venueCan("cnftio", "offer")).toBe(false);
    expect(venueCan("genesishouse", "buy")).toBe(false);
    expect(venueCan("tokenriot", "migrate")).toBe(false);
    expect(venueCan("cnftio", "list")).toBe(false);
    expect(venueCan("cnftio", "buy")).toBe(false);
    expect(venueCan("flipr", "unlist")).toBe(false);
    expect(venueCan("jpg-v3", "buy")).toBe(false);
    expect(venueCan("jpg-v3", "unlist")).toBe(false);
    expect(venueCan("jpg-v3", "migrate")).toBe(false);
    expect(venueCan("jpg-v3", "updatePrice")).toBe(false);
    expect(VENUE_CAPABILITIES["jpg-v3"].collectionOffer).toBe(false);
    expect(venueActionUnavailable("crashr", "offer")).toMatch(/Crashr/);
  });
});
