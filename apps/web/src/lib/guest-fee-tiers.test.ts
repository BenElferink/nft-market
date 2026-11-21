import { aggroServiceFee } from "@aggro/tx";
import { expect, it } from "vitest";
import { guestFeeTiers } from "./guest-fee-tiers";

it("derives every tier from aggroServiceFee", () => {
  const tiers = guestFeeTiers();
  expect(tiers.map(t => t.minimumConfirmedCount)).toEqual([0, 100, 200, 300]);
  for (const t of tiers) {
    expect(t.singleLovelace).toBe(aggroServiceFee(1, t.minimumConfirmedCount));
    expect(t.batchLovelace).toBe(aggroServiceFee(2, t.minimumConfirmedCount));
  }
  expect(tiers.map(t => Number(t.singleLovelace) / 1e6)).toEqual([5, 4, 3, 2]);
  expect(tiers.map(t => Number(t.batchLovelace) / 1e6)).toEqual([25, 20, 15, 10]);
});
