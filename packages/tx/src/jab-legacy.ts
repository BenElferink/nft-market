import { Address, Data, KeyHash, ScriptHash } from "@evolution-sdk/evolution";
import { authenticateDatum } from "./datum-witness.ts";
import { bytesToHex } from "./hex.ts";
import { jabAddressFromBech32, jabAddressToBech32, type JabAddress } from "./jab-market.ts";
import type { LegacyAsset, LegacyBuyPlan, LegacyRecoveryPlan, LegacySale } from "./legacy-market.ts";
import type { NetworkId } from "./network.ts";
import { addressFromPaymentStake } from "./scripts.ts";

/** These semantics are calibrated against the original deployed V1 UPLC, not
 * the newer JOB V2 source. Parsing/planning never enables a catalog action. */
export const JAB_LEGACY_HASH = "821b4bf7aaf48d3e641cd70355f86de9ff6bf1ef97950a8b1c97729c";
export const JAB_LEGACY_TREASURY_PAYMENT = "a36eeaa996c81d85cdc324e4927bedd9c294e5d16d72c17ed82f2498";
export const JAB_LEGACY_TREASURY_STAKE = "ba83870041f1d0bf5dc4edae5c5da088fde62f97b538cfb779f8b4d5";
export const JAB_LEGACY_TREASURY_ADDRESS = addressFromPaymentStake(JAB_LEGACY_TREASURY_PAYMENT, JAB_LEGACY_TREASURY_STAKE, "mainnet");
export type JabLegacyDatum = { profile: "jab-legacy"; owner: string; sale: LegacySale; sellerAddress: string; royaltyAddress: string | null };
export type JabLegacyOwnerDatum = { profile: "jab-legacy"; owner: string; sale: null };
export type JabLegacySource = { sourceAddress: string; datumType: "hash"; datumCbor: string; datumHash: string; network: NetworkId; inputLovelace: bigint; inputAssets: readonly LegacyAsset[] };
export type JabLegacyBuyPlan = Omit<LegacyBuyPlan, "datum"> & {
  datum: JabLegacyDatum; sellerPayoutLovelace: bigint;
  combinesSellerAndEscrow: true; requiresUniquePayoutAddresses: true;
  forbidsPubkeyOutputDatums: true; requiresSourceNFT: true; requiresBuyerDelivery: true;
  /** The one-buyer/native-receipt policy is an adapter choice; the program
   * itself accepts additional body signers. */
  programAllowsAdditionalSigners: true;
};
export type JabLegacyRecoveryPlan = Omit<LegacyRecoveryPlan, "datum"> & { datum: JabLegacyOwnerDatum; forbidsPubkeyOutputDatums: true };
const maximum = 0xffffffffffffffffn;
const fields = (v: Data.Data | undefined, index: bigint, count: number) => v instanceof Data.Constr && v.index === index && v.fields.length === count ? v.fields : null;
const key = (v: Data.Data | undefined) => v instanceof Uint8Array && v.length === 28 ? bytesToHex(v) : null;
const uint = (v: unknown, zero = false): v is bigint => typeof v === "bigint" && v >= (zero ? 0n : 1n) && v <= maximum;
const c = (index: bigint) => new Data.Constr({ index, fields: [] });

function credential(v: Data.Data | undefined, strict: boolean): JabAddress["payment"] | null {
  if (!(v instanceof Data.Constr) || v.index > 1n || v.index < 0n || v.fields.length !== 1 || !(v.fields[0] instanceof Uint8Array) || strict && v.fields[0].length !== 28) return null;
  return { kind: v.index === 0n ? "key" : "script", hash: bytesToHex(v.fields[0]) };
}
function typedAddress(v: Data.Data | undefined): boolean {
  const f = fields(v, 0n, 2);
  if (!f || !credential(f[0], false)) return false;
  if (fields(f[1], 1n, 0)) return true;
  const some = fields(f[1], 0n, 1), hash = some && fields(some[0], 0n, 1), pointer = some && fields(some[0], 1n, 3);
  return Boolean(hash && credential(hash[0], false) || pointer && pointer.every(n => typeof n === "bigint"));
}
function strictAddress(v: Data.Data | undefined): JabAddress | null {
  const f = fields(v, 0n, 2), payment = f && credential(f[0], true);
  if (!f || !payment || payment.kind !== "key") return null;
  if (fields(f[1], 1n, 0)) return { payment, stake: null };
  const some = fields(f[1], 0n, 1), hash = some && fields(some[0], 0n, 1), stake = hash && credential(hash[0], true);
  return stake ? { payment, stake } : null;
}
function royalty(v: Data.Data | undefined): { bps: bigint; address: JabAddress } | null | false {
  if (fields(v, 1n, 0)) return null;
  const some = fields(v, 0n, 1), r = some && fields(some[0], 0n, 2), address = r && strictAddress(r[1]);
  return r && uint(r[0], true) && r[0] <= 10_000n && address ? { bps: r[0], address } : false;
}

