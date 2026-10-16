import { DEFAULT_IPFS_GATEWAYS, ipfsGatewayUrl, parseIpfsReference } from "@aggro/types";

const failedUntil = new Map<string, number>();
const COOLDOWN_MS = 60_000;

function originOf(src: string): string {
  try { return new URL(src).origin; } catch { return ""; }
}

/** Stable routing keeps repeated views of the same content on the same cache. */
export function mediaGatewayCandidates(src: string, gateways: readonly string[] = DEFAULT_IPFS_GATEWAYS, respectCooldown = true): string[] {
  const reference = parseIpfsReference(src, gateways);
  if (!reference) return [];
  const urls: string[] = [];
  const origins = new Set<string>();
  for (const gateway of gateways.length ? gateways : DEFAULT_IPFS_GATEWAYS) {
    try {
      const base = new URL(gateway);
      if (base.protocol !== "https:" || base.username || base.password || base.search || base.hash) continue;
      if (origins.has(base.origin)) continue;
      const url = ipfsGatewayUrl(reference, gateway);
      origins.add(base.origin);
      urls.push(url);
    } catch { /* Invalid configuration cannot become a browser request. */ }
  }
  if (!urls.length) return [];
  let hash = 2166136261;
  for (const char of `${reference.cid}/${reference.path}`) hash = Math.imul(hash ^ char.charCodeAt(0), 16777619) >>> 0;
  const offset = hash % urls.length;
  const rotated = [...urls.slice(offset), ...urls.slice(0, offset)];
  if (!respectCooldown) return rotated;
  const now = Date.now();
  const healthy = rotated.filter((url) => (failedUntil.get(originOf(url)) ?? 0) <= now);
  // Wait for healthy capacity instead of filling spare slots with failed origins.
  // When all providers failed, bounded user recovery can still try a source.
  return healthy.length ? healthy : rotated;
}

export function markMediaGatewayFailure(src: string): void {
  const origin = originOf(src);
  if (origin) failedUntil.set(origin, Date.now() + COOLDOWN_MS);
}

type Job = { origin: string; source: string; candidates?: () => string[]; limit: number; start: (release: () => void, source: string) => void; active: boolean; cancelled: boolean };

/** Shared across media wells. The single SSR priority image starts before hydration. */
export class MediaRequestScheduler {
  private active = 0;
  private origins = new Map<string, number>();
  private queue: Job[] = [];

  schedule(src: string, providers: number, start: Job["start"], candidates?: () => string[]): () => void {
    const job: Job = { origin: originOf(src), source: src, candidates, limit: providers > 1 ? 3 : 6, start, active: false, cancelled: false };
    this.queue.push(job);
    this.pump();
    return () => this.release(job);
  }

  /** Count the hero that the browser may already be loading from the SSR HTML. */
  observe(src: string): () => void {
    const job: Job = { origin: originOf(src), source: src, limit: 6, start: () => {}, active: true, cancelled: false };
    this.active++;
    this.origins.set(job.origin, (this.origins.get(job.origin) ?? 0) + 1);
    return () => this.release(job);
  }

  private release(job: Job): void {
    if (job.cancelled) return;
    job.cancelled = true;
    if (job.active) {
      this.active--;
      const remaining = (this.origins.get(job.origin) ?? 1) - 1;
      if (remaining) this.origins.set(job.origin, remaining);
      else this.origins.delete(job.origin);
    }
    this.queue = this.queue.filter((item) => item !== job);
    this.pump();
  }

  private pump(): void {
    for (const job of [...this.queue]) {
      if (this.active >= 6) break;
      if (job.cancelled || job.active) continue;
      if (job.candidates) {
        const candidates = job.candidates();
        if (!candidates.length) {
          this.queue = this.queue.filter(item => item !== job);
          job.cancelled = true;
          job.start(() => {}, "");
          continue;
        }
        const candidate = candidates.find(source => (this.origins.get(originOf(source)) ?? 0) < job.limit);
        if (!candidate) continue;
        job.source = candidate;
        job.origin = originOf(candidate);
      }
      if ((this.origins.get(job.origin) ?? 0) >= job.limit) continue;
      job.active = true;
      this.active++;
      this.origins.set(job.origin, (this.origins.get(job.origin) ?? 0) + 1);
      this.queue = this.queue.filter((item) => item !== job);
      job.start(() => this.release(job), job.source);
    }
  }
}

export const mediaRequestScheduler = new MediaRequestScheduler();
