import { aggroServiceFee, loyaltyTier } from "@aggro/tx";
import { expect, it } from "vitest";
import { guestFeeTiers } from "./guest-fee-tiers";

it("lists every loyalty tier with fees from aggroServiceFee", () => {
  const tiers = guestFeeTiers();
  expect(tiers.map(t => t.tier)).toEqual(Array.from({ length: loyaltyTier(Number.MAX_SAFE_INTEGER) + 1 }, (_, i) => i));
  expect(tiers.map(t => t.minimumConfirmedCount)).toEqual([0, 100, 200, 300]);
  expect(tiers.map(t => Number(t.singleLovelace) / 1e6)).toEqual([5, 4, 3, 2]);
  expect(tiers.map(t => Number(t.batchLovelace) / 1e6)).toEqual([25, 20, 15, 10]);
});

it("maps every confirmed count, including the extremes, to its row's fee", () => {
  const tiers = guestFeeTiers();
  for (const confirmed of [...Array.from({ length: 450 }, (_, i) => i), Number.MAX_SAFE_INTEGER]) {
    const row = tiers[loyaltyTier(confirmed)]!;
    expect(row.minimumConfirmedCount).toBeLessThanOrEqual(confirmed);
    expect(aggroServiceFee(1, confirmed)).toBe(row.singleLovelace);
    expect(aggroServiceFee(2, confirmed)).toBe(row.batchLovelace);
  }
});
