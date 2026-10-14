import { describe, expect, it } from "vitest";
import { Data } from "@evolution-sdk/evolution";
import { marketDatumFromData } from "./market-datum.ts";
const leg = (amount: bigint) => new Data.Constr({ index: 0n, fields: [amount] });
describe("unpinned payout datum refusal", () => {
  it("retains one unambiguous amount", () => { expect(marketDatumFromData(leg(2_000_000n)).price).toBe("2000000"); });
  it("never drops a second payout even when it is below one ADA", () => {
    for (const second of [2_000_000n, 999_999n, 1n]) expect(() => marketDatumFromData([leg(10_000_000n), leg(second)])).toThrow("pinned decoder");
  });
  it("refuses multiple positive fields and an undersized or oversized amount", () => {
    for (const fields of [[2_000_000n, 1n], [999_999n], [100_000_000_000_001n]]) expect(() => marketDatumFromData(new Data.Constr({ index: 0n, fields }))).toThrow("pinned decoder");
  });
});
