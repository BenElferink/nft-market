const SECOND = 1000;

/** Whole elapsed units, rounded down, so a live label changes exactly when each unit completes. */
export function formatAgo(at: number, now = Date.now()): string {
  const seconds = Math.max(0, Math.floor((now - at) / SECOND));
  if (seconds < 60) return `${seconds}s ago`;
  const mins = Math.floor(seconds / 60);
  if (mins < 60) return `${mins}m ago`;
  const hours = Math.floor(mins / 60);
  if (hours < 48) return `${hours}h ago`;
  const days = Math.floor(hours / 24);
  if (days < 60) return `${days}d ago`;
  const months = Math.floor(days / 30);
  if (months < 24) return `${months}mo ago`;
  // 24 thirty-day months end ten days short of two years; never step back to 1y.
  return `${Math.max(2, Math.floor(days / 365))}y ago`;
}
