import { Address, Data, ScriptHash } from "@evolution-sdk/evolution";
import { authenticateDatum } from "./datum-witness.ts";
import { bytesToHex } from "./hex.ts";
import type { LegacyAsset, LegacyBuyPlan, LegacyRecoveryInput } from "./legacy-market.ts";
import { addressFromPaymentStake } from "./scripts.ts";

export const FLIPR_FEE_KEY = "ffdb13373ff4a2ca98657a357176967b4533799f74607b9bf31ed194";
export const FLIPR_HASHES = {
  "flipr-v1": "ac036d365ea5d81f7cfbffc067a7c519041c79e47b68b0b883b7bd11",
  "flipr-v2": "f16f90ccb2795b16c55e59898203b5126c506c729207192c9760e18d",
} as const;
export type FliprProfile = keyof typeof FLIPR_HASHES;
export type FliprPurchaseDatum = {
  profile: FliprProfile; owner: string; price: bigint; policyId: string; assetName: string;
  royaltyKey: string; royaltyParameter: bigint; extraFeeKey: string; extraFeeParameter: bigint;
};
export type FliprBuyPlan = LegacyBuyPlan & {
  fixedVenueFeeLovelace: bigint; extraFeeLovelace: bigint; extraFeeKey: string;
  requiresSourceNFT: true; requiresBuyerDelivery: true;
};
export type FliprPurchaseInput = Omit<LegacyRecoveryInput, "ownerAddress" | "profile"> & { profile: FliprProfile };
const maximum = 0xffffffffffffffffn;
const key = (v: Data.Data | undefined) => v instanceof Uint8Array && v.length === 28 ? bytesToHex(v) : null;
const number = (v: Data.Data | undefined, zero = false) => typeof v === "bigint" && v >= (zero ? 0n : 1n) && v <= maximum ? v : null;

/** Purchase-only subset of the exact deployed ABI. Recovery may understand
 * token prices and wider royalty parameters without authorizing a purchase. */
export function parseFliprPurchaseDatum(data: Data.Data, profile: FliprProfile): FliprPurchaseDatum | null {
  if (!Object.hasOwn(FLIPR_HASHES, profile) || !(data instanceof Data.Constr) || data.index !== 0n || data.fields.length !== (profile === "flipr-v1" ? 6 : 10)) return null;
  const f = data.fields, owner = key(f[0]), price = number(f[1]), policyId = key(f[2]), royaltyKey = key(f[4]), royaltyParameter = number(f[5], true);
  if (owner === null || price === null || policyId === null || !(f[3] instanceof Uint8Array) || f[3].length > 32 || royaltyKey === null || royaltyParameter === null || royaltyParameter > 980n) return null;
  let extraFeeKey = FLIPR_FEE_KEY, extraFeeParameter = 0n;
  if (profile === "flipr-v2") {
    // The two payment fields select the payout asset. Only ADA is enabled here.
    const extraKey = key(f[8]), extraParameter = number(f[9], true);
    if (!(f[6] instanceof Uint8Array) || f[6].length !== 0 || !(f[7] instanceof Uint8Array) || f[7].length !== 0 || extraKey === null || extraParameter === null || extraParameter > 20n) return null;
    extraFeeKey = extraKey; extraFeeParameter = extraParameter;
  }
  return { profile, owner, price, policyId, assetName: bytesToHex(f[3]), royaltyKey, royaltyParameter, extraFeeKey, extraFeeParameter };
}

/** Pure settlement arithmetic. V1 compares rational thresholds, requiring a
 * ceiling; V2 divides integers. Neither program imposes a one-ADA fee floor.
 * Final builders must apply actual output minima before confirming the price. */
