import { describe, expect, it } from "vitest";
import { NAV } from "./nav";

describe("NAV", () => {
  it("includes the market, collections and existing Activity redemption entry point", () => {
    expect(NAV.map(({ href, label }) => ({ href, label }))).toEqual([
      { href: "/", label: "Market" },
      { href: "/collections", label: "Collections" },
      { href: "/market/activity-redemption", label: "Redemptions" },
    ]);
  });
});
