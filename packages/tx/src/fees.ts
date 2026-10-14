import {
  BULK_TX_ASSET_CAP,
  BULK_TX_SERVICE_FEE,
  TX_SERVICE_FEE,
  SERVICE_ADDRESS,
  chainCurrencySymbol,
  type ChainId,
} from "@aggro/types";

export {
  TX_SERVICE_FEE,
  BULK_TX_SERVICE_FEE,
  BULK_TX_ASSET_CAP,
  SERVICE_ADDRESS,
};

/** Bulk policy minimum, with at least 2 ADA for each spent Aggro script. */
export function aggroServiceFee(assetCount: number): bigint {
  const policy = assetCount > 1 ? BULK_TX_SERVICE_FEE : TX_SERVICE_FEE;
  const perScript = BigInt(assetCount) * TX_SERVICE_FEE;
  return policy > perScript ? policy : perScript;
}

/** Extra the buyer pays on a sale: the Aggro service fee for this tx size. */
export function saleBuyerExtra(assetCount = 1): bigint {
  return aggroServiceFee(assetCount);
}

/** 0–10000 bps. Missing, blank, or unreadable values mean no royalty. */
export function parseRoyaltyBps(input: unknown): bigint {
  if (input == null || input === "") return 0n;
  if (typeof input === "bigint") {
    if (input < 0n || input > 10_000n) {
      throw new Error("royalty bps must be 0–10000");
    }
    return input;
  }
  const n = typeof input === "number" ? input : Number(input);
  if (!Number.isFinite(n)) return 0n;
  const bps = BigInt(Math.floor(n));
  if (bps < 0n || bps > 10_000n) {
    throw new Error("royalty bps must be 0–10000");
  }
  return bps;
}

export function royaltyAmount(
  priceLovelace: bigint,
  royaltyBps: bigint | number | null | undefined = 0n,
): bigint {
  const bps = parseRoyaltyBps(royaltyBps);
  return (priceLovelace * bps) / 10_000n;
}

export type FeeLine = {
  label: string;
  lovelace: string;
};

/** Preview a signed Aggro transaction: network fee is wallet-estimated separately. */
export function feeBreakdown(opts: {
  networkFeeLovelace?: bigint;
  aggroService: boolean;
  serviceLovelace?: bigint;
  royaltyLovelace?: bigint;
}): FeeLine[] {
  const lines: FeeLine[] = [];
  if (opts.networkFeeLovelace !== undefined) {
    lines.push({
      label: "Network",
      lovelace: opts.networkFeeLovelace.toString(),
    });
  }
  if (opts.aggroService) {
    lines.push({
      label: "Aggro service fee",
      lovelace: (opts.serviceLovelace ?? TX_SERVICE_FEE).toString(),
    });
  }
  if (opts.royaltyLovelace && opts.royaltyLovelace > 0n) {
    lines.push({
      label: "Collection royalties",
      lovelace: opts.royaltyLovelace.toString(),
    });
  }
  return lines;
}

export function sellerProceeds(
  priceLovelace: bigint,
  royaltyBps: bigint | number | null | undefined = 0n,
): bigint {
  const royalty = royaltyAmount(priceLovelace, royaltyBps);
  const proceeds = priceLovelace - royalty;
  if (proceeds <= 0n) throw new Error("fees exceed price");
  return proceeds;
}

function trimFloat(n: number): string {
  if (!Number.isFinite(n)) return "0";
  const rounded = Math.round(n * 100) / 100;
  if (Number.isInteger(rounded)) return String(rounded);
  return rounded.toFixed(2).replace(/0+$/, "");
}

/** Short display for prices, volume, and counts: 2300 → 2.3k, 1150000 → 1.15m. */
export function compactNumber(n: number): string {
  if (!Number.isFinite(n)) return "0";
  const sign = n < 0 ? "-" : "";
  const abs = Math.abs(n);
  if (abs < 1_000) {
    if (Number.isInteger(n)) return String(n);
    return sign + trimFloat(abs);
  }
  if (abs >= 1_000_000_000_000) return `${sign}${trimFloat(abs / 1_000_000_000_000)}t`;
  if (abs >= 1_000_000_000) return `${sign}${trimFloat(abs / 1_000_000_000)}b`;
  if (abs >= 1_000_000) return `${sign}${trimFloat(abs / 1_000_000)}m`;
  return `${sign}${trimFloat(abs / 1_000)}k`;
}

export function formatAda(lovelace: bigint | string, chain?: ChainId): string {
  const raw = typeof lovelace === "string" ? BigInt(lovelace) : lovelace;
  const sign = raw < 0n ? "-" : "";
  const n = raw < 0n ? -raw : raw;
  const symbol = chainCurrencySymbol(chain);
  const ada = Number(n) / 1_000_000;
  if (ada >= 1_000) return `${sign}${symbol}${compactNumber(ada)}`;
  const whole = n / 1_000_000n;
  const frac = n % 1_000_000n;
  if (frac === 0n) return `${sign}${symbol}${whole}`;
  const padded = frac.toString().padStart(6, "0").replace(/0+$/, "");
  return `${sign}${symbol}${whole}.${padded}`;
}

export function usdFromLovelace(lovelace: bigint | string, usdPerAda: number): number | null {
  if (!Number.isFinite(usdPerAda) || usdPerAda <= 0) return null;
  let raw: bigint;
  try {
    raw = typeof lovelace === "string" ? BigInt(lovelace) : lovelace;
  } catch {
    return null;
  }
  if (raw <= 0n) return null;
  const usd = (Number(raw) / 1_000_000) * usdPerAda;
  if (!Number.isFinite(usd) || usd <= 0) return null;
  return usd;
}

export function formatUsd(amount: number): string {
  if (!Number.isFinite(amount) || amount < 0) return "$0.00";
  if (amount > 0 && amount < 0.01) return "<$0.01";
  if (amount >= 1_000) return `$${compactNumber(amount)}`;
  return `$${(Math.round(amount * 100) / 100).toFixed(2)}`;
}

export function formatUsdHint(lovelace: bigint | string, usdPerAda: number): string | null {
  const usd = usdFromLovelace(lovelace, usdPerAda);
  if (usd == null) return null;
  return `(${formatUsd(usd)})`;
}
