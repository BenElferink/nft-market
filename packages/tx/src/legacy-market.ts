import { Address, Assets, Data, KeyHash, ScriptHash } from "@evolution-sdk/evolution";
import { authenticateDatum } from "./datum-witness.ts";
import { bytesToHex } from "./hex.ts";
import { classifyJpgOrder, parseJpgDatum, type JpgOrder, type JpgPayment } from "./jpg-market.ts";
import { addressFromPaymentStake } from "./scripts.ts";
import type { NetworkId } from "./network.ts";
import { fliprMarketDatum, parseFliprPurchaseDatum, planFliprBuy, type FliprPurchaseDatum } from "./flipr-purchase.ts";
import { GENESIS_REMAINING_HASHES, genesisRemainingRedeemer, parseGenesisRemainingDatum, planGenesisRemainingBuy } from "./genesis-remaining.ts";

/** Protocol parsing does not enable a catalog action. Every V1 spend must also
 * pass the independent preparation, final-body and deployed-program checks. */
export const LEGACY_MARKET_HASHES = {
  ...GENESIS_REMAINING_HASHES,
  "jpg-legacy-buysell": "4a59ebd93ea53d1bbf7f82232c7b012700a0cf4bb78d879dabb1a20a",
  "jpg-legacy-offers": "a55f409501bf65805bb0dc76f6f9ae90b61e19ed870bc00256813608",
  "genesis-v2": "fe762a90c4e7a3c2810f5b4e2b37f96f049c25a9172044e86f23f44e",
  "genesis-v3": "85a51b82cf24be7053565d6189dbda829f16c9c1ebf1ce506965d54a",
  "cnft-v2": "483788748bd6129043bfc87fba9c0b5bc7e49b892efdc9dd783e3285",
  "cnft-v3-direct": "cb08fd2cf22dc45b23a7ff9c03468d94c93133606ba2abfdc833a76a",
  "flipr-v1": "ac036d365ea5d81f7cfbffc067a7c519041c79e47b68b0b883b7bd11",
  "flipr-v2": "f16f90ccb2795b16c55e59898203b5126c506c729207192c9760e18d",
} as const;
export type LegacyMarketProfile = keyof typeof LEGACY_MARKET_HASHES;
export const LEGACY_JPG_FEE_KEY = "70e60f3b5ea7153e0acc7a803e4401d44b8ed1bae1c7baaad1a62a72";
export type LegacySale = {
  policyId: string; assetName: string; price: bigint;
  /** Genesis v2 has no royalty fields; its internal royalty key is empty. */
  feeKey: string; feeParameter: bigint; royaltyKey: string; royaltyParameter: bigint;
};
export type LegacyMarketDatum = { profile: LegacyMarketProfile; owner: string; sale: LegacySale | null; flipr?: FliprPurchaseDatum };
export type LegacyAsset = { unit: string; quantity: string };
export type LegacyRecoveryInput = {
  profile: LegacyMarketProfile; sourceAddress: string; datumType: "hash";
  datumCbor: string; datumHash: string; inputLovelace: bigint;
  inputAssets: readonly LegacyAsset[]; ownerAddress: string; network: NetworkId;
};
export type LegacyRecoveryPlan = {
  datum: LegacyMarketDatum; refundAddress: string; inputLovelace: bigint;
  inputAssets: LegacyAsset[]; redeemer: Data.Constr; requiresOwnerInput: boolean;
  /** Adapter policy; JPG/Genesis/Flipr owner-cancel programs allow extra signers. */
  requiresSingleSigner: true; requiresSingleScriptInput: true;
  forbidsInlineDatums: true; forbidsReferenceInputs: true; migration: "two-step";
};
export type LegacyBuyPlan = {
  datum: LegacyMarketDatum; nominalPrice: bigint; price: bigint;
  validatorSellerMinimum: bigint; sellerLovelace: bigint; royaltyLovelace: bigint;
  venueFeeLovelace: bigint; depositLovelace: bigint;
  payouts: Array<{ address: string; lovelace: bigint; label: "Seller" | "Collection royalties" | "Venue fee" | "Source escrow returned to owner" }>;
  redeemer: Data.Constr; requiresSingleSigner: true;
  /** A second body required signer is incompatible; extra vkey witnesses are separate. */
  aggroFeeSignerCompatible: false;
  requiresSingleScriptInput: true; forbidsInlineDatums: true; forbidsReferenceInputs: true;
};

