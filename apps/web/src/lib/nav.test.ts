import { describe, expect, it } from "vitest";
import { NAV } from "./nav";

describe("NAV", () => {
  it("keeps the main destinations focused on the market, collections and protocol", () => {
    expect(NAV.map(({ href, label }) => ({ href, label }))).toEqual([
      { href: "/", label: "Market" },
      { href: "/collections", label: "Collections" },
      { href: "/protocol", label: "Protocol" },
    ]);
  });
});
