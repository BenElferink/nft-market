import { describe, expect, it } from "vitest";
import { HEADER_NAV, NAV } from "./nav";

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
});
