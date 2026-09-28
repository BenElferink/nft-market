const MINUTE = 60_000;
const HOUR = 60 * MINUTE;
const DAY = 24 * HOUR;

export function formatAgo(at: number, now = Date.now()): string {
  const delta = Math.max(MINUTE, now - at);
  const mins = Math.round(delta / MINUTE);
  if (mins < 60) return `${mins}m ago`;
  const hours = Math.round(delta / HOUR);
  if (hours < 48) return `${hours}h ago`;
  const days = Math.round(delta / DAY);
  if (days < 60) return `${days}d ago`;
  const months = Math.max(1, Math.round(days / 30));
  if (months < 24) return `${months}mo ago`;
  const years = Math.max(1, Math.round(days / 365));
  return `${years}y ago`;
}
