import { aggroServiceFee, loyaltyTier } from "@aggro/tx";

export type GuestFeeTier = { tier: number; minimumConfirmedCount: number; singleLovelace: bigint; batchLovelace: bigint };

/** Base fee schedule for a wallet-less visitor, derived from the shared fee functions so it cannot drift. */
export function guestFeeTiers(): GuestFeeTier[] {
  const firstCount = new Map<number, number>();
  for (let confirmed = 0; firstCount.size < 4 || loyaltyTier(confirmed) === 3 && !firstCount.has(3); confirmed++) {
    const tier = loyaltyTier(confirmed);
    if (!firstCount.has(tier)) firstCount.set(tier, confirmed);
    if (confirmed > 10_000) break;
  }
  return [...firstCount].sort(([a], [b]) => a - b).map(([tier, minimumConfirmedCount]) => ({
    tier,
    minimumConfirmedCount,
    singleLovelace: aggroServiceFee(1, minimumConfirmedCount),
    batchLovelace: aggroServiceFee(2, minimumConfirmedCount),
  }));
}
