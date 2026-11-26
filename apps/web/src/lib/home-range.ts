import type { FeedRange, FeedWindows } from "@/components/home-feed-filters";

const ROLLING: readonly FeedRange[] = [1, 7, 30, 90];
const ALL_TIME: FeedRange = 0;

/**
 * The ranking window the home page opens on: 24h, widening through 7d, 30d and 90d to the
 * first with a settled sale (one sale means its collection has volume too), and all time
 * only when no rolling window has any. With nothing recorded at all it stays on 24h.
 */
export function defaultHomeRange(sold: FeedWindows<unknown>, collections: FeedWindows<unknown>): FeedRange {
  const has = (range: FeedRange) => (sold[range]?.length ?? 0) > 0 || (collections[range]?.length ?? 0) > 0;
  return [...ROLLING, ALL_TIME].find(has) ?? 1;
}

const MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];
/** "12 Jan 2022" in UTC, so the server and the browser print the same day. */
export function formatSaleDate(ms: number | null | undefined): string | undefined {
  if (!ms || !Number.isFinite(ms)) return undefined;
  const d = new Date(ms);
  return `${d.getUTCDate()} ${MONTHS[d.getUTCMonth()]} ${d.getUTCFullYear()}`;
}