export function planFliprBuy(input: { datum: FliprPurchaseDatum; inputLovelace: bigint; inputAssets: readonly LegacyAsset[] }): FliprBuyPlan {
  const d = input.datum;
  if (!Object.hasOwn(FLIPR_HASHES, d.profile) || ![d.owner, d.policyId, d.royaltyKey, d.extraFeeKey].every(k => /^[0-9a-f]{56}$/.test(k)) || !/^(?:[0-9a-f]{2}){0,32}$/.test(d.assetName) || number(d.price) === null || number(d.royaltyParameter, true) === null || d.royaltyParameter > 980n || number(d.extraFeeParameter, true) === null || d.extraFeeParameter > 20n || (d.profile === "flipr-v1" && (d.extraFeeParameter !== 0n || d.extraFeeKey !== FLIPR_FEE_KEY))) throw new Error("Invalid Flipr purchase parameters.");
  const unit = d.policyId + d.assetName, asset = input.inputAssets[0];
  if (number(input.inputLovelace) === null || input.inputAssets.length !== 1 || !asset || asset.unit !== unit || asset.quantity !== "1" || ["000643b0", "0014df10", "001bc280"].some(prefix => d.assetName.startsWith(prefix))) throw new Error("Flipr buy requires exactly its datum NFT and positive source ADA.");
  const round = (n: bigint) => d.profile === "flipr-v1" ? (n + 999n) / 1000n : n / 1000n;
  let fixedFee = round(d.price * (20n - d.extraFeeParameter)), extraFee = round(d.price * d.extraFeeParameter), royalty = round(d.price * d.royaltyParameter);
  const sellerMinimum = round(d.price * (980n - d.royaltyParameter));
  let aliasedMinimum = 0n;
  const max = (x: bigint, y: bigint) => x > y ? x : y;
  if (d.owner === FLIPR_FEE_KEY) { aliasedMinimum = max(aliasedMinimum, fixedFee); fixedFee = 0n; }
  if (d.owner === d.extraFeeKey) { aliasedMinimum = max(aliasedMinimum, extraFee); extraFee = 0n; }
  if (d.owner === d.royaltyKey) { aliasedMinimum = max(aliasedMinimum, royalty); royalty = 0n; }
  const seller = max(aliasedMinimum, max(sellerMinimum, d.price - fixedFee - extraFee - royalty)), fee = fixedFee + extraFee, total = seller + fee + royalty;
  if (seller <= 0n || [seller, fixedFee, extraFee, royalty, fee, total].some(n => n < 0n || n > maximum)) throw new Error("Flipr seller proceeds are not a supported positive ADA payout.");
  const address = (k: string) => addressFromPaymentStake(k, null, "mainnet");
  const payouts: LegacyBuyPlan["payouts"] = [{ address: address(d.owner), lovelace: seller, label: "Seller" }];
  if (fixedFee > 0n) payouts.push({ address: address(FLIPR_FEE_KEY), lovelace: fixedFee, label: "Venue fee" });
  if (extraFee > 0n) payouts.push({ address: address(d.extraFeeKey), lovelace: extraFee, label: "Venue fee" });
  if (royalty > 0n) payouts.push({ address: address(d.royaltyKey), lovelace: royalty, label: "Collection royalties" });
  payouts.push({ address: address(d.owner), lovelace: input.inputLovelace, label: "Source escrow returned to owner" });
  const datum = fliprMarketDatum(d);
  // Independent validation must enforce both safeguards: V1 omits its own-input
  // NFT check; V2 omits buyer signature/delivery. One buyer signer is policy.
  return { datum, nominalPrice: d.price, price: total, validatorSellerMinimum: sellerMinimum, sellerLovelace: seller, royaltyLovelace: royalty, venueFeeLovelace: fee, fixedVenueFeeLovelace: fixedFee, extraFeeLovelace: extraFee, extraFeeKey: d.extraFeeKey, depositLovelace: input.inputLovelace, payouts, redeemer: new Data.Constr({ index: 0n, fields: [] }), requiresSingleSigner: true, aggroFeeSignerCompatible: false, requiresSingleScriptInput: true, forbidsInlineDatums: true, forbidsReferenceInputs: true, requiresSourceNFT: true, requiresBuyerDelivery: true };
}

/** Keep purchase metadata separate from the broader recovery ABI. */
export function fliprMarketDatum(d: FliprPurchaseDatum): LegacyBuyPlan["datum"] {
  return { profile: d.profile, owner: d.owner, flipr: d, sale: { policyId: d.policyId, assetName: d.assetName, price: d.price, feeKey: FLIPR_FEE_KEY, feeParameter: 20n, royaltyKey: d.royaltyKey, royaltyParameter: d.royaltyParameter } };
}

/** Authenticate the original datum and complete deployment before arithmetic.
 * This helper never enables an action or approves a final transaction body. */
export function planFliprPurchase(input: FliprPurchaseInput): FliprBuyPlan {
  const source = Address.fromBech32(input.sourceAddress);
  if (input.network !== "mainnet" || source.networkId !== 1 || input.datumType !== "hash" || source.paymentCredential._tag !== "ScriptHash" || ScriptHash.toHex(source.paymentCredential) !== FLIPR_HASHES[input.profile]) throw new Error("Flipr purchase requires its exact mainnet hash-datum deployment.");
  const authenticated = authenticateDatum(input.datumCbor, input.datumHash), datum = parseFliprPurchaseDatum(authenticated.data, input.profile);
  if (!datum) throw new Error("Unsupported Flipr ADA purchase datum.");
  return planFliprBuy({ datum, inputLovelace: input.inputLovelace, inputAssets: input.inputAssets });
}
