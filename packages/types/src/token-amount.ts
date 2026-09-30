/** Cardano native-token amount formatting (chain integer ↔ human display). */

export function tokenDecimalsOrDefault(decimals?: number | null): number {
  if (decimals == null || !Number.isFinite(decimals) || decimals < 0) return 0;
  return Math.floor(decimals);
}

export function formatTokenAmount(chainQty: bigint | string, decimals: number): string {
  const dec = tokenDecimalsOrDefault(decimals);
  const raw = typeof chainQty === "string" ? BigInt(chainQty) : chainQty;
  const sign = raw < 0n ? "-" : "";
  const n = raw < 0n ? -raw : raw;
  if (dec === 0) return `${sign}${n.toString()}`;
  const base = 10n ** BigInt(dec);
  const whole = n / base;
  const frac = n % base;
  if (frac === 0n) return `${sign}${whole}`;
  const padded = frac.toString().padStart(dec, "0").replace(/0+$/, "");
  return `${sign}${whole}.${padded}`;
}

export function parseTokenAmount(human: string, decimals: number): string {
  const dec = tokenDecimalsOrDefault(decimals);
  const trimmed = human.trim();
  if (!trimmed) return "0";
  const sign = trimmed.startsWith("-") ? "-" : "";
  const unsigned = sign ? trimmed.slice(1) : trimmed;
  const [wholePart, fracPart = ""] = unsigned.split(".");
  const whole = BigInt(wholePart || "0");
  const fracPadded = (fracPart + "0".repeat(dec)).slice(0, dec);
  const frac = BigInt(fracPadded || "0");
  const base = 10n ** BigInt(dec);
  const result = whole * base + frac;
  return sign ? `-${result}` : result.toString();
}
