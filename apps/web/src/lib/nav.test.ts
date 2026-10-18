import { describe, expect, it } from "vitest";
import { NAV } from "./nav";

describe("NAV", () => {
  it("is only Market and Collections", () => {
    expect(NAV.map(({ href, label }) => ({ href, label }))).toEqual([
      { href: "/", label: "Market" },
      { href: "/collections", label: "Collections" },
    ]);
  });
});
