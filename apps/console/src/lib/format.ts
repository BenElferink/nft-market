const UNITS = ["B", "KiB", "MiB", "GiB", "TiB"] as const;

export function formatBytes(value: number | null): string {
  if (value == null) return "Unknown";
  let amount = value;
  let unit = 0;
  while (Math.abs(amount) >= 1024 && unit < UNITS.length - 1) {
    amount /= 1024;
    unit += 1;
  }
  const digits = unit === 0 ? 0 : Math.abs(amount) >= 100 ? 0 : Math.abs(amount) >= 10 ? 1 : 2;
  const rendered = digits === 0 ? amount.toFixed(0) : amount.toFixed(digits).replace(/0+$/, "").replace(/\.$/, "");
  return `${rendered} ${UNITS[unit]}`;
}

export function formatCpu(millis: number | null): string {
  if (millis == null) return "Unknown";
  if (Math.abs(millis) >= 1000) return `${(millis / 1000).toFixed(2)} cores`;
  return `${Math.round(millis)} m`;
}

export function formatCount(value: number | null): string {
  if (value == null) return "Unknown";
  return new Intl.NumberFormat("en-US").format(value);
}

export function formatPercent(fraction: number | null): string {
  if (fraction == null) return "Unknown";
  return `${Math.round(fraction * 100)}%`;
}

export function formatTime(value: string | null): string {
  if (!value) return "Unknown";
  const parsed = Date.parse(value);
  if (Number.isNaN(parsed)) return value;
  return new Intl.DateTimeFormat("en-US", {
    month: "short",
    day: "numeric",
    hour: "2-digit",
    minute: "2-digit",
    second: "2-digit",
  }).format(parsed);
}

export function formatTimestamp(value: number): string {
  return new Intl.DateTimeFormat("en-US", {
    hour: "2-digit",
    minute: "2-digit",
    second: "2-digit",
  }).format(value);
}

export function formatAxisTime(value: string, range: "1h" | "24h" | "7d"): string {
  const parsed = Date.parse(value);
  if (Number.isNaN(parsed)) return "";
  if (range === "7d") {
    return new Intl.DateTimeFormat("en-US", { month: "short", day: "numeric" }).format(parsed);
  }
  return new Intl.DateTimeFormat("en-US", { hour: "2-digit", minute: "2-digit" }).format(parsed);
}

export function dateTimeAttr(value: string | null): string | undefined {
  if (!value) return undefined;
  const parsed = Date.parse(value);
  if (Number.isNaN(parsed)) return undefined;
  return new Date(parsed).toISOString();
}