const maximum = 0xffffffffffffffffn;
const fields = (value: Data.Data | undefined, index: bigint, length: number) => value instanceof Data.Constr && value.index === index && value.fields.length === length ? value.fields : null;
const hex = (value: Data.Data | undefined, length: number) => value instanceof Uint8Array && value.length === length ? bytesToHex(value) : null;
const name = (value: Data.Data | undefined) => value instanceof Uint8Array && value.length <= 32 ? bytesToHex(value) : null;
const number = (value: Data.Data | undefined, zero = false) => typeof value === "bigint" && value >= (zero ? 0n : 1n) && value <= maximum ? value : null;
const c = (index: bigint) => new Data.Constr({ index, fields: [] });

function valueIsValid(value: Data.Data | undefined): boolean {
  if (!(value instanceof Map) || value.size > 64) return false;
  const policies = new Set<string>();
  for (const [policy, tokens] of value) {
    const p = policy instanceof Uint8Array && (policy.length === 0 || policy.length === 28) ? bytesToHex(policy) : null;
    if (p === null || policies.has(p) || !(tokens instanceof Map) || tokens.size === 0 || tokens.size > 64) return false;
    policies.add(p);
    const names = new Set<string>();
    for (const [assetName, quantity] of tokens) {
      const n = name(assetName);
      if (n === null || names.has(n) || (p === "" && n !== "") || number(quantity, true) === null) return false;
      names.add(n);
    }
  }
  return true;
}
function optionIsValid(value: Data.Data | undefined, inner: (value: Data.Data) => boolean): boolean {
  if (fields(value, 1n, 0)) return true;
  const some = fields(value, 0n, 1);
  return some !== null && inner(some[0]!);
}

