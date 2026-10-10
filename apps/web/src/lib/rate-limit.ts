type Bucket = { count: number; resetAt: number };

const buckets = new Map<string, Bucket>();

export function requestClientKey(request: Request): string {
  const forwarded = request.headers
    .get("x-forwarded-for")
    ?.split(",")
    .map((part) => part.trim())
    .filter(Boolean);
  return forwarded?.at(-1) || request.headers.get("x-real-ip")?.trim() || "local";
}

/** In-process limit. Each instance counts on its own. */
export function allowRequest(key: string, limit = 60, windowMs = 60_000): boolean {
  const now = Date.now();
  if (buckets.size > 5_000) {
    for (const [id, bucket] of buckets) {
      if (bucket.resetAt <= now) buckets.delete(id);
    }
  }
  const current = buckets.get(key);
  if (!current || current.resetAt <= now) {
    buckets.set(key, { count: 1, resetAt: now + windowMs });
    return true;
  }
  if (current.count >= limit) return false;
  current.count += 1;
  return true;
}
