import { CBOR, Data } from "@evolution-sdk/evolution";
import { blake2b } from "@noble/hashes/blake2.js";
import { cardanoBech32ToHex } from "./address.ts";
import { bytesToHex, hexToBytes } from "./hex.ts";
import { bech32FromAddressBytes } from "./scripts.ts";
import { authenticateDatum } from "./datum-witness.ts";

/**
 * Independent ABI/math for TokenRiot/token-riot-contracts at
 * 9b10c035bd9f672d8a171c3a15b66aecdb6cea84, SwapContract, ReducedFunctions and
 * ReferenceDataType. Time/address helpers are pinned by its cabal.project to
 * logicalmechanism/useful-funcs 728851d70938b712817c6b93ee544e54e0703171.
 * Parsing/planning grants no profile capability or authority to create orders.
 */
export const TOKENRIOT_MARKET_HASH = "387756888f0016dbcdf5a1d77816aca87e666002075cf2221a612cbf";
export const TOKENRIOT_CONFIG_HASH = "15b6269723881b5ab53ffaccbd142dbec125cde76abf7fc0ba70f534";
export const TOKENRIOT_CONFIG_POLICY = "c1ed161e1c4259b24231e972a84a93a73c44009e5088af3b3f1d8c28";
export const TOKENRIOT_CONFIG_NAME = "546f6b656e52696f742e696f";
export const TOKENRIOT_CONFIG_UNIT = TOKENRIOT_CONFIG_POLICY + TOKENRIOT_CONFIG_NAME;

export type TokenRiotPayTo = { payment: string; stake: string };
export type TokenRiotPayment = { policyId: string; assetName: string; amount: bigint; anyToken: bigint };
export type TokenRiotTime = { start: bigint; end: bigint };
/** Ledger validity is [from, until), in milliseconds, with a finite upper bound. */
export type TokenRiotValidity = { from: bigint; until: bigint };
export type TokenRiotRef = { txHash: string; index: number };
export type TokenRiotRoyalty = { recipient: TokenRiotPayTo; lovelace: bigint };
export type TokenRiotAsk = { kind: "ask"; owner: TokenRiotPayTo; payment: TokenRiotPayment; time: TokenRiotTime; royalties: TokenRiotRoyalty[] };
export type TokenRiotOffer = { kind: "offer"; owner: TokenRiotPayTo; payment: TokenRiotPayment; target: TokenRiotRef; flag: bigint };
export type TokenRiotDatum = TokenRiotAsk | TokenRiotOffer;
export type TokenRiotConfig = {
  cashier: TokenRiotPayTo;
  /** ADA service fee is max(price / divisor, flat fee), using integer division. */
  serviceDivisor: bigint;
  serviceFee: bigint;
  cancellationFee: bigint;
  signers: string[];
  threshold: bigint;
  hotKey: string;
  poolId: string;
  reward: TokenRiotPayTo;
};
export type TokenRiotAsset = { unit: string; quantity: string | bigint };
export type TokenRiotInput = TokenRiotRef & {
  address: string;
  lovelace: string | bigint;
  assets: readonly TokenRiotAsset[];
  datumType: string;
  datumCbor: string;
  datumHash?: string;
};
export type TokenRiotAuthenticatedOrder = { input: TokenRiotInput; datum: TokenRiotDatum; datumCbor: string; datumHash: string };
export type TokenRiotAuthenticatedConfig = { input: TokenRiotInput; config: TokenRiotConfig; datumCbor: string; datumHash: string };
export type TokenRiotOutput = {
  address: string;
  lovelace: bigint;
  assets: readonly TokenRiotAsset[];
  label: "Seller" | "Collection royalties" | "Venue fee" | "NFT delivery" | "Order returned";
  /** ADA FlatRateRemove checks equality: minUTxO normalization cannot raise this leg. */
  exactLovelace: boolean;
};
export type TokenRiotPlan = {
  kind: "buy" | "unlist" | "cancelOffer" | "acceptOffer";
  requiredSigner: string;
  outputs: TokenRiotOutput[];
  spends: Array<{ ref: TokenRiotRef; redeemer: Data.Constr }>;
  configurationRef: TokenRiotRef | null;
  price: bigint;
  royaltyLovelace: bigint;
  venueFeeLovelace: bigint;
  escrowLovelace: bigint;
};

