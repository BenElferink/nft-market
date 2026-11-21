import { describe, expect, it } from "vitest";
import { FOOTER_NAV, HEADER_NAV, MENU_NAV_AFTER_ACTIVITY, NAV } from "./nav";

describe("NAV", () => {
  it("keeps the main destinations focused on the market, collections and protocol", () => {
    expect(NAV.map(({ href, label }) => ({ href, label }))).toEqual([
      { href: "/", label: "Market" },
      { href: "/collections", label: "Collections" },
      { href: "/protocol", label: "Protocol" },
    ]);
  });

  it("keeps Protocol out of the desktop header bar", () => {
    expect(HEADER_NAV.map(({ href }) => href)).toEqual(["/", "/collections"]);
  });

  it("puts Protocol after Fee benefits, last in the menu and the footer", () => {
    expect(MENU_NAV_AFTER_ACTIVITY.map(({ label }) => label)).toEqual(["Favorites", "Fee benefits", "Protocol"]);
    expect(FOOTER_NAV.map(({ label }) => label)).toEqual(["Market", "Collections", "Favorites", "Fee benefits", "Protocol"]);
  });
});