/** Exact versioned ABI. Flexible swap settlement is handled separately. */
export function parseLegacyMarketDatum(data: Data.Data, profile: LegacyMarketProfile): LegacyMarketDatum | null {
  if (!Object.hasOwn(LEGACY_MARKET_HASHES, profile)) return null;
  if (profile === "genesis-v1" || profile === "genesis-v4") return parseGenesisRemainingDatum(data, profile);
  if (profile === "jpg-legacy-offers") {
    const parsed = parseJpgDatum(data, "jpg-v2-swap", "mainnet");
    return parsed ? { profile, owner: parsed.owner, sale: null } : null;
  }
  if (profile === "genesis-v2") {
    const f = fields(data, 0n, 6);
    if (!f) return null;
    const policyId = hex(f[0], 28), assetName = name(f[1]), price = number(f[2]), owner = hex(f[3], 28), feeParameter = number(f[4]), feeKey = hex(f[5], 28);
    if (policyId === null || assetName === null || price === null || owner === null || feeParameter === null || feeKey === null) return null;
    return { profile, owner, sale: { policyId, assetName, price, feeKey, feeParameter, royaltyKey: "", royaltyParameter: 0n } };
  }
  if (profile === "flipr-v1" || profile === "flipr-v2") {
    const f = fields(data, 0n, profile === "flipr-v1" ? 6 : 10), owner = f ? hex(f[0], 28) : null;
    const royalty = f ? number(f[5], true) : null;
    if (!f || owner === null || number(f[1]) === null || hex(f[2], 28) === null || name(f[3]) === null || hex(f[4], 28) === null || royalty === null || royalty > 1000n) return null;
    if (profile === "flipr-v2") {
      const paymentPolicy = f[6] instanceof Uint8Array && (f[6].length === 0 || f[6].length === 28) ? bytesToHex(f[6]) : null, paymentName = name(f[7]);
      if (paymentPolicy === null || paymentName === null || (paymentPolicy === "" && paymentName !== "") || hex(f[8], 28) === null || number(f[9], true) === null) return null;
    }
    const purchase = parseFliprPurchaseDatum(data, profile);
    return purchase ? fliprMarketDatum(purchase) : { profile, owner, sale: null };
  }
  if (profile === "jpg-legacy-buysell" || profile === "genesis-v3") {
    const jpg = profile === "jpg-legacy-buysell", f = fields(data, 0n, jpg ? 6 : 8);
    if (!f) return null;
    const owner = hex(f[jpg ? 0 : 3], 28), price = number(f[jpg ? 1 : 2]), policyId = hex(f[jpg ? 2 : 0], 28), assetName = name(f[jpg ? 3 : 1]);
    const feeKey = jpg ? LEGACY_JPG_FEE_KEY : hex(f[5], 28), feeParameter = jpg ? 20n : number(f[4]);
    const royaltyKey = hex(f[jpg ? 4 : 7], 28), royaltyParameter = number(f[jpg ? 5 : 6], true);
    if (owner === null || price === null || policyId === null || assetName === null || feeKey === null || feeParameter === null || royaltyKey === null || royaltyParameter === null || (jpg && royaltyParameter > 1000n)) return null;
    return { profile, owner, sale: { policyId, assetName, price, feeKey, feeParameter, royaltyKey, royaltyParameter } };
  }
  if (profile === "cnft-v2") {
    const f = fields(data, 0n, 4), price = f ? fields(f[2], 0n, 2) : null;
    const owner = f ? hex(f[0], 28) : null, royalty = price ? number(price[1], true) : null;
    if (!f || owner === null || hex(f[1], 28) === null || !price || number(price[0]) === null || royalty === null || royalty > 1000n || !fields(f[3], 1n, 0)) return null;
    return { profile, owner, sale: null };
  }
  const f = fields(data, 0n, 8), owner = f ? hex(f[0], 28) : null;
  if (!f || owner === null || !Array.isArray(f[1]) || f[1].length === 0 || f[1].length > 32) return null;
  for (const payout of f[1]) {
    const p = fields(payout, 0n, 2);
    if (!p || hex(p[0], 28) === null || !valueIsValid(p[1])) return null;
  }
  if (!optionIsValid(f[2], raw => {
    const close = fields(raw, 0n, 3);
    return close !== null && optionIsValid(close[0], v => number(v, true) !== null) && optionIsValid(close[1], v => hex(v, 28) !== null) && valueIsValid(close[2]);
  }) || name(f[3]) === null || hex(f[4], 28) === null || name(f[5]) === null || hex(f[6], 28) === null || hex(f[7], 28) === null) return null;
  return { profile, owner, sale: null };
}

export function decodeLegacyMarketDatum(cbor: string, profile: LegacyMarketProfile, network: NetworkId = "mainnet"): LegacyMarketDatum | null {
  if (network !== "mainnet") return null;
  try { return parseLegacyMarketDatum(Data.fromCBORHex(cbor), profile); } catch { return null; }
}

export function legacyMarketProfileForAddress(address: string, network: NetworkId): LegacyMarketProfile | null {
  if (network !== "mainnet") return null;
  try {
    const parsed = Address.fromBech32(address);
    if (parsed.networkId !== 1 || parsed.paymentCredential._tag !== "ScriptHash") return null;
    const hash = ScriptHash.toHex(parsed.paymentCredential);
    return (Object.keys(LEGACY_MARKET_HASHES) as LegacyMarketProfile[]).find(profile => LEGACY_MARKET_HASHES[profile] === hash) ?? null;
  } catch { return null; }
}