const max = 0xffffffffffffffffn;
const hash28 = /^[0-9a-f]{56}$/;
const hash32 = /^[0-9a-f]{64}$/;
const unitPattern = /^[0-9a-f]{56}(?:[0-9a-f]{2}){0,32}$/;
const c = (index: number, fields: Data.Data[]) => new Data.Constr({ index: BigInt(index), fields });
const rawBytes = (value: string) => value === "" ? new Uint8Array() : hexToBytes(value);
function fields(value: Data.Data | undefined, index: number, size: number): readonly Data.Data[] | null {
  return value instanceof Data.Constr && value.index === BigInt(index) && value.fields.length === size ? value.fields : null;
}
function bytes(value: Data.Data | undefined, min: number, size: number): string | null {
  return value instanceof Uint8Array && value.length >= min && value.length <= size ? bytesToHex(value) : null;
}
function integer(value: Data.Data | undefined, minimum = 0n): bigint | null {
  return typeof value === "bigint" && value >= minimum && value <= max ? value : null;
}
function payTo(value: Data.Data | undefined): TokenRiotPayTo | null {
  const f = fields(value, 0, 2);
  if (!f) return null;
  const payment = bytes(f[0], 28, 28), stake = bytes(f[1], 0, 28);
  return payment && stake !== null && (stake === "" || stake.length === 56) ? { payment, stake } : null;
}
function payment(value: Data.Data | undefined): TokenRiotPayment | null {
  const f = fields(value, 0, 4);
  if (!f) return null;
  const policyId = bytes(f[0], 0, 28), assetName = bytes(f[1], 0, 32), amount = integer(f[2]), anyToken = integer(f[3]);
  if (policyId === null || (policyId !== "" && policyId.length !== 56) || assetName === null || (policyId === "" && assetName !== "") || amount === null || anyToken === null) return null;
  return { policyId, assetName, amount, anyToken };
}
function time(value: Data.Data | undefined): TokenRiotTime | null {
  const f = fields(value, 0, 2);
  if (!f) return null;
  const start = integer(f[0]), end = integer(f[1]);
  return start !== null && end !== null && start <= end ? { start, end } : null;
}
function ref(value: Data.Data | undefined): TokenRiotRef | null {
  const f = fields(value, 0, 2);
  if (!f) return null;
  const txHash = bytes(f[0], 32, 32), index = integer(f[1]);
  return txHash && index !== null && index <= 0xffffffffn ? { txHash, index: Number(index) } : null;
}
function rawData(raw: unknown): Data.Data | null {
  if (typeof raw !== "string" || !/^(?:[a-f0-9]{2}){1,32768}$/i.test(raw)) return null;
  try {
    const captured = CBOR.fromCBORHexWithFormat(raw);
    if (CBOR.toCBORHexWithFormat(captured.value, captured.format) !== raw.toLowerCase()) return null;
    return Data.fromCBORHex(raw);
  } catch { return null; }
}
function validRef(value: TokenRiotRef): boolean {
  return hash32.test(value.txHash) && Number.isInteger(value.index) && value.index >= 0 && value.index <= 0xffffffff;
}
function refData(value: TokenRiotRef): Data.Constr {
  if (!validRef(value)) throw new Error("Invalid Token Riot output reference.");
  return c(0, [hexToBytes(value.txHash), BigInt(value.index)]);
}
function sameRef(a: TokenRiotRef, b: TokenRiotRef): boolean { return a.txHash === b.txHash && a.index === b.index; }

