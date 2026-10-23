import {jabPointerBytes,jabPointerData,jabPointerFromBytes,parseJabPointer,type JabPointer} from "./jab-pointer.ts";
import { Data } from "@evolution-sdk/evolution";
import { cardanoBech32ToHex } from "./address.ts";
import { bytesToHex } from "./hex.ts";
import { bech32FromAddressBytes } from "./scripts.ts";

/**
 * Independently implemented JOB V2 ABI and settlement rules. Protocol references:
 * JamOnBread/contract 9b67ca4b103bfded5417a89bd0f148fb1efc7f3d, common/types,
 * common/method, instant_buy and offer; deployment parameters: contract-lib
 * a1ad5cb1e9174e7bc68a4d1e939229e9f8290a47/src/data_mainnet.ts.
 * This module does not establish a profile's transaction enablement evidence.
 */
export const JAB_INSTANT_BUY_HASH = "ceb5d9e9b6a10ecea85712a32cd1ecc21245b24af76416855f130c68";
export const JAB_OFFER_HASH = "f93ccc5c684e2d936d6a5b21fb54fa14de86c62adccf916f31d0bf95";
export const JAB_TREASURY_HASH = "2ebc898f717d90206abe59b91c5e54fbae8744e16d4abe5a521f8588";
export const JAB_TREASURY_POLICY = "5d87ebacd1b26282675a61a1cde3e8c64282677739abb58124138e9c";
export const JAB_STAKE_HASHES: readonly string[] = Object.freeze([
  "1e3ef6f3295e88c97a5871b06a5d28ccb588ab150aa7cb86b8db9194",
  "3a3fd4ba4ccfeab2baf6138b8f058fc755ea60d6e45955694b1080e7",
  "5671059290d40700a0e9fc57062d233c7fee6f34a6deeef6146a62d0",
  "fe71e984dff3b560194f7996797ed99004d8cadc35f2a9e6465a3da8",
  "a0cc2a5387f159b3abd8039280234735379c396b44c97d12f1953e33",
  "ec6abc758d5afa264584ec41c18c806c72f23ed63ce7242e9c00a876",
  "1602fdafa14ab4a5b9ce11f2764e67daa0051afa064cc9682bc4803a",
  "b7270c51bfbd729e9ad455fba0895d81c6be9e694b7e9a6ab86363b1",
  "de83e4278c5667080451998e7d5ac2de4e607591b021eec7752cd4d7",
  "cedc368fa1e902bc41cfdac0031f7763cad0e35cf614240ee2a5807a",
]);

export type JabCredential = { kind: "key" | "script"; hash: string };
export type JabAddress = { payment: JabCredential; stake: JabCredential | null; pointer?:JabPointer };
export type JabWithdrawal =
  | { kind: "address"; address: JabAddress }
  | { kind: "token"; policyId: string; count: bigint };
export type JabRoyalty = { bps: bigint; withdrawal: JabWithdrawal };
export type JabInstantBuyDatum = {
  seller: JabAddress;
  listingMarket: JabWithdrawal;
  listingAffiliate: JabWithdrawal | null;
  price: bigint;
  royalty: JabRoyalty | null;
};
export type JabOfferDatum = Omit<JabInstantBuyDatum, "seller"> & {
  offeror: JabAddress;
  wanted: { kind: "asset"; policyId: string; assetName: string } | { kind: "collection"; policyId: string };
};
export type JabAsset = { unit: string; quantity: string | bigint };
export type JabTreasuryPayment = {
  withdrawal: JabWithdrawal;
  datumCbor: string;
  address: string;
  /** Required increase, before a new output's independently calculated minUTxO. */
  lovelace: bigint;
  venueFeeLovelace: bigint;
  royaltyLovelace: bigint;
};
export type JabSettlementPlan = {
  kind: "buy" | "acceptOffer";
  price: bigint;
  inputLovelace: bigint;
  asset: { policyId: string; assetName: string };
  sellerAddress: string;
  sellerLovelace: bigint;
  offerorAddress: string | null;
  offerorLovelace: bigint;
  provisionBase: bigint;
  royaltyLovelace: bigint;
  treasuryLovelace: bigint;
  provisions: JabTreasuryPayment[];
  /** Buy's exact price/deposit settlement, before new output topups and network fee. */
  buyerPaymentLovelace: bigint;
};

