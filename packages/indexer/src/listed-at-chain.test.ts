import { describe, expect, it } from "vitest";
import { listedAtForListing, utxoKey } from "./listed-at-chain.ts";

describe("listed-at-chain", () => {
  it("maps a listing utxo to a kupo slot timestamp", () => {
    const index = new Map([
      [utxoKey("abc", 0), "2024-01-01T00:00:00.000Z"],
    ]);
    expect(
      listedAtForListing({ utxo: { txHash: "abc", index: 0 } }, index),
    ).toBe("2024-01-01T00:00:00.000Z");
    expect(
      listedAtForListing({ utxo: { txHash: "abc", index: 1 } }, index),
    ).toBeUndefined();
  });
});