export function parseTokenRiotDatum(data: Data.Data): TokenRiotDatum | null {
  if (!(data instanceof Data.Constr) || (data.index !== 0n && data.index !== 2n) || data.fields.length !== 4) return null;
  const f = data.fields, owner = payTo(f[0]);
  if (!owner) return null;
  if (data.index === 2n) {
    const target = ref(f[1]), flags = fields(f[2], 0, 1), flag = flags && integer(flags[0]), pd = payment(f[3]);
    return target && flag !== null && pd ? { kind: "offer", owner, target, flag, payment: pd } : null;
  }
  const pd = payment(f[1]), td = time(f[2]), royalty = fields(f[3], 0, 2);
  if (!pd || !td || !royalty || !Array.isArray(royalty[0]) || !Array.isArray(royalty[1]) || royalty[0].length !== royalty[1].length || royalty[0].length > 32) return null;
  const royalties: TokenRiotRoyalty[] = [];
  const recipients = new Set<string>();
  for (let i = 0; i < royalty[0].length; i++) {
    const recipient = payTo(royalty[0][i]), lovelace = integer(royalty[1][i], 1n);
    if (!recipient || lovelace === null) return null;
    const id = recipient.payment + ":" + recipient.stake;
    if (recipients.has(id)) return null;
    recipients.add(id);
    royalties.push({ recipient, lovelace });
  }
  return { kind: "ask", owner, payment: pd, time: td, royalties };
}
export function decodeTokenRiotDatum(raw: unknown): TokenRiotDatum | null {
  const parsed = rawData(raw);
  return parsed === null ? null : parseTokenRiotDatum(parsed);
}
export function parseTokenRiotConfig(data: Data.Data): TokenRiotConfig | null {
  const f = fields(data, 0, 4);
  if (!f) return null;
  const cashier = payTo(f[0]), fee = fields(f[1], 0, 3), signing = fields(f[2], 0, 3), pool = fields(f[3], 0, 3);
  if (!cashier || !fee || !signing || !pool || !Array.isArray(signing[0]) || signing[0].length > 32) return null;
  const serviceDivisor = integer(fee[0], 1n), serviceFee = integer(fee[1]), cancellationFee = integer(fee[2]);
  const signers: string[] = [];
  for (const value of signing[0]) { const key = bytes(value, 28, 28); if (!key) return null; signers.push(key); }
  const threshold = integer(signing[1], 1n), hotKey = bytes(signing[2], 28, 28);
  const poolId = bytes(pool[0], 28, 28), rewardPayment = bytes(pool[1], 28, 28), rewardStake = bytes(pool[2], 0, 28);
  if (serviceDivisor === null || serviceFee === null || cancellationFee === null || threshold === null || threshold > BigInt(signers.length) || new Set(signers).size !== signers.length || !hotKey || !poolId || !rewardPayment || rewardStake === null || (rewardStake !== "" && rewardStake.length !== 56)) return null;
  return { cashier, serviceDivisor, serviceFee, cancellationFee, signers, threshold, hotKey, poolId, reward: { payment: rewardPayment, stake: rewardStake } };
}
export function decodeTokenRiotConfig(raw: unknown): TokenRiotConfig | null {
  const parsed = rawData(raw);
  return parsed === null ? null : parseTokenRiotConfig(parsed);
}

export function tokenRiotPayToData(value: TokenRiotPayTo): Data.Constr {
  if (!hash28.test(value.payment) || (value.stake !== "" && !hash28.test(value.stake))) throw new Error("Invalid Token Riot payment/stake key.");
  return c(0, [rawBytes(value.payment), rawBytes(value.stake)]);
}
export function tokenRiotPayToAddress(value: TokenRiotPayTo, network = "mainnet"): string {
  if (network !== "mainnet") throw new Error("Token Riot deployment is verified only for mainnet.");
  tokenRiotPayToData(value);
  const b = new Uint8Array(value.stake === "" ? 29 : 57);
  b[0] = value.stake === "" ? 0x61 : 0x01;
  b.set(hexToBytes(value.payment), 1);
  if (value.stake !== "") b.set(hexToBytes(value.stake), 29);
  const address = bech32FromAddressBytes(b);
  if (!address) throw new Error("Invalid Token Riot payout address.");
  return address;
}
export function tokenRiotPayToFromAddress(address: string): TokenRiotPayTo {
  const raw = hexToBytes(cardanoBech32ToHex(address)), kind = raw[0]! >> 4;
  if ((raw[0]! & 15) !== 1 || (kind !== 0 && kind !== 6) || raw.length !== (kind === 0 ? 57 : 29)) throw new Error("Token Riot PayTo requires a mainnet key payment and optional key stake.");
  return { payment: bytesToHex(raw.subarray(1, 29)), stake: kind === 0 ? bytesToHex(raw.subarray(29)) : "" };
}
export function tokenRiotAddressMatches(address: string, hash = TOKENRIOT_MARKET_HASH): boolean {
  try {
    const b = hexToBytes(cardanoBech32ToHex(address)), kind = b[0]! >> 4;
    return (b[0]! & 15) === 1 && (kind === 1 || kind === 3 || kind === 7) && b.length === (kind === 7 ? 29 : 57) && bytesToHex(b.subarray(1, 29)) === hash;
  } catch { return false; }
}