const hashPattern = /^[0-9a-f]{56}$/;
const unitPattern = /^[0-9a-f]{56}(?:[0-9a-f]{2}){0,32}$/;
const BPS = 10_000n;

function c(index: number, fields: Data.Data[]): Data.Constr {
  return new Data.Constr({ index: BigInt(index), fields });
}
function fields(data: Data.Data | undefined, index: number, length: number): readonly Data.Data[] | null {
  return data instanceof Data.Constr && data.index === BigInt(index) && data.fields.length === length ? data.fields : null;
}
function hash(data: Data.Data | undefined): string | null {
  return data instanceof Uint8Array && data.length === 28 ? bytesToHex(data) : null;
}
function int(data: Data.Data | undefined): bigint | null {
  return typeof data === "bigint" ? data : null;
}
function rawBytes(value: string, bytes?: number): Uint8Array {
  if (!/^(?:[0-9a-f]{2})*$/.test(value) || (bytes != null && value.length !== bytes * 2)) throw new Error("Invalid JOB bytes.");
  return Uint8Array.from(value.match(/../g) ?? [], (pair) => Number.parseInt(pair, 16));
}
function credential(data: Data.Data | undefined): JabCredential | null {
  if (!(data instanceof Data.Constr) || (data.index !== 0n && data.index !== 1n) || data.fields.length !== 1) return null;
  const value = hash(data.fields[0]);
  return value ? { kind: data.index === 0n ? "key" : "script", hash: value } : null;
}
export function parseJabAddress(data: Data.Data | undefined, keyPayment = true): JabAddress | null {
  const f = fields(data, 0, 2);
  if (!f) return null;
  const payment = credential(f[0]);
  if (!payment || (keyPayment && payment.kind !== "key")) return null;
  if (fields(f[1], 1, 0)) return { payment, stake: null };
  const some = fields(f[1], 0, 1);
  const pointer=some&&parseJabPointer(some[0]);if(pointer)return {payment,stake:null,pointer};
  const inline = some && fields(some[0], 0, 1);
  const stake = inline ? credential(inline[0]) : null;
  return stake ? { payment, stake } : null;
}
function parseWithdrawal(data: Data.Data | undefined): JabWithdrawal | null {
  const address = fields(data, 0, 1);
  if (address) {
    const parsed = parseJabAddress(address[0]);
    return parsed ? { kind: "address", address: parsed } : null;
  }
  const token = fields(data, 1, 1);
  const body = token && fields(token[0], 0, 2);
  if (!body) return null;
  const policyId = hash(body[0]);
  const count = int(body[1]);
  return policyId && count != null && count > 0n && count <= 0xffffffffffffffffn ? { kind: "token", policyId, count } : null;
}
function optional<T>(data: Data.Data | undefined, parse: (value: Data.Data | undefined) => T | null): { value: T | null } | null {
  if (fields(data, 1, 0)) return { value: null };
  const some = fields(data, 0, 1);
  if (!some) return null;
  const value = parse(some[0]);
  return value ? { value } : null;
}
function parseRoyalty(data: Data.Data | undefined): JabRoyalty | null {
  const f = fields(data, 0, 2);
  if (!f) return null;
  const bps = int(f[0]);
  const withdrawal = parseWithdrawal(f[1]);
  return bps != null && bps > 0n && bps <= BPS && withdrawal ? { bps, withdrawal } : null;
}
function parsedData(raw: unknown): Data.Data | null {
  if (typeof raw !== "string" || raw.length === 0 || raw.length > 200_000 || !/^(?:[0-9a-fA-F]{2})+$/.test(raw)) return null;
  try { return Data.fromCBORHex(raw); } catch { return null; }
}
export function parseJabInstantBuyDatum(data: Data.Data): JabInstantBuyDatum | null {
  const f = fields(data, 0, 5);
  if (!f) return null;
  const seller = parseJabAddress(f[0]);
  const listingMarket = parseWithdrawal(f[1]);
  const affiliate = optional(f[2], parseWithdrawal);
  const price = int(f[3]);
  const royalty = optional(f[4], parseRoyalty);
  return seller && listingMarket && affiliate && price != null && price > 0n && price <= 0xffffffffffffffffn && royalty ? { seller, listingMarket, listingAffiliate: affiliate.value, price, royalty: royalty.value } : null;
}
export function decodeJabInstantBuyDatum(raw: unknown): JabInstantBuyDatum | null {
  const data = parsedData(raw);
  return data == null ? null : parseJabInstantBuyDatum(data);
}
export function parseJabOfferDatum(data: Data.Data): JabOfferDatum | null {
  const f = fields(data, 0, 6);
  if (!f) return null;
  const common = parseJabInstantBuyDatum(c(0, [f[0]!, f[1]!, f[2]!, f[3]!, f[5]!]));
  if (!common) return null;
  const any = fields(f[4], 1, 1);
  const specific = fields(f[4], 0, 1);
  const asset = specific && fields(specific[0], 0, 2);
  const policyId = hash(any ? any[0] : asset ? asset[0] : undefined);
  if (!policyId) return null;
  const { seller: offeror, ...rest } = common;
  if (any) return { ...rest, offeror, wanted: { kind: "collection", policyId } };
  const name = asset?.[1];
  return name instanceof Uint8Array && name.length <= 32 ? { ...rest, offeror, wanted: { kind: "asset", policyId, assetName: bytesToHex(name) } } : null;
}
export function decodeJabOfferDatum(raw: unknown): JabOfferDatum | null {
  const data = parsedData(raw);
  return data == null ? null : parseJabOfferDatum(data);
}

