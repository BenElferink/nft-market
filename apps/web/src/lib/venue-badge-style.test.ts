import { describe, expect, it } from "vitest";
import { venueBadgeShowsChainStyle } from "./venue-badge-style";

describe("venueBadgeShowsChainStyle", () => {
  it("shows chain styling for guests", () => {
    expect(
      venueBadgeShowsChainStyle(undefined, { isConnected: false, connectedChain: null }),
    ).toBe(true);
    expect(
      venueBadgeShowsChainStyle("cardano", { isConnected: false, connectedChain: null }),
    ).toBe(true);
  });

  it("hides chain styling when the filter matches the connected wallet chain", () => {
    expect(
      venueBadgeShowsChainStyle("cardano", {
        isConnected: true,
        connectedChain: "cardano",
      }),
    ).toBe(false);
  });

  it("shows chain styling when the filter is All or another chain", () => {
    expect(
      venueBadgeShowsChainStyle(undefined, {
        isConnected: true,
        connectedChain: "cardano",
      }),
    ).toBe(true);
    expect(
      venueBadgeShowsChainStyle("midnight", {
        isConnected: true,
        connectedChain: "cardano",
      }),
    ).toBe(true);
  });
});
