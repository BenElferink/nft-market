import { describe, expect, it } from "vitest";
import { nftUnitsFromBalance, sessionHoldsPolicy, sessionHoldsUnit } from "./wallet-balance";

function byteKey(hex: string): string {
  return (hex.match(/.{2}/g) ?? []).map((pair) => String(Number.parseInt(pair, 16))).join(",");
}

describe("nftUnitsFromBalance", () => {
  const policy = "ab".repeat(28);
  const name = "01";

  it("keeps quantity-1 assets and skips tokens", () => {
    const units = nftUnitsFromBalance([
      5_000_000,
      {
        [byteKey(policy)]: {
          [byteKey(name)]: 1,
          [byteKey("02")]: 4,
        },
      },
    ]);
    expect(sessionHoldsUnit(units, `${policy}${name}`)).toBe(true);
    expect(sessionHoldsUnit(units, `${policy}02`)).toBe(false);
    expect(sessionHoldsPolicy(units, policy)).toBe(true);
    expect(sessionHoldsPolicy(units, "c".repeat(56))).toBe(false);
  });

  it("returns an empty set for a lovelace-only balance", () => {
    expect(nftUnitsFromBalance(2_000_000).size).toBe(0);
    expect(nftUnitsFromBalance(null).size).toBe(0);
  });
});
