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

/** Shared loyalty ladder: one tier per 100 confirmed transactions, capped at tier 3. */
export function loyaltyTier(confirmedCount: number): number {
  if (!Number.isSafeInteger(confirmedCount) || confirmedCount < 0) throw new Error("Confirmed transaction count must be a nonnegative safe integer.");
  return Math.min(3, Math.floor(confirmedCount / 100));
}

/** One asset uses 5/4/3/2 ADA; a batch of 2–10 uses 25/20/15/10 ADA. */
export function aggroServiceFee(assetCount: number, confirmedCount = 0, holderCategoryCount = 0): bigint {
  if (!Number.isSafeInteger(assetCount) || assetCount < 1 || assetCount > BULK_TX_ASSET_CAP) throw new Error(`Service fee needs 1–${BULK_TX_ASSET_CAP} assets.`);
  if (!Number.isSafeInteger(holderCategoryCount) || holderCategoryCount < 0 || holderCategoryCount > 2) throw new Error("Holder category count must be 0–2.");
  const tier = loyaltyTier(confirmedCount);
  const base = assetCount === 1 ? TX_SERVICE_FEE - BigInt(tier) * 1_000_000n : BULK_TX_SERVICE_FEE - BigInt(tier) * 5_000_000n;
  const discount = BigInt(holderCategoryCount) * (assetCount === 1 ? 1_000_000n : 5_000_000n);
  return base > discount ? base - discount : 0n;
}

/** Server-issued snapshot. Browser checks are defensive; Go verifies its authoritative stored quote. */
export type HolderEvidence = { categoryId: string; policyId: string; unit: string; outRef: { txHash: string; index: number }; holderPaymentKey: string; holderAddress: string };

export type FeeQuote = {
  id: string; programId: string; network: string; releaseId: string; changeAddress: string;
  action: string; assetCount: number; confirmedCount: number; tier: number;
  baseServiceLovelace?: string; holderDiscountLovelace?: string; holderCategories?: string[]; holderEvidence?: HolderEvidence[]; benefitsConfigVersion?: string; verificationPoint?: { slot: string; hash: string } | null; feeAuthorizationKeyHash?: string;
  serviceLovelace: string; expiresAt: string; expiresAtSlot: string; identityVerified: boolean;
};

export function feeQuoteServiceFee(quote: FeeQuote, expected: { assetCount: number; network?: string; releaseId?: string; changeAddress?: string; action?: string }): bigint {
  if (!quote || typeof quote !== "object" || ["id", "programId", "network", "releaseId", "changeAddress", "action", "serviceLovelace", "expiresAt", "expiresAtSlot"].some(key => typeof quote[key as keyof FeeQuote] !== "string" || !String(quote[key as keyof FeeQuote]).trim()) || !["mainnet", "preprod", "preview"].includes(quote.network) || typeof quote.identityVerified !== "boolean") throw new Error("Invalid fee quote.");
  const categories = quote.holderCategories ?? [];
  if (!Array.isArray(categories) || categories.length > 2 || new Set(categories).size !== categories.length || categories.some(category => typeof category !== "string" || !category)) throw new Error("Invalid holder categories.");
  const baseAmount = aggroServiceFee(expected.assetCount, quote.confirmedCount);
  const expectedAmount = aggroServiceFee(expected.assetCount, quote.confirmedCount, categories.length);
  if (categories.length > 0 || quote.baseServiceLovelace !== undefined) {
    if (quote.baseServiceLovelace !== baseAmount.toString() || quote.holderDiscountLovelace !== (baseAmount - expectedAmount).toString() || !quote.benefitsConfigVersion || (categories.length > 0 && !quote.identityVerified) || !Array.isArray(quote.holderEvidence) || quote.holderEvidence.length < categories.length || quote.holderEvidence.length > 4 || categories.some(category => !quote.holderEvidence!.some(evidence => evidence.categoryId === category))) throw new Error("Invalid holder fee quote breakdown.");
    for (const evidence of quote.holderEvidence) if (!categories.includes(evidence.categoryId) || !/^[a-f0-9]{56}$/.test(evidence.policyId) || !/^[a-f0-9]{56,120}$/.test(evidence.unit) || !evidence.unit.startsWith(evidence.policyId) || !/^[a-f0-9]{56}$/.test(evidence.holderPaymentKey) || !/^[a-f0-9]{64}$/.test(evidence.outRef.txHash) || !Number.isSafeInteger(evidence.outRef.index) || evidence.outRef.index < 0 || evidence.outRef.index > 65535 || !evidence.holderAddress) throw new Error("Invalid holder evidence.");
  }
  if ((categories.length > 0 || expectedAmount < 2_000_000n) && !/^[a-f0-9]{56}$/.test(quote.feeAuthorizationKeyHash ?? "")) throw new Error("Discounted fee requires the release authorization key.");
  if (quote.assetCount !== expected.assetCount || quote.tier !== loyaltyTier(quote.confirmedCount) || !/^[0-9]+$/.test(quote.serviceLovelace) || BigInt(quote.serviceLovelace) !== expectedAmount || !/^[0-9]+$/.test(quote.expiresAtSlot) || BigInt(quote.expiresAtSlot) <= 0n || !Number.isFinite(Date.parse(quote.expiresAt)) || Date.parse(quote.expiresAt) <= Date.now()) throw new Error("Invalid or expired fee quote.");
  if (!quote.identityVerified && quote.confirmedCount !== 0) throw new Error("Unverified identity cannot receive a loyalty discount.");
  for (const key of ["network", "releaseId", "changeAddress", "action"] as const) if (expected[key] !== undefined && quote[key] !== expected[key]) throw new Error(`Fee quote ${key} differs from this transaction.`);
  return expectedAmount;
}

/** Trade fees count source orders; migration fees count explicitly created asks. */
export function feeOperationAssetCount(build: { action: string; items?: readonly unknown[]; listings?: readonly unknown[] } | undefined, fallback = 1): number {
  if (!build) return fallback;
  if (build.action === "list" || build.action === "migrate" && build.items?.length) return build.items?.length ?? 0;
  if (build.action === "buy" || build.action === "unlist") return build.listings?.length ?? 0;
  return 1;
}

/** Replace the confirmation's service line with the validated server snapshot. */
export function applyFeeQuote<T extends { payouts: Array<{ label?: string; lovelace: string }>; notes: string[] }>(intent: T, quote: FeeQuote): T & { feeQuote: FeeQuote } {
  const build = (intent as T & { build?: { action: string; items?: unknown[]; listings?: unknown[] } }).build;
  const assetCount = feeOperationAssetCount(build,quote.assetCount);
  const fee = feeQuoteServiceFee(quote, { assetCount: assetCount ?? quote.assetCount, action: build?.action });
  const rows = intent.payouts.filter(row => row.label === "Aggro service fee");
  if (rows.length !== 1) throw new Error("Transaction needs exactly one service fee line before applying a quote.");
  return { ...intent, feeQuote: quote, payouts: intent.payouts.map(row => row.label === "Aggro service fee" ? { ...row, lovelace: fee.toString() } : row), notes: intent.notes };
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
