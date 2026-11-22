import { aggroServiceFee, loyaltyTier } from "@aggro/tx";

export type GuestFeeTier = { tier: number; minimumConfirmedCount: number; singleLovelace: bigint; batchLovelace: bigint };

const SCAN_LIMIT = 100_000;

/** Loyalty ladder before holder discounts, derived from the shared fee functions so it cannot drift. */
export function guestFeeTiers(): GuestFeeTier[] {
  const top = loyaltyTier(Number.MAX_SAFE_INTEGER);
  const firstCount: number[] = [];
  for (let confirmed = 0; firstCount.length <= top; confirmed++) {
    if (confirmed > SCAN_LIMIT) throw new Error(`Loyalty tier ${firstCount.length} starts beyond ${SCAN_LIMIT} confirmed transactions.`);
    if (loyaltyTier(confirmed) === firstCount.length) firstCount.push(confirmed);
  }
  return firstCount.map((minimumConfirmedCount, tier) => ({
    tier,
    minimumConfirmedCount,
    singleLovelace: aggroServiceFee(1, minimumConfirmedCount),
    batchLovelace: aggroServiceFee(2, minimumConfirmedCount),
  }));
}