function credentialData(value: JabCredential): Data.Constr {
  if (value.kind !== "key" && value.kind !== "script") throw new Error("Invalid JOB credential.");
  return c(value.kind === "key" ? 0 : 1, [rawBytes(value.hash, 28)]);
}
export function jabAddressData(value: JabAddress): Data.Constr {
  if(value.pointer&&value.stake)throw new Error("JOB address cannot have both pointer and stake credential.");
  return c(0, [credentialData(value.payment), value.pointer?c(0,[jabPointerData(value.pointer)]):value.stake ? c(0, [c(0, [credentialData(value.stake)])]) : c(1, [])]);
}
export function jabAddressToBech32(value: JabAddress, network = "mainnet"): string {
  if (network !== "mainnet") throw new Error("JOB V2 deployment is verified only for mainnet.");
  jabAddressData(value);
  const payment = rawBytes(value.payment.hash, 28);
  const stake = value.stake ? rawBytes(value.stake.hash, 28) : null;
  const pointer=value.pointer?jabPointerBytes(value.pointer):null;
  const type = pointer?(value.payment.kind==="script"?5:4):stake ? (value.payment.kind === "script" ? 1 : 0) + (value.stake?.kind === "script" ? 2 : 0) : value.payment.kind === "script" ? 7 : 6;
  const bytes = new Uint8Array(pointer?29+pointer.length:stake ? 57 : 29);
  bytes[0] = (type << 4) | 1;
  bytes.set(payment, 1);
  if (stake) bytes.set(stake, 29);
  if(pointer)bytes.set(pointer,29);
  const address = bech32FromAddressBytes(bytes);
  if (!address) throw new Error("Invalid JOB address.");
  return address;
}
export function jabAddressFromBech32(address: string): JabAddress {
  const bytes = rawBytes(cardanoBech32ToHex(address));
  const type = bytes[0]! >> 4;
  if((bytes[0]!&15)===1&&(type===4||type===5)&&bytes.length>29)return {payment:{kind:type===5?"script":"key",hash:bytesToHex(bytes.subarray(1,29))},stake:null,pointer:jabPointerFromBytes(bytes.subarray(29))};
  if ((bytes[0]! & 15) !== 1 || ![0, 1, 2, 3, 6, 7].includes(type) || bytes.length !== (type < 4 ? 57 : 29)) throw new Error("Unsupported JOB mainnet address shape.");
  return { payment: { kind: [1, 3, 7].includes(type) ? "script" : "key", hash: bytesToHex(bytes.subarray(1, 29)) }, stake: type < 4 ? { kind: type >= 2 ? "script" : "key", hash: bytesToHex(bytes.subarray(29)) } : null };
}
export function jabWithdrawalData(value: JabWithdrawal): Data.Constr {
  return value.kind === "address" ? c(0, [jabAddressData(value.address)]) : c(1, [c(0, [rawBytes(value.policyId, 28), value.count])]);
}
export function jabWithdrawalDatumCbor(value: JabWithdrawal): string { return Data.toCBORHex(jabWithdrawalData(value)); }
export const jabRedeemer = { accept: () => c(0, [[]]), cancel: () => c(1, []) };

