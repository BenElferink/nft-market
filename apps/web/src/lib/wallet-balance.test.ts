import { afterEach, describe, expect, it, vi } from "vitest";
import { legacyFeePolicy } from "@aggro/tx";
import * as approved from "@aggro/tx/approved-release";
import { nftUnitsFromBalance, sessionHoldsPolicy, sessionHoldsUnit } from "./wallet-balance";

function byteKey(hex: string): string {
  return (hex.match(/.{2}/g) ?? []).map((pair) => String(Number.parseInt(pair, 16))).join(",");
}

afterEach(() => vi.restoreAllMocks());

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

  it("keeps protocol assets in the original balance while excluding them from NFT selectors", () => {
    const key = "ab".repeat(28), receipt = legacyFeePolicy(key), receiptUnit = receipt + "01".repeat(32);
    vi.spyOn(approved, "approvedFeeAuthorizationKeys").mockReturnValue([key]);
    const balance = [5_000_000, { [byteKey(receipt)]: { [byteKey("01".repeat(32))]: 1 }, [byteKey(policy)]: { [byteKey(name)]: 1 } }];
    const original = structuredClone(balance);
    const units = nftUnitsFromBalance(balance);
    expect([...units]).toEqual([policy + name]);
    expect(balance).toEqual(original);
    expect(sessionHoldsUnit(new Set([receiptUnit]), receiptUnit)).toBe(false);
    expect(sessionHoldsPolicy(new Set([receiptUnit]), receipt)).toBe(false);
  });
});