/** Purchase subset: positive ADA price, one datum NFT and ordinary complete
 * key payout addresses. Nonstandard economic terms remain recoverable below. */
export function parseJabLegacyDatum(data: Data.Data): JabLegacyDatum | null {
  const f = fields(data, 0n, 4), seller = f && strictAddress(f[0]), asset = f && fields(f[2], 0n, 2), r = f && royalty(f[3]);
  const policy = asset && key(asset[0]);
  if (!f || !seller || !uint(f[1]) || !asset || policy === null || !policy || !(asset[1] instanceof Uint8Array) || asset[1].length > 32 || r === false || r === null && !fields(f[3], 1n, 0)) return null;
  return { profile: "jab-legacy", owner: seller.payment.hash, sellerAddress: jabAddressToBech32(seller), royaltyAddress: r ? jabAddressToBech32(r.address) : null,
    sale: { policyId: policy, assetName: bytesToHex(asset[1]), price: f[1], feeKey: JAB_LEGACY_TREASURY_PAYMENT, feeParameter: 200n, royaltyKey: r ? r.address.payment.hash : "", royaltyParameter: r ? r.bps : 0n } };
}

/** Minimal owner recovery still validates the entire exact typed ABI. Price,
 * asset-class metadata and royalty rates are not purchase authorization here;
 * actual source Value, not these ignored terms, is returned in full. */
export function parseJabLegacyRecoveryDatum(data: Data.Data): JabLegacyOwnerDatum | null {
  const f = fields(data, 0n, 4), seller = f && fields(f[0], 0n, 2), payment = seller && fields(seller[0], 0n, 1), owner = payment && key(payment[0]), asset = f && fields(f[2], 0n, 2);
  if (!f || !seller || !owner || !typedAddress(f[0]) || typeof f[1] !== "bigint" || !asset || !asset.every(v => v instanceof Uint8Array)) return null;
  if (!fields(f[3], 1n, 0)) {
    const some = fields(f[3], 0n, 1), r = some && fields(some[0], 0n, 2);
    if (!r || typeof r[0] !== "bigint" || !typedAddress(r[1])) return null;
  }
  return { profile: "jab-legacy", owner, sale: null };
}

export function jabLegacyRedeemer(action: "buy" | "cancel" | "accept-offer" | "cancel-offer"): Data.Constr {
  if (action !== "buy" && action !== "cancel") throw new Error("JOB legacy has no native offer branch.");
  return c(action === "buy" ? 0n : 1n);
}
function inputValue(coins: bigint, assets: readonly LegacyAsset[]): LegacyAsset[] {
  if (!uint(coins) || !Array.isArray(assets) || assets.length > 64) throw new Error("Invalid JOB legacy source value.");
  const seen = new Set<string>();
  return assets.map(asset => {
    if (typeof asset.unit !== "string" || typeof asset.quantity !== "string" || !/^[a-f0-9]{56}(?:[a-f0-9]{2}){0,32}$/.test(asset.unit) || seen.has(asset.unit) || !/^[1-9][0-9]{0,19}$/.test(asset.quantity) || BigInt(asset.quantity) > maximum) throw new Error("Invalid or duplicate JOB legacy source asset.");
    seen.add(asset.unit); return { ...asset };
  });
}
function ordinaryAddress(raw: string): JabAddress {
  const address = jabAddressFromBech32(raw);
  if (address.payment.kind !== "key" || jabAddressToBech32(address) !== raw) throw new Error("JOB legacy payouts require exact mainnet key addresses.");
  return address;
}
function checkDatum(d: JabLegacyDatum): void {
  const s = d?.sale;
  if (!d || d.profile !== "jab-legacy" || !s || !uint(s.price) || !uint(s.royaltyParameter, true) || s.royaltyParameter > 10_000n || s.feeKey !== JAB_LEGACY_TREASURY_PAYMENT || s.feeParameter !== 200n || !/^[a-f0-9]{56}$/.test(s.policyId) || !/^(?:[a-f0-9]{2}){0,32}$/.test(s.assetName)) throw new Error("Invalid JOB legacy purchase parameters.");
  if (ordinaryAddress(d.sellerAddress).payment.hash !== d.owner || (d.royaltyAddress === null ? s.royaltyParameter !== 0n || s.royaltyKey !== "" : ordinaryAddress(d.royaltyAddress).payment.hash !== s.royaltyKey)) throw new Error("JOB legacy owner or full royalty address mismatch.");
}
const threshold = (amount: bigint) => amount < 1_000_000n ? 0n : amount;

