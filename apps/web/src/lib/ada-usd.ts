export function asUsdPerAda(value: unknown): number | null {
  const n = typeof value === "number" ? value : typeof value === "string" ? Number.parseFloat(value) : NaN;
  if (!Number.isFinite(n) || n <= 0 || n > 1_000) return null;
  return n;
}

export function readCoingeckoAdaUsd(json: unknown): number | null {
  if (!json || typeof json !== "object") return null;
  return asUsdPerAda((json as { cardano?: { usd?: unknown } }).cardano?.usd);
}

export function readCoinbaseAdaUsd(json: unknown): number | null {
  if (!json || typeof json !== "object") return null;
  return asUsdPerAda((json as { data?: { amount?: unknown } }).data?.amount);
}

const COINGECKO = "https://api.coingecko.com/api/v3/simple/price?ids=cardano&vs_currencies=usd";
const COINBASE = "https://api.coinbase.com/v2/prices/ADA-USD/spot";

async function getJson(url: string): Promise<unknown> {
  const res = await fetch(url, {
    headers: { Accept: "application/json", "User-Agent": "Aggro/1.0" },
    next: { revalidate: 120 },
    signal: AbortSignal.timeout(4_000),
  });
  if (!res.ok) return null;
  return res.json();
}

export async function fetchAdaUsdRate(): Promise<number | null> {
  const fromEnv = asUsdPerAda(process.env.ADA_USD_RATE ?? process.env.NEXT_PUBLIC_ADA_USD_RATE);
  if (fromEnv) return fromEnv;
  try {
    const gecko = readCoingeckoAdaUsd(await getJson(COINGECKO));
    if (gecko) return gecko;
  } catch {
    /* try Coinbase */
  }
  try {
    return readCoinbaseAdaUsd(await getJson(COINBASE));
  } catch {
    return null;
  }
}