/** Quote only the strict single-NFT ADA ask forms used by recovery review. */
export function legacyMarketAskPrice(data: Data.Data, profile: LegacyMarketProfile, sourceAssets: readonly LegacyAsset[]): bigint | null {
  const datum = parseLegacyMarketDatum(data, profile);
  if (datum?.sale && sourceAssets.some(a=>a.unit===datum.sale!.policyId+datum.sale!.assetName && a.quantity==="1")) { try { inputValue(1n,sourceAssets); return datum.sale.price } catch { return null } }
  if (!datum || sourceAssets.length !== 1 || sourceAssets[0]!.quantity !== "1" || !/^[a-f0-9]{56}(?:[a-f0-9]{2}){0,32}$/.test(sourceAssets[0]!.unit) || sourceAssets[0]!.unit.slice(56).startsWith("000643b0")) return null;
  const unit = sourceAssets[0]!.unit;
  if (datum.sale) return datum.sale.policyId + datum.sale.assetName === unit ? datum.sale.price : null;
  if (profile === "jpg-legacy-offers") {
    const parsed = parseJpgDatum(data, "jpg-v2-swap", "mainnet");
    const order = parsed ? classifyJpgOrder(parsed, Assets.fromHexStrings(unit.slice(0, 56), unit.slice(56), 1n, 0n)) : null;
    return order?.kind === "ask" ? order.price : null;
  }
  if (profile === "flipr-v1" || profile === "flipr-v2") {
    const f = fields(data, 0n, profile === "flipr-v1" ? 6 : 10)!;
    if (hex(f[2], 28)! + name(f[3])! !== unit || (profile === "flipr-v2" && (f[6] as Uint8Array).length !== 0)) return null;
    return number(f[1]);
  }
  if (profile === "cnft-v2") return number(fields(fields(data, 0n, 4)![2], 0n, 2)![0]);
  const f = fields(data, 0n, 8)!;
  let price = 0n, ownerPaid = false;
  for (const payout of f[1] as Data.Data[]) {
    const p = fields(payout, 0n, 2)!;
    for (const [policy, raw] of p[1] as Map<Data.Data, Data.Data>) {
      if (!(policy instanceof Uint8Array) || policy.length !== 0) return null;
      for (const amount of (raw as Map<Data.Data, Data.Data>).values()) {
        const quantity = number(amount, true)!;
        price += quantity;
        if (hex(p[0], 28) === datum.owner && quantity > 0n) ownerPaid = true;
      }
    }
  }
  return ownerPaid && price > 0n && price <= maximum ? price : null;
}

export function legacyMarketRedeemer(profile: LegacyMarketProfile, action: "buy" | "fill" | "accept" | "cancel"): Data.Constr {
  if (!Object.hasOwn(LEGACY_MARKET_HASHES, profile)) throw new Error("Unproven legacy marketplace deployment.");
  if (profile === "genesis-v1" || profile === "genesis-v4") return genesisRemainingRedeemer(profile, action);
  if (action === "buy" || action === "fill" || action === "accept") {
    if (profile === "jpg-legacy-offers") return c(1n);
    if (action !== "buy" || (profile !== "jpg-legacy-buysell" && profile !== "genesis-v2" && profile !== "genesis-v3" && profile !== "flipr-v1" && profile !== "flipr-v2")) throw new Error("This legacy buy remains unverified.");
    return c(0n);
  }
  if (action !== "cancel") throw new Error("Unsupported legacy marketplace action.");
  return c(profile === "jpg-legacy-buysell" || profile === "genesis-v2" || profile === "genesis-v3" || profile === "flipr-v1" || profile === "flipr-v2" ? 1n : 0n);
}

function inputValue(coins: bigint, assets: readonly LegacyAsset[]): LegacyAsset[] {
  if (coins <= 0n || coins > maximum || assets.length > 64) throw new Error("Invalid legacy source value.");
  const units = new Set<string>();
  return assets.map(asset => {
    if (!/^[a-f0-9]{56}(?:[a-f0-9]{2}){0,32}$/.test(asset.unit) || !/^[1-9][0-9]*$/.test(asset.quantity) || BigInt(asset.quantity) > maximum || units.has(asset.unit)) throw new Error("Invalid or duplicate legacy source asset.");
    units.add(asset.unit);
    return { ...asset };
  });
}

/** The adapter returns the entire source value. Network fees and any minimum
 * ADA increase must come from ordinary wallet inputs, never the recovered ADA. */
export function planLegacyRecovery(input: LegacyRecoveryInput): LegacyRecoveryPlan {
  if (input.datumType !== "hash" || legacyMarketProfileForAddress(input.sourceAddress, input.network) !== input.profile) throw new Error("Legacy recovery requires its exact mainnet hash-datum deployment.");
  const authenticated = authenticateDatum(input.datumCbor, input.datumHash), datum = parseLegacyMarketDatum(authenticated.data, input.profile);
  if (!datum) throw new Error("Unsupported legacy datum form.");
  const address = Address.fromBech32(input.ownerAddress);
  if (address.networkId !== 1 || address.paymentCredential._tag !== "KeyHash" || KeyHash.toHex(address.paymentCredential) !== datum.owner) throw new Error("Legacy recovery must return to its owner's mainnet wallet.");
  return { datum, refundAddress: input.ownerAddress, inputLovelace: input.inputLovelace, inputAssets: inputValue(input.inputLovelace, input.inputAssets), redeemer: legacyMarketRedeemer(input.profile, "cancel"), requiresOwnerInput: input.profile === "cnft-v2", requiresSingleSigner: true, requiresSingleScriptInput: true, forbidsInlineDatums: true, forbidsReferenceInputs: true, migration: "two-step" };
}