export function jabOrderAddressMatches(address: string, kind: "buy" | "offer"): boolean {
  if (kind !== "buy" && kind !== "offer") return false;
  try {
    const parsed = jabAddressFromBech32(address);
    return parsed.payment.kind === "script" && parsed.payment.hash === (kind === "buy" ? JAB_INSTANT_BUY_HASH : JAB_OFFER_HASH);
  } catch { return false; }
}
/** A treasury is valid only at the deployed script and one of its script stakes. */
export function jabTreasuryAddressIsValid(address: string): boolean {
  try {
    const parsed = jabAddressFromBech32(address);
    return parsed.payment.kind === "script" && parsed.payment.hash === JAB_TREASURY_HASH && parsed.stake?.kind === "script" && JAB_STAKE_HASHES.includes(parsed.stake.hash);
  } catch { return false; }
}

function validatedCommon(datum: JabInstantBuyDatum): JabInstantBuyDatum {
  const royalty = datum.royalty ? c(0, [c(0, [datum.royalty.bps, jabWithdrawalData(datum.royalty.withdrawal)])]) : c(1, []);
  const parsed = parseJabInstantBuyDatum(c(0, [jabAddressData(datum.seller), jabWithdrawalData(datum.listingMarket), datum.listingAffiliate ? c(0, [jabWithdrawalData(datum.listingAffiliate)]) : c(1, []), datum.price, royalty]));
  if (!parsed) throw new Error("Unsupported JOB V2 datum.");
  return parsed;
}
function basePlan(datum: JabInstantBuyDatum): { provisionBase: bigint; royaltyLovelace: bigint; sellerNet: bigint; provisions: JabTreasuryPayment[]; treasuryLovelace: bigint } {
  const d = validatedCommon(datum);
  if (d.price <= 1_000_000n) throw new Error("JOB price must exceed 1 ADA.");
  const provisionBase = d.price * 250n / BPS;
  const provisions: JabTreasuryPayment[] = [];
  const address = jabAddressToBech32({ payment: { kind: "script", hash: JAB_TREASURY_HASH }, stake: { kind: "script", hash: JAB_STAKE_HASHES[0]! } });
  const add = (withdrawal: JabWithdrawal, lovelace: bigint, royalty = false) => {
    if (lovelace <= 0n) throw new Error("JOB provision must be positive.");
    const datumCbor = jabWithdrawalDatumCbor(withdrawal);
    const previous = provisions.find((entry) => entry.datumCbor === datumCbor);
    if (previous) {
      previous.lovelace += lovelace;
      if (royalty) previous.royaltyLovelace += lovelace;
      else previous.venueFeeLovelace += lovelace;
    } else provisions.push({ withdrawal, datumCbor, address, lovelace, venueFeeLovelace: royalty ? 0n : lovelace, royaltyLovelace: royalty ? lovelace : 0n });
  };
  const job = provisionBase * 1_000n / BPS;
  add({ kind: "token", policyId: JAB_TREASURY_POLICY, count: 5n }, job < 100_000n ? 100_000n : job);
  add(d.listingMarket, provisionBase * 2_000n / BPS);
  if (d.listingAffiliate) add(d.listingAffiliate, provisionBase * 2_000n / BPS);
  let royaltyLovelace = 0n;
  if (d.royalty) {
    const royalty = d.price * d.royalty.bps / BPS;
    if (royalty <= 0n || d.price < royalty + provisionBase) throw new Error("JOB royalty exceeds the available price.");
    const withdrawal = d.royalty.withdrawal;
    if (!(withdrawal.kind === "address" && withdrawal.address.payment.kind === d.seller.payment.kind && withdrawal.address.payment.hash === d.seller.payment.hash)) {
      royaltyLovelace = royalty;
      add(withdrawal, royalty, true);
    }
  }
  return { provisionBase, royaltyLovelace, sellerNet: d.price - provisionBase - royaltyLovelace, provisions, treasuryLovelace: provisions.reduce((sum, entry) => sum + entry.lovelace, 0n) };
}
function lockedADA(amount: bigint): void {
  if (typeof amount !== "bigint" || amount < 0n || amount > 0xffffffffffffffffn) throw new Error("Invalid JOB input lovelace.");
}
function oneNFT(assets: readonly JabAsset[]): { policyId: string; assetName: string } {
  if (assets.length !== 1) throw new Error("JOB buy requires one NFT and does not support bundles.");
  const item = assets[0]!;
  if (!unitPattern.test(item.unit) || (item.quantity !== "1" && item.quantity !== 1n)) throw new Error("JOB buy requires exactly one live NFT.");
  return { policyId: item.unit.slice(0, 56), assetName: item.unit.slice(56) };
}
export function planJabBuy(opts: { datum: JabInstantBuyDatum; inputLovelace: bigint; inputAssets: readonly JabAsset[]; network?: string }): JabSettlementPlan {
  lockedADA(opts.inputLovelace);
  const base = basePlan(opts.datum);
  const sellerLovelace = base.sellerNet + opts.inputLovelace;
  if (sellerLovelace > 0xffffffffffffffffn) throw new Error("JOB seller output exceeds the ledger coin range.");
  return { kind: "buy", price: opts.datum.price, inputLovelace: opts.inputLovelace, asset: oneNFT(opts.inputAssets), sellerAddress: jabAddressToBech32(opts.datum.seller, opts.network), sellerLovelace, offerorAddress: null, offerorLovelace: 0n, provisionBase: base.provisionBase, royaltyLovelace: base.royaltyLovelace, treasuryLovelace: base.treasuryLovelace, provisions: base.provisions, buyerPaymentLovelace: sellerLovelace + base.treasuryLovelace - opts.inputLovelace };
}
export function planJabAcceptOffer(opts: { datum: JabOfferDatum; inputLovelace: bigint; inputAssets: readonly JabAsset[]; selectedAsset: { policyId: string; assetName: string }; walletSellerAddress: string; network?: string }): JabSettlementPlan {
  lockedADA(opts.inputLovelace);
  const d = opts.datum;
  if (opts.inputAssets.length !== 0) throw new Error("JOB offers containing native assets are unsupported.");
  if (opts.inputLovelace < d.price) throw new Error("JOB offer does not contain its offered price.");
  const unit = opts.selectedAsset.policyId + opts.selectedAsset.assetName;
  if (!unitPattern.test(unit) || !hashPattern.test(opts.selectedAsset.policyId) || d.wanted.policyId !== opts.selectedAsset.policyId || (d.wanted.kind !== "asset" && d.wanted.kind !== "collection") || (d.wanted.kind === "asset" && d.wanted.assetName !== opts.selectedAsset.assetName)) throw new Error("NFT does not satisfy this JOB offer.");
  const seller = jabAddressFromBech32(opts.walletSellerAddress);
  if (seller.payment.kind !== "key") throw new Error("JOB offer fulfillment requires a payment-key wallet NFT.");
  // The deployed Offer applies its self-royalty comparison to the offeror,
  // although it does not constrain seller proceeds. Our plan independently does.
  const base = basePlan({ ...d, seller: d.offeror });
  const sellerLovelace = d.price - base.treasuryLovelace;
  if (sellerLovelace <= 0n) throw new Error("JOB offer fees exceed the offered price.");
  return { kind: "acceptOffer", price: d.price, inputLovelace: opts.inputLovelace, asset: { ...opts.selectedAsset }, sellerAddress: jabAddressToBech32(seller, opts.network), sellerLovelace, offerorAddress: jabAddressToBech32(d.offeror, opts.network), offerorLovelace: opts.inputLovelace - d.price, provisionBase: base.provisionBase, royaltyLovelace: base.royaltyLovelace, treasuryLovelace: base.treasuryLovelace, provisions: base.provisions, buyerPaymentLovelace: 0n };
}

export { basePlan as jabEconomicPlan };
