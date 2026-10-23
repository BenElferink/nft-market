import { Data } from "@evolution-sdk/evolution";
import { bytesToHex } from "./hex.ts";
import type { LegacyAsset, LegacyBuyPlan, LegacyMarketDatum, LegacySale } from "./legacy-market.ts";
import { addressFromPaymentStake } from "./scripts.ts";

export const GENESIS_REMAINING_HASHES = {
  "genesis-v1": "cb40e79f9719a8cccfecce30f77461f456b492e5307231e66157c925",
  "genesis-v4": "ddfe3afc2489187680a006800475d7781341793ab1432bf7fefb37bf",
} as const;
export type GenesisRemainingProfile = keyof typeof GENESIS_REMAINING_HASHES;
export type GenesisRemainingDatum = Omit<LegacyMarketDatum, "profile" | "sale"> & { profile: GenesisRemainingProfile; sale: LegacySale };
export type GenesisRemainingBuyPlan = Omit<LegacyBuyPlan, "datum"> & { datum: GenesisRemainingDatum };

const maximum = 0xffffffffffffffffn;
const key = (value: Data.Data | undefined) => value instanceof Uint8Array && value.length === 28 ? bytesToHex(value) : null;
const number = (value: Data.Data | undefined, zero = false) => typeof value === "bigint" && value >= (zero ? 0n : 1n) && value <= maximum ? value : null;
const max = (a: bigint, b: bigint) => a > b ? a : b;

/** V1 is independently calibrated against its original six-field mainnet
 * program. V4 has eight fields and differs from the published V3 AST only in
 * one trace string. Neither parsing nor these facts enable a catalog action. */
export function parseGenesisRemainingDatum(data: Data.Data, profile: GenesisRemainingProfile): GenesisRemainingDatum | null {
  if (!Object.hasOwn(GENESIS_REMAINING_HASHES, profile) || !(data instanceof Data.Constr) || data.index !== 0n || data.fields.length !== (profile === "genesis-v1" ? 6 : 8)) return null;
  const f = data.fields, policyId = key(f[0]), price = number(f[2]), owner = key(f[3]), feeParameter = number(f[4]), feeKey = key(f[5]);
  if (policyId === null || !(f[1] instanceof Uint8Array) || f[1].length > 32 || price === null || owner === null || feeParameter === null || feeKey === null) return null;
  const royaltyParameter = profile === "genesis-v1" ? 0n : number(f[6], true), royaltyKey = profile === "genesis-v1" ? "" : key(f[7]);
  if (royaltyParameter === null || royaltyKey === null) return null;
  return { profile, owner, sale: { policyId, assetName: bytesToHex(f[1]), price, feeKey, feeParameter, royaltyKey, royaltyParameter } };
}

export function genesisRemainingRedeemer(profile: GenesisRemainingProfile, action: "buy" | "fill" | "accept" | "cancel"): Data.Constr {
  if (!Object.hasOwn(GENESIS_REMAINING_HASHES, profile)) throw new Error("Unproven Genesis deployment.");
  if (action !== "buy" && action !== "cancel") throw new Error("Genesis has no native offer branch.");
  return new Data.Constr({ index: action === "buy" ? 0n : 1n, fields: [] });
}

/** Exact economic payouts for the understood single-NFT ADA forms. The
 * original source ADA is a separate complete refund. Final-body validation
 * must enforce source identity, buyer delivery, receipt authorization and
 * current output minima before obtaining a wallet signature. */
export function planGenesisRemainingBuy(input: { datum: GenesisRemainingDatum; inputLovelace: bigint; inputAssets: readonly LegacyAsset[] }): GenesisRemainingBuyPlan {
  const d = input.datum, s = d.sale, six = d.profile === "genesis-v1";
  if (!Object.hasOwn(GENESIS_REMAINING_HASHES, d.profile) || !s || ![d.owner, s.policyId, s.feeKey, ...(six ? [] : [s.royaltyKey])].every(k => /^[0-9a-f]{56}$/.test(k)) || !/^(?:[0-9a-f]{2}){0,32}$/.test(s.assetName) || number(s.price) === null || number(s.feeParameter) === null || number(s.royaltyParameter, true) === null || (six && (s.royaltyKey !== "" || s.royaltyParameter !== 0n))) throw new Error("Invalid Genesis purchase parameters.");
  const unit = s.policyId + s.assetName, asset = input.inputAssets.find(a=>a.unit===unit);
  const seen=new Set<string>();
  for (const a of input.inputAssets) { if (!/^[a-f0-9]{56}(?:[a-f0-9]{2}){0,32}$/.test(a.unit) || seen.has(a.unit) || !/^[1-9][0-9]*$/.test(a.quantity) || BigInt(a.quantity)>maximum) throw new Error("Invalid complete Genesis source Value."); seen.add(a.unit) }
  if (number(input.inputLovelace) === null || input.inputAssets.length>64 || !asset || asset.unit !== unit || asset.quantity !== "1" || ["000643b0", "0014df10", "001bc280"].some(prefix => s.assetName.startsWith(prefix))) throw new Error("Genesis buy requires exactly its datum NFT and positive source ADA.");
  let fee = max(1_000_000n, s.price * 10n / s.feeParameter);
  let royalty = s.royaltyParameter === 0n ? 0n : max(1_000_000n, s.price * 10n / s.royaltyParameter);
  let sellerMinimum = max(1_000_000n, s.price - (d.owner === s.feeKey ? 0n : fee) - (d.owner === s.royaltyKey ? 0n : royalty));
  if (six && d.owner === s.feeKey) sellerMinimum = max(2_000_000n, sellerMinimum);
  let aliasedMinimum = 0n;
  if (d.owner === s.feeKey) { aliasedMinimum = max(aliasedMinimum, fee); fee = 0n; }
  if (d.owner === s.royaltyKey) { aliasedMinimum = max(aliasedMinimum, royalty); royalty = 0n; }
  const seller = max(aliasedMinimum, max(sellerMinimum, s.price - fee - royalty)), total = seller + fee + royalty;
  if (seller <= 0n || [seller, fee, royalty, total].some(n => n < 0n || n > maximum)) throw new Error("Genesis proceeds are not a supported positive ADA payout.");
  const address = (k: string) => addressFromPaymentStake(k, null, "mainnet");
  const payouts: LegacyBuyPlan["payouts"] = [{ address: address(d.owner), lovelace: seller, label: "Seller" }];
  if (fee > 0n) payouts.push({ address: address(s.feeKey), lovelace: fee, label: "Venue fee" });
  if (royalty > 0n) payouts.push({ address: address(s.royaltyKey), lovelace: royalty, label: "Collection royalties" });
  payouts.push({ address: address(d.owner), lovelace: input.inputLovelace, label: "Source escrow returned to owner" });
  return { datum: d, nominalPrice: s.price, price: total, validatorSellerMinimum: sellerMinimum, sellerLovelace: seller, venueFeeLovelace: fee, royaltyLovelace: royalty, depositLovelace: input.inputLovelace, payouts, redeemer: genesisRemainingRedeemer(d.profile, "buy"), requiresSingleSigner: true, aggroFeeSignerCompatible: false, requiresSingleScriptInput: true, forbidsInlineDatums: true, forbidsReferenceInputs: true };
}