export function planJabLegacyBuy(input: { datum: JabLegacyDatum; inputLovelace: bigint; inputAssets: readonly LegacyAsset[] }): JabLegacyBuyPlan {
  const d = input.datum; checkDatum(d);
  const s = d.sale, assets = inputValue(input.inputLovelace, input.inputAssets), asset = assets[0];
  if (assets.length !== 1 || !asset || asset.unit !== s.policyId + s.assetName || asset.quantity !== "1" || ["000643b0", "0014df10", "001bc280"].some(prefix => s.assetName.startsWith(prefix))) throw new Error("JOB legacy buy requires exactly its datum NFT.");
  const programFee = threshold(s.price * 200n / 10_000n), r = d.royaltyAddress === null || d.royaltyAddress === d.sellerAddress ? 0n : threshold(s.price * s.royaltyParameter / 10_000n);
  const fee = d.sellerAddress === JAB_LEGACY_TREASURY_ADDRESS ? 0n : programFee, seller = s.price - fee - r, sellerOutput = seller + input.inputLovelace;
  if (seller <= 0n || !uint(sellerOutput) || !uint(r, true) || !uint(fee, true)) throw new Error("JOB legacy seller proceeds are not supported positive ADA.");
  const payouts: LegacyBuyPlan["payouts"] = [{ address: d.sellerAddress, lovelace: sellerOutput, label: "Seller" }];
  const pay = (address: string, lovelace: bigint, label: "Venue fee" | "Collection royalties") => {
    if (lovelace === 0n) return;
    const existing = payouts.find(p => p.address === address);
    if (existing) { existing.lovelace += lovelace; if (!uint(existing.lovelace)) throw new Error("JOB legacy aliased payout overflows ADA."); }
    else payouts.push({ address, lovelace, label });
  };
  pay(JAB_LEGACY_TREASURY_ADDRESS, fee, "Venue fee");
  if (d.royaltyAddress) pay(d.royaltyAddress, r, "Collection royalties");
  return { datum: d, nominalPrice: s.price, price: s.price, validatorSellerMinimum: s.price - programFee - r, sellerLovelace: seller, sellerPayoutLovelace: sellerOutput, royaltyLovelace: r, venueFeeLovelace: fee, depositLovelace: input.inputLovelace, payouts, redeemer: jabLegacyRedeemer("buy"),
    requiresSingleSigner: true, aggroFeeSignerCompatible: false, programAllowsAdditionalSigners: true, requiresSingleScriptInput: true, forbidsInlineDatums: true, forbidsReferenceInputs: true, forbidsPubkeyOutputDatums: true, combinesSellerAndEscrow: true, requiresUniquePayoutAddresses: true, requiresSourceNFT: true, requiresBuyerDelivery: true };
}
function authenticatedSource(input: JabLegacySource): Data.Data {
  const address = Address.fromBech32(input.sourceAddress);
  if (input.network !== "mainnet" || input.datumType !== "hash" || address.networkId !== 1 || Address.toBech32(address) !== input.sourceAddress || address.paymentCredential._tag !== "ScriptHash" || ScriptHash.toHex(address.paymentCredential) !== JAB_LEGACY_HASH) throw new Error("JOB legacy requires its exact mainnet hash-datum deployment.");
  return authenticateDatum(input.datumCbor, input.datumHash).data;
}
export function planJabLegacyPurchase(input: JabLegacySource): JabLegacyBuyPlan {
  const datum = parseJabLegacyDatum(authenticatedSource(input));
  if (!datum) throw new Error("Unsupported JOB legacy ADA purchase datum.");
  return planJabLegacyBuy({ datum, inputLovelace: input.inputLovelace, inputAssets: input.inputAssets });
}
export function planJabLegacyRecovery(input: JabLegacySource & { ownerAddress: string }): JabLegacyRecoveryPlan {
  const datum = parseJabLegacyRecoveryDatum(authenticatedSource(input)), address = Address.fromBech32(input.ownerAddress);
  if (!datum || address.networkId !== 1 || Address.toBech32(address) !== input.ownerAddress || address.paymentCredential._tag !== "KeyHash" || KeyHash.toHex(address.paymentCredential) !== datum.owner) throw new Error("This wallet does not control the JOB legacy seller payment key.");
  return { datum, refundAddress: input.ownerAddress, inputLovelace: input.inputLovelace, inputAssets: inputValue(input.inputLovelace, input.inputAssets), redeemer: jabLegacyRedeemer("cancel"), requiresOwnerInput: false,
    requiresSingleSigner: true, requiresSingleScriptInput: true, forbidsInlineDatums: true, forbidsReferenceInputs: true, forbidsPubkeyOutputDatums: true, migration: "two-step" };
}