function coin(value: string | bigint): bigint {
  if (typeof value !== "bigint" && !/^(?:0|[1-9][0-9]*)$/.test(value)) throw new Error("Invalid Token Riot value quantity.");
  const n = BigInt(value);
  if (n < 0n || n > max) throw new Error("Token Riot value exceeds the ledger range.");
  return n;
}
export function authenticateTokenRiotInput(input: TokenRiotInput, scriptHash: string, network: string): { data: Data.Data; datumCbor: string; datumHash: string } {
  if (network !== "mainnet" || !validRef(input) || !tokenRiotAddressMatches(input.address, scriptHash) || input.datumType !== "inline") throw new Error("Invalid Token Riot deployment, reference or inline datum input.");
  coin(input.lovelace);
  const seen = new Set<string>();
  for (const asset of input.assets) {
    if (!unitPattern.test(asset.unit) || coin(asset.quantity) === 0n || seen.has(asset.unit)) throw new Error("Invalid or duplicate Token Riot input asset.");
    seen.add(asset.unit);
  }
  if (typeof input.datumCbor !== "string" || !/^(?:[a-f0-9]{2}){1,32768}$/i.test(input.datumCbor)) throw new Error("Raw Token Riot datum CBOR is required.");
  const datumHash = bytesToHex(blake2b(hexToBytes(input.datumCbor), { dkLen: 32 }));
  if (input.datumHash !== undefined && (!hash32.test(input.datumHash) || input.datumHash !== datumHash)) throw new Error("Token Riot datum hash mismatch.");
  const authenticated = authenticateDatum(input.datumCbor, datumHash);
  return { data: authenticated.data, datumCbor: authenticated.cbor, datumHash };
}
export function authenticateTokenRiotOrder(input: TokenRiotInput, network = "mainnet"): TokenRiotAuthenticatedOrder {
  const raw = authenticateTokenRiotInput(input, TOKENRIOT_MARKET_HASH, network), datum = parseTokenRiotDatum(raw.data);
  if (!datum) throw new Error("Unsupported Token Riot order datum.");
  return { input, datum, datumCbor: raw.datumCbor, datumHash: raw.datumHash };
}
/** Caller resolves this unspent NFT input afresh; a historical ref is not fee authority. */
export function authenticateTokenRiotConfig(input: TokenRiotInput, network = "mainnet"): TokenRiotAuthenticatedConfig {
  const raw = authenticateTokenRiotInput(input, TOKENRIOT_CONFIG_HASH, network);
  if (input.assets.length !== 1 || input.assets[0]!.unit !== TOKENRIOT_CONFIG_UNIT || coin(input.assets[0]!.quantity) !== 1n) throw new Error("Token Riot configuration requires its unique deployed NFT.");
  const config = parseTokenRiotConfig(raw.data);
  if (!config) throw new Error("Unsupported Token Riot configuration datum.");
  return { input, config, datumCbor: raw.datumCbor, datumHash: raw.datumHash };
}

