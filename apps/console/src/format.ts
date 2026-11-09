export type RecordData = Record<string, unknown>;
export function record(value: unknown): RecordData {
  return value !== null && typeof value === "object" && !Array.isArray(value)
    ? (value as RecordData)
    : {};
}
export function rows(value: unknown): RecordData[] {
  return Array.isArray(value) ? value.map(record) : [];
}
export function numeric(value: unknown): number | null {
  return typeof value === "number" && Number.isFinite(value) ? value : null;
}
export function label(value: string): string {
  return value
    .replace(/([a-z\d])([A-Z])/g, "$1 $2")
    .replaceAll("_", " ")
    .replace(/^./, (s) => s.toUpperCase());
}
export function format(value: unknown, key = ""): string {
  if (value === null || value === undefined || value === "") return "Unknown";
  if (typeof value === "boolean") return value ? "Yes" : "No";
  if (typeof value === "number") {
    if (!Number.isFinite(value)) return "Unknown";
    if (/bytes$/i.test(key)) {
      const units = ["B", "KiB", "MiB", "GiB", "TiB"];
      const exponent =
        value > 0
          ? Math.min(4, Math.floor(Math.log(value) / Math.log(1024)))
          : 0;
      return `${new Intl.NumberFormat(undefined, { maximumFractionDigits: 2 }).format(value / 1024 ** exponent)} ${units[exponent]}`;
    }
    if (/cores$/i.test(key))
      return `${new Intl.NumberFormat(undefined, { maximumFractionDigits: 3 }).format(value)} cores`;
    return new Intl.NumberFormat(undefined, {
      maximumFractionDigits: 2,
    }).format(value);
  }
  if (typeof value === "string") return value;
  if (Array.isArray(value))
    return value.length ? `${value.length} records` : "No records";
  return "Details available";
}
export function time(value: unknown) {
  if (
    typeof value !== "string" ||
    !Number.isFinite(Date.parse(value)) ||
    Date.parse(value) < 0
  )
    return "Never";
  return new Date(value).toLocaleString();
}
export function age(value: unknown) {
  if (
    typeof value !== "string" ||
    !Number.isFinite(Date.parse(value)) ||
    Date.parse(value) < 0
  )
    return "No sample";
  const seconds = Math.max(
    0,
    Math.floor((Date.now() - Date.parse(value)) / 1000),
  );
  return seconds < 60
    ? `${seconds}s ago`
    : seconds < 3600
      ? `${Math.floor(seconds / 60)}m ago`
      : `${Math.floor(seconds / 3600)}h ago`;
}
export function recent(value: unknown, maxAge: number): boolean {
  if (typeof value !== "string") return false;
  const elapsed = Date.now() - Date.parse(value);
  return Number.isFinite(elapsed) && elapsed >= -5_000 && elapsed <= maxAge;
}
export function identifier(row: RecordData) {
  return String(
    row.entity_key ??
      row.policy_id ??
      row.address ??
      row.id ??
      row.name ??
      row.policyId ??
      row.policy ??
      row.entity ??
      row.pipeline ??
      row.queue ??
      "",
  );
}