const max = (x: bigint, y: bigint) => x > y ? x : y;
const ceil = (numerator: bigint, denominator: bigint) => numerator >= 0n ? (numerator + denominator - 1n) / denominator : numerator / denominator;

/** Pure buy arithmetic for program proofs. The adapter requires one body buyer
 * signer; Flipr V2 does not enforce that policy itself. Extra vkey witnesses do not change that field;
 * callers must enforce the separate fee-authorization witness policy.
 * Output minimum ADA must be applied before confirmation. */
export function planLegacyBuy(input: { datum: LegacyMarketDatum; inputLovelace: bigint; inputAssets: readonly LegacyAsset[] }): LegacyBuyPlan {
  const { datum } = input, sale = datum.sale;
  if (datum.profile === "genesis-v1" || datum.profile === "genesis-v4") {
    if (!sale) throw new Error("Unsupported Genesis purchase datum.");
    return planGenesisRemainingBuy({ ...input, datum: { ...datum, profile: datum.profile, sale } });
  }
  if (datum.profile === "flipr-v1" || datum.profile === "flipr-v2") {
    if (!datum.flipr || datum.profile !== datum.flipr.profile || datum.owner !== datum.flipr.owner) throw new Error("Unsupported Flipr ADA purchase datum.");
    return planFliprBuy({ ...input, datum: datum.flipr });
  }
  if (!sale || (datum.profile !== "jpg-legacy-buysell" && datum.profile !== "genesis-v2" && datum.profile !== "genesis-v3")) throw new Error("This legacy ADA buy remains unverified.");
  const assets = inputValue(input.inputLovelace, input.inputAssets), unit = sale.policyId + sale.assetName;
  if (!assets.some(a=>a.unit===unit && a.quantity==="1") || ["000643b0","0014df10","001bc280"].some(prefix=>unit.slice(56).startsWith(prefix))) throw new Error("Legacy buy requires exactly its datum NFT.");
  const genesisV2 = datum.profile === "genesis-v2";
  if (![datum.owner, sale.feeKey, sale.policyId, ...(genesisV2 ? [] : [sale.royaltyKey])].every(key => /^[a-f0-9]{56}$/.test(key)) || number(sale.price) === null || number(sale.feeParameter) === null || number(sale.royaltyParameter, true) === null || (genesisV2 && (sale.royaltyKey !== "" || sale.royaltyParameter !== 0n))) throw new Error("Invalid legacy buy parameters.");
  if (datum.profile === "jpg-legacy-buysell" && (sale.feeKey !== LEGACY_JPG_FEE_KEY || sale.feeParameter !== 20n || sale.royaltyParameter > 1000n)) throw new Error("Invalid legacy buy parameters.");
  let venueFee: bigint, royalty: bigint, sellerMinimum: bigint;
  if (datum.profile === "jpg-legacy-buysell") {
    const feeNumerator = max(1_000_000_000n, sale.price * 20n), royaltyNumerator = max(1_000_000_000n, sale.price * sale.royaltyParameter);
    venueFee = ceil(feeNumerator, 1000n);
    royalty = sale.royaltyParameter === 0n ? 0n : ceil(royaltyNumerator, 1000n);
    // The old validator subtracts its royalty floor even when no royalty is
    // due. Retain that exact threshold, but pay the seller the full nominal
    // price minus actual fees instead of silently discounting the purchase.
    sellerMinimum = max(0n, ceil(sale.price * 1000n - feeNumerator - royaltyNumerator, 1000n));
  } else {
    venueFee = max(1_000_000n, sale.price * 10n / sale.feeParameter);
    royalty = sale.royaltyParameter === 0n ? 0n : max(1_000_000n, sale.price * 10n / sale.royaltyParameter);
    sellerMinimum = max(1_000_000n, sale.price - (datum.owner === sale.feeKey ? 0n : venueFee) - (datum.owner === sale.royaltyKey ? 0n : royalty));
    // V2 separately enforces a two-ADA total when seller and fee coincide.
    if (genesisV2 && datum.owner === sale.feeKey) sellerMinimum = max(2_000_000n, sellerMinimum);
  }
  let aliasedMinimum = 0n;
  if (datum.owner === sale.feeKey) { aliasedMinimum = max(aliasedMinimum, venueFee); venueFee = 0n; }
  if (datum.owner === sale.royaltyKey) { aliasedMinimum = max(aliasedMinimum, royalty); royalty = 0n; }
  const seller = max(aliasedMinimum, max(sellerMinimum, sale.price - venueFee - royalty));
  const total = seller + venueFee + royalty;
  if (seller <= 0n || seller > maximum || venueFee > maximum || royalty > maximum || total > maximum) throw new Error("Legacy seller proceeds are not a supported positive ADA payout.");
  const address = (key: string) => addressFromPaymentStake(key, null, "mainnet");
  const payouts: LegacyBuyPlan["payouts"] = [{ address: address(datum.owner), lovelace: seller, label: "Seller" }];
  if (venueFee > 0n) payouts.push({ address: address(sale.feeKey), lovelace: venueFee, label: "Venue fee" });
  if (royalty > 0n) payouts.push({ address: address(sale.royaltyKey), lovelace: royalty, label: "Collection royalties" });
  payouts.push({ address: address(datum.owner), lovelace: input.inputLovelace, label: "Source escrow returned to owner" });
  return { datum, nominalPrice: sale.price, price: total, validatorSellerMinimum: sellerMinimum, sellerLovelace: seller, royaltyLovelace: royalty, venueFeeLovelace: venueFee, depositLovelace: input.inputLovelace, payouts, redeemer: legacyMarketRedeemer(datum.profile, "buy"), requiresSingleSigner: true, aggroFeeSignerCompatible: false, requiresSingleScriptInput: true, forbidsInlineDatums: true, forbidsReferenceInputs: true };
}