export function tokenRiotOutsideTimeLock(lock: TokenRiotTime, validity: TokenRiotValidity): boolean {
  if (integer(lock.start) === null || integer(lock.end) === null || lock.start > lock.end || integer(validity.from) === null || integer(validity.until) === null || validity.from >= validity.until) throw new Error("Invalid Token Riot time or finite validity range.");
  return validity.until <= lock.start || validity.from > lock.end;
}
/** The deployed validator counts every inline-datum spending input, including wallet inputs. */
export function assertTokenRiotInputComposition(inputs: readonly { address: string; datumType?: string }[], address: string, count: 1 | 2): void {
  const inline = inputs.filter(input => input.datumType === "inline");
  if (!tokenRiotAddressMatches(address) || inline.length !== count || inline.some(input => input.address !== address)) throw new Error("Token Riot requires its exact number of inline inputs at the same full script address.");
}
export const tokenRiotRedeemer = {
  remove: () => c(0, []),
  buy: (buyer: TokenRiotPayTo, specificToken = "") => {
    if (!/^(?:[a-f0-9]{2}){0,32}$/.test(specificToken)) throw new Error("Invalid Token Riot payment token name.");
    return c(6, [tokenRiotPayToData(buyer), c(0, [rawBytes(specificToken)])]);
  },
  acceptOffer: (offer: TokenRiotRef) => c(7, [refData(offer)]),
  completeOffer: () => c(4, []),
};
export type TokenRiotRedeemer = { kind: "remove" } | { kind: "buy"; buyer: TokenRiotPayTo; specificToken: string } | { kind: "acceptOffer"; offer: TokenRiotRef } | { kind: "completeOffer" };
export function parseTokenRiotRedeemer(data: Data.Data): TokenRiotRedeemer | null {
  if (fields(data, 0, 0)) return { kind: "remove" };
  if (fields(data, 4, 0)) return { kind: "completeOffer" };
  const offer = fields(data, 7, 1);
  if (offer) { const out = ref(offer[0]); return out ? { kind: "acceptOffer", offer: out } : null; }
  const buy = fields(data, 6, 2), specific = buy && fields(buy[1], 0, 1), buyer = buy && payTo(buy[0]);
  const specificToken = specific ? bytes(specific[0], 0, 32) : null;
  return buyer && specificToken !== null ? { kind: "buy", buyer, specificToken } : null;
}
export function decodeTokenRiotRedeemer(raw: unknown): TokenRiotRedeemer | null {
  const data = rawData(raw);
  return data === null ? null : parseTokenRiotRedeemer(data);
}

function oneNFT(input: TokenRiotInput): string {
  if (input.assets.length !== 1 || coin(input.assets[0]!.quantity) !== 1n) throw new Error("Token Riot requires exactly one NFT; bundles are unsupported.");
  return input.assets[0]!.unit;
}
function ordinaryADA(pd: TokenRiotPayment, positive = true): void {
  if (pd.policyId !== "" || pd.assetName !== "" || pd.anyToken !== 0n || (positive && pd.amount === 0n)) throw new Error("Only explicit positive ADA Token Riot asks are supported.");
}
function outside(ask: TokenRiotAsk, validity: TokenRiotValidity): void {
  if (!tokenRiotOutsideTimeLock(ask.time, validity)) throw new Error("Token Riot order is timelocked for this validity range.");
}
function output(address: string, lovelace: bigint, assets: readonly TokenRiotAsset[], label: TokenRiotOutput["label"], exactLovelace = false): TokenRiotOutput {
  coin(lovelace);
  return { address, lovelace, assets, label, exactLovelace };
}
function service(config: TokenRiotConfig, price?: bigint): bigint {
  const percentage = price === undefined ? 0n : price / config.serviceDivisor;
  return percentage > config.serviceFee ? percentage : config.serviceFee;
}

