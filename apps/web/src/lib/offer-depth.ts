import type { Offer } from "@aggro/types";

export type OfferDepthLevel = {
  priceLovelace: string;
  count: number;
  levelLovelace: string;
  cumulativeLovelace: string;
};

function asAda(lovelace: string): number {
  try {
    return Number(BigInt(lovelace)) / 1_000_000;
  } catch {
    return 0;
  }
}

export function offerMeetsFloor(priceLovelace: string, floorLovelace?: string): boolean {
  if (!floorLovelace) return false;
  try {
    return BigInt(priceLovelace) >= BigInt(floorLovelace);
  } catch {
    return false;
  }
}

/** Bid-side depth: each level is cumulative ADA of collection offers at that price or better. */
export function collectionOfferDepth(offers: readonly Offer[]): OfferDepthLevel[] {
  const buckets = new Map<string, number>();
  for (const offer of offers) {
    if (offer.kind !== "collection" || offer.recoveryOnly || offer.amountAssets?.length || !/^[1-9][0-9]*$/.test(offer.amountLovelace)) continue;
    buckets.set(offer.amountLovelace, (buckets.get(offer.amountLovelace) ?? 0) + 1);
  }
  const prices = [...buckets.keys()].sort((left, right) => {
    const a = BigInt(left);
    const b = BigInt(right);
    if (a === b) return 0;
    return a > b ? -1 : 1;
  });
  let cum = 0n;
  return prices.map((price) => {
    const count = buckets.get(price) ?? 0;
    const level = BigInt(price) * BigInt(count);
    cum += level;
    return {
      priceLovelace: price,
      count,
      levelLovelace: level.toString(),
      cumulativeLovelace: cum.toString(),
    };
  });
}

export function depthPlot(
  levels: readonly OfferDepthLevel[],
  floorLovelace?: string,
): {
  points: { x: number; y: number; level: OfferDepthLevel }[];
  floorX: number | null;
  xMin: number;
  xMax: number;
  yMax: number;
} {
  const prices = levels.map((level) => asAda(level.priceLovelace));
  const floor = floorLovelace ? asAda(floorLovelace) : null;
  const xs = floor != null && Number.isFinite(floor) ? [...prices, floor] : prices;
  const rawMin = xs.length ? Math.min(...xs) : 0;
  const rawMax = xs.length ? Math.max(...xs) : 1;
  const span = rawMax - rawMin || Math.max(rawMax, 1);
  const pad = span * 0.08;
  const xMin = Math.max(0, rawMin - pad);
  const xMax = rawMax + pad;
  const yMax = levels.length
    ? Math.max(...levels.map((level) => asAda(level.cumulativeLovelace)), 1)
    : 1;
  const points = [...levels]
    .sort((left, right) => asAda(left.priceLovelace) - asAda(right.priceLovelace))
    .map((level) => ({
      x: asAda(level.priceLovelace),
      y: asAda(level.cumulativeLovelace),
      level,
    }));
  const floorX = floor != null && Number.isFinite(floor) ? floor : null;
  return { points, floorX, xMin, xMax, yMax };
}