/** Classify the original fee payment key while preserving its full address. */
export function legacyJpgPayoutLabel(address: string, owner: string): JpgPayment["label"] {
  const parsed = Address.fromBech32(address);
  if (parsed.networkId !== 1) throw new Error("Legacy JPG payouts require mainnet addresses.");
  if (parsed.paymentCredential._tag === "KeyHash") {
    const key = KeyHash.toHex(parsed.paymentCredential);
    if (key === owner) return "Seller";
    if (key === LEGACY_JPG_FEE_KEY) return "Venue fee";
  }
  return "Collection royalties";
}

/** Reuse the expected-value ABI only after authenticating its V1 deployment
 * and original datum. Bundles and token swaps stay outside the supported form. */
export function parseLegacyJpgOrder(input: Omit<LegacyRecoveryInput, "ownerAddress">): JpgOrder {
  if (input.profile !== "jpg-legacy-offers" || input.datumType !== "hash" || legacyMarketProfileForAddress(input.sourceAddress, input.network) !== input.profile) throw new Error("Legacy JPG expected-value order requires its exact Offers hash-datum deployment.");
  const authenticated = authenticateDatum(input.datumCbor, input.datumHash), datum = parseJpgDatum(authenticated.data, "jpg-v2-swap", input.network);
  const assets = inputValue(input.inputLovelace, input.inputAssets);
  let value = Assets.fromLovelace(input.inputLovelace);
  for (const asset of assets) value = Assets.merge(value, Assets.fromHexStrings(asset.unit.slice(0, 56), asset.unit.slice(56), BigInt(asset.quantity), 0n));
  const order = datum && datum.payouts.length <= 20 ? classifyJpgOrder(datum, value) : null;
  if (!order || (order.kind === "ask" && order.unit.slice(56).startsWith("000643b0")) || (order.kind === "offer" && order.target.kind === "asset" && order.target.assetName.startsWith("000643b0"))) throw new Error("Unsupported legacy JPG ask, NFT offer or collection offer.");
  return order;
}