export function planTokenRiotBuy(opts: { order: TokenRiotInput; configuration: TokenRiotInput; buyerAddress: string; validity: TokenRiotValidity; network?: string }): TokenRiotPlan {
  const order = authenticateTokenRiotOrder(opts.order, opts.network), reference = authenticateTokenRiotConfig(opts.configuration, opts.network);
  if (order.datum.kind !== "ask") throw new Error("Token Riot buy requires a Swappable ask.");
  const d = order.datum, buyer = tokenRiotPayToFromAddress(opts.buyerAddress);
  if (buyer.payment === d.owner.payment) throw new Error("Token Riot owners cannot buy their own listing.");
  ordinaryADA(d.payment); outside(d, opts.validity); oneNFT(opts.order);
  const price = d.payment.amount, fee = service(reference.config, price), escrow = coin(opts.order.lovelace);
  const royalties = d.royalties.map(r => output(tokenRiotPayToAddress(r.recipient), r.lovelace, [], "Collection royalties"));
  const totalRoyalty = royalties.reduce((sum, r) => sum + r.lovelace, 0n);
  coin(price + fee + totalRoyalty);
  return { kind: "buy", requiredSigner: buyer.payment, outputs: [output(tokenRiotPayToAddress(d.owner), price, [], "Seller", true), output(tokenRiotPayToAddress(buyer), escrow, opts.order.assets, "NFT delivery"), output(tokenRiotPayToAddress(reference.config.cashier), fee, [], "Venue fee"), ...royalties], spends: [{ ref: { txHash: opts.order.txHash, index: opts.order.index }, redeemer: tokenRiotRedeemer.buy(buyer) }], configurationRef: { txHash: opts.configuration.txHash, index: opts.configuration.index }, price, royaltyLovelace: totalRoyalty, venueFeeLovelace: fee, escrowLovelace: escrow };
}
export function planTokenRiotRemove(opts: { order: TokenRiotInput; walletAddress: string; validity: TokenRiotValidity; network?: string }): TokenRiotPlan {
  const order = authenticateTokenRiotOrder(opts.order, opts.network), wallet = tokenRiotPayToFromAddress(opts.walletAddress), d = order.datum;
  if (wallet.payment !== d.owner.payment) throw new Error("Token Riot removal requires the datum owner's payment key.");
  if (d.kind === "ask") { oneNFT(opts.order); outside(d, opts.validity); }
  else if (opts.order.assets.length !== 0) throw new Error("Token Riot asset-bearing offers are unsupported.");
  const escrow = coin(opts.order.lovelace);
  return { kind: d.kind === "ask" ? "unlist" : "cancelOffer", requiredSigner: d.owner.payment, outputs: [output(tokenRiotPayToAddress(d.owner), escrow, opts.order.assets, "Order returned")], spends: [{ ref: { txHash: opts.order.txHash, index: opts.order.index }, redeemer: tokenRiotRedeemer.remove() }], configurationRef: null, price: 0n, royaltyLovelace: 0n, venueFeeLovelace: 0n, escrowLovelace: escrow };
}
/**
 * C7+C4 requires an existing listed ask and its specifically bound offer. It
 * returns each complete input Value and charges the configuration's flat fee.
 * This compatibility planner admits ADA-only offered Values. The generic
 * Value offer planner and exact-program acceptance cover native amounts.
 */
export function planTokenRiotAcceptOffer(opts: { ask: TokenRiotInput; offer: TokenRiotInput; configuration: TokenRiotInput; walletAddress: string; validity: TokenRiotValidity; network?: string }): TokenRiotPlan {
  const ask = authenticateTokenRiotOrder(opts.ask, opts.network), offer = authenticateTokenRiotOrder(opts.offer, opts.network), reference = authenticateTokenRiotConfig(opts.configuration, opts.network);
  if (ask.datum.kind !== "ask" || offer.datum.kind !== "offer" || opts.ask.address !== opts.offer.address || sameRef(opts.ask, opts.offer) || !sameRef(offer.datum.target, opts.ask) || offer.datum.flag === 0n) throw new Error("Token Riot offer must bind this exact live ask and remove to the offeror's wallet.");
  const seller = tokenRiotPayToFromAddress(opts.walletAddress), d = ask.datum, bid = offer.datum;
  if (seller.payment !== d.owner.payment || seller.payment === bid.owner.payment) throw new Error("Token Riot offer requires its distinct ask owner's signature.");
  oneNFT(opts.ask); ordinaryADA(bid.payment, false); outside(d, opts.validity);
  if (opts.offer.assets.length !== 0 || coin(opts.offer.lovelace) === 0n) throw new Error("Only positive ADA Token Riot offers are supported.");
  const price = coin(opts.offer.lovelace), escrow = coin(opts.ask.lovelace), fee = service(reference.config);
  return { kind: "acceptOffer", requiredSigner: seller.payment, outputs: [output(tokenRiotPayToAddress(d.owner), price, [], "Seller"), output(tokenRiotPayToAddress(bid.owner), escrow, opts.ask.assets, "NFT delivery"), output(tokenRiotPayToAddress(reference.config.cashier), fee, [], "Venue fee")], spends: [{ ref: { txHash: opts.ask.txHash, index: opts.ask.index }, redeemer: tokenRiotRedeemer.acceptOffer(opts.offer) }, { ref: { txHash: opts.offer.txHash, index: opts.offer.index }, redeemer: tokenRiotRedeemer.completeOffer() }], configurationRef: { txHash: opts.configuration.txHash, index: opts.configuration.index }, price, royaltyLovelace: 0n, venueFeeLovelace: fee, escrowLovelace: escrow + price };
}
