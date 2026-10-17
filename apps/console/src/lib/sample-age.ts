import { STALE_SAMPLE_MS } from "@/lib/types";

export function sampleAgeMs(sampledAt: string | null, now: number): number | null {
  if (!sampledAt) return null;
  const parsed = Date.parse(sampledAt);
  if (Number.isNaN(parsed)) return null;
  return now - parsed;
}

export function isStaleSample(sampledAt: string | null, now: number): boolean {
  const age = sampleAgeMs(sampledAt, now);
  return age != null && age > STALE_SAMPLE_MS;
}
