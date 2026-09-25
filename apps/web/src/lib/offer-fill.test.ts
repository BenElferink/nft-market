import { describe, expect, it } from "vitest";
import { VENUE_ADDRESSES } from "@aggro/types";
import { identityFromAddresses } from "./cardano-address";
import { offerFillPayoutAddress, sessionCanFillOffer } from "./offer-fill";

const john = identityFromAddresses({ address: "addr_john", addresses: ["addr_john"] });
const alex = identityFromAddresses({ address: "addr_alex", addresses: ["addr_alex"] });

describe("sessionCanFillOffer", () => {
  it("lets John fill while the NFT is listed on a contract", () => {
    expect(
      sessionCanFillOffer({
        identity: john,
        connectedChain: "cardano",
        listingSeller: "addr_john",
      }),
    ).toBe(true);
    expect(
      sessionCanFillOffer({
        identity: alex,
        connectedChain: "cardano",
        listingSeller: "addr_john",
      }),
    ).toBe(false);
  });

  it("does not treat the Ask/venue script as the owner", () => {
    expect(
      sessionCanFillOffer({
        identity: john,
        connectedChain: "cardano",
        listingSeller: VENUE_ADDRESSES["jpg-v3"],
      }),
    ).toBe(false);
  });

  it("lets Alex fill after he buys, even if a stale ask still names John", () => {
    expect(
      sessionCanFillOffer({
        identity: alex,
        connectedChain: "cardano",
        listingSeller: "addr_john",
        holdsAsset: true,
      }),
    ).toBe(true);
    expect(
      offerFillPayoutAddress({
        identity: alex,
        listingSeller: "addr_john",
        holdsAsset: true,
      }),
    ).toBe("addr_alex");
  });
});
