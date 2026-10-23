import { Address, Assets, ScriptHash, TransactionHash, type UTxO } from "@evolution-sdk/evolution";
import { blake2b } from "@noble/hashes/blake2.js";
import { marketProfileById, type MarketOrderManifest, type MarketOrderValue, type MarketPaymentSelection } from "@aggro/types";
import { authenticateDatum } from "./datum-witness.ts";
import { rawInlineDatum } from "./public-provider.ts";
import { bytesToHex, hexToBytes } from "./hex.ts";

export const MARKET_WORD64_MAX = 0xffffffffffffffffn;
export const MARKET_AGGREGATE_MAX = 256n * MARKET_WORD64_MAX;
const unitPattern = /^[a-f0-9]{56}(?:[a-f0-9]{2}){0,32}$/;
const policyPattern = /^[a-f0-9]{56}$/;
type Amounts = Map<string, bigint>;

export function marketRawQuantity(raw: string, positive = false, maximum = MARKET_WORD64_MAX): bigint {
  if (!/^(0|[1-9][0-9]{0,23})$/.test(raw)) throw new Error("Market quantities must be canonical decimal strings.");
  const amount = BigInt(raw);
  if (amount > maximum || positive && amount === 0n) throw new Error("Market quantity is outside its ledger range.");
  return amount;
}

function assetAmounts(assets: readonly { unit: string; quantity: string }[], maximum = MARKET_WORD64_MAX): Amounts {
  if (assets.length > 256) throw new Error("Market asset list exceeds its bound.");
  const value: Amounts = new Map();
  for (const [index, asset] of assets.entries()) {
    if (!unitPattern.test(asset.unit) || index > 0 && assets[index - 1]!.unit >= asset.unit) throw new Error("Market units must be canonical, unique and sorted.");
    value.set(asset.unit, marketRawQuantity(asset.quantity, true, maximum));
  }
  return value;
}

function amounts(value: MarketOrderValue, maximum = MARKET_WORD64_MAX): Amounts {
  const result = assetAmounts(value.assets ?? [], maximum);
  result.set("", marketRawQuantity(value.lovelace));
  return result;
}

function add(into: Amounts, value: Amounts): void {
  for (const [unit, quantity] of value) into.set(unit, (into.get(unit) ?? 0n) + quantity);
}

function equal(left: Amounts, right: Amounts, includeAda: boolean): boolean {
  return [...new Set([...left.keys(), ...right.keys()])].every(unit => !includeAda && unit === "" || (left.get(unit) ?? 0n) === (right.get(unit) ?? 0n));
}

function fullAddress(raw: string, network: MarketOrderManifest["network"]): Address.Address {
  const address = Address.fromBech32(raw);
  if (raw !== raw.toLowerCase() || address.networkId !== (network === "mainnet" ? 1 : 0)) throw new Error("Market address is on a different network.");
  return address;
}

export function canonicalMarketOrderId(profile: string, ref: { txHash: string; index: number }): string {
  if (!/^[a-z][a-z0-9-]{0,63}$/.test(profile) || !/^[a-f0-9]{64}$/.test(ref.txHash) || !Number.isSafeInteger(ref.index) || ref.index < 0 || ref.index > 65535) throw new Error("Invalid canonical market order identity.");
  return `${profile}:${ref.txHash}#${ref.index}`;
}

/** Stable wire identity without normalizing full addresses or raw quantities. */
export function marketOrderManifestKey(order: MarketOrderManifest): string {
  const assets = (rows: MarketOrderValue["assets"]) => (rows ?? []).map(a => [a.unit, a.quantity]);
  const value = (v: MarketOrderValue) => [v.lovelace, assets(v.assets)];
  return JSON.stringify([order.version, order.orderId, order.network, order.profile, [order.source.ref.txHash, order.source.ref.index, order.source.address, order.source.datumHash, value(order.source.value)], order.makerAuthority, order.refundAddress, assets(order.offered), order.obligations.map(p => [p.payoutIndex, p.address, value(p.exact), (p.wildcards ?? []).map(w => [w.policyId, w.quantity])]), order.sourceAllocations?.map(p => [p.role, p.address ?? "", value(p.value)]) ?? null, order.walletFunding?.map(p => [p.address,value(p.value)]) ?? null]);
}

/** Structure and arithmetic only; live source and protocol checks remain mandatory. */
export function assertMarketOrderManifest(order: MarketOrderManifest): void {
  const profile = marketProfileById(order.profile);
  if (order.version !== 1 || !["mainnet", "preprod", "preview"].includes(order.network) || order.orderId !== canonicalMarketOrderId(order.profile, order.source.ref) || !/^[a-f0-9]{64}$/.test(order.source.datumHash) || !profile || profile.network !== order.network) throw new Error("Market order source identity differs.");
  const address = fullAddress(order.source.address, order.network);
  if (address.paymentCredential._tag !== "ScriptHash" || ScriptHash.toHex(address.paymentCredential) !== profile.paymentHash || !policyPattern.test(order.makerAuthority)) throw new Error("Market deployment or maker authority differs.");
  fullAddress(order.refundAddress, order.network);
  const source = amounts(order.source.value), offered = assetAmounts(order.offered, order.walletFunding?.length ? MARKET_AGGREGATE_MAX : MARKET_WORD64_MAX);
  if (source.get("")! <= 0n || order.obligations.length > 80 || (order.sourceAllocations?.length ?? 0) > 80) throw new Error("Invalid complete market source Value or row count.");
  const funding: Amounts = new Map(), fundingAddresses = new Set<string>();
  if ((order.walletFunding?.length ?? 0) > 80 || order.walletFunding?.length && !order.sourceAllocations) throw new Error("Wallet supplementation requires complete source allocations.");
  for (const row of order.walletFunding ?? []) {
    const value = amounts(row.value, MARKET_AGGREGATE_MAX), address = fullAddress(row.address,order.network);
    if (address.paymentCredential._tag !== "KeyHash" || fundingAddresses.has(row.address) || value.get("") !== 0n || ![...value.values()].some(q=>q>0n)) throw new Error("Invalid explicit wallet native supplementation.");
    fundingAddresses.add(row.address);add(funding,value);
  }
  for (const [unit, quantity] of offered) if ((source.get(unit) ?? 0n) + (funding.get(unit) ?? 0n) < quantity) throw new Error("Offered quantity is absent from its source.");
  for (const [index, row] of order.obligations.entries()) {
    fullAddress(row.address, order.network);
    const exact = amounts(row.exact, MARKET_AGGREGATE_MAX), wildcards = row.wildcards ?? [];
    if (row.payoutIndex !== index || wildcards.length > 256 || ![...exact.values()].some(q => q > 0n) && !wildcards.length) throw new Error("Invalid indexed market payout.");
    for (const [j, wildcard] of wildcards.entries()) {
      if (!policyPattern.test(wildcard.policyId) || j > 0 && wildcards[j - 1]!.policyId >= wildcard.policyId) throw new Error("Wildcard policies must be canonical, unique and sorted.");
      marketRawQuantity(wildcard.quantity, true, MARKET_AGGREGATE_MAX);
    }
  }
  if (!order.sourceAllocations) return;
  const allocated: Amounts = new Map(), received: Amounts = new Map();
  for (const row of order.sourceAllocations) {
    const value = amounts(row.value);
    if (![...value.values()].some(q => q > 0n)) throw new Error("Empty market source allocation.");
    if (row.role === "burn") {
      if (row.address || value.get("") !== 0n) throw new Error("Market burns cannot name a recipient or burn ADA.");
    } else {
      if (!["taker", "maker", "protocol", "continuation"].includes(row.role) || !row.address || row.role === "maker" && row.address !== order.refundAddress) throw new Error("Invalid source allocation recipient.");
      fullAddress(row.address, order.network);
    }
    add(allocated, value);
    if (row.role === "taker") add(received, value);
  }
  add(received,funding);
  if (!equal(source, allocated, true) || !equal(offered, received, false)) throw new Error("Source allocations must partition the complete source and offered assets.");
}

/** Exact names and explicit wildcard quantities add; the source is never payment funding. */
export function resolveMarketOrderPayments(order: MarketOrderManifest, selections: readonly MarketPaymentSelection[] = []): Array<{ payoutIndex: number; address: string; value: MarketOrderValue }> {
  assertMarketOrderManifest(order);
  if (selections.length > 80 * 256) throw new Error("Market payment selections exceed their bound.");
  const chosen = new Map<string, Amounts>();
  for (const selection of selections) {
    const required = order.obligations[selection.payoutIndex]?.wildcards?.find(w => w.policyId === selection.policyId);
    const key = `${selection.payoutIndex}:${selection.policyId}`;
    if (!required || chosen.has(key) || !selection.assets.length) throw new Error("Selection does not identify a unique authenticated wildcard.");
    const value = assetAmounts(selection.assets, MARKET_AGGREGATE_MAX);
    if ([...value].some(([unit]) => unit.slice(0, 56) !== selection.policyId) || [...value.values()].reduce((a, b) => a + b, 0n) !== marketRawQuantity(required.quantity, true, MARKET_AGGREGATE_MAX)) throw new Error("Wildcard selection differs from its required policy or quantity.");
    chosen.set(key, value);
  }
  return order.obligations.map(row => {
    const value = amounts(row.exact, MARKET_AGGREGATE_MAX);
    for (const wildcard of row.wildcards ?? []) {
      const choice = chosen.get(`${row.payoutIndex}:${wildcard.policyId}`);
      if (!choice) throw new Error("Wildcard requires an explicit payment selection.");
      add(value, choice);
    }
    if ([...value.values()].some(q => q > MARKET_AGGREGATE_MAX)) throw new Error("Market payment exceeds the aggregate transaction bound.");
    return { payoutIndex: row.payoutIndex, address: row.address, value: { lovelace: value.get("")!.toString(), assets: [...value].filter(([unit]) => unit !== "").sort(([a], [b]) => a.localeCompare(b)).map(([unit, quantity]) => ({ unit, quantity: quantity.toString() })) } };
  });
}

/** Physical outputs retain Word64 bounds even when a recipient total spans outputs. */
export function splitMarketOrderPayment(payment: { payoutIndex: number; address: string; value: MarketOrderValue }): Array<typeof payment> {
  if (!Number.isSafeInteger(payment.payoutIndex) || payment.payoutIndex < 0 || payment.payoutIndex >= 80 || payment.address !== payment.address.toLowerCase()) throw new Error("Invalid market payout identity.");
  Address.fromBech32(payment.address);
  const remaining = amounts(payment.value, MARKET_AGGREGATE_MAX), result: Array<typeof payment> = [];
  while ([...remaining.values()].some(q => q > 0n)) {
    if (result.length >= 256) throw new Error("Market payment needs too many ledger outputs.");
    const take = (unit: string) => { const q = remaining.get(unit) ?? 0n, taken = q > MARKET_WORD64_MAX ? MARKET_WORD64_MAX : q; remaining.set(unit, q - taken); return taken; };
    const lovelace = take("").toString(), assets = [...remaining.keys()].filter(unit => unit !== "").sort().map(unit => ({ unit, quantity: take(unit).toString() })).filter(a => a.quantity !== "0");
    result.push({ payoutIndex: payment.payoutIndex, address: payment.address, value: { lovelace, assets } });
  }
  if (!result.length) throw new Error("Empty market payment.");
  return result;
}

export function marketOrderAssets(value: MarketOrderValue): Assets.Assets {
  amounts(value);
  return (value.assets ?? []).reduce((out, a) => Assets.merge(out, Assets.fromHexStrings(a.unit.slice(0, 56), a.unit.slice(56), BigInt(a.quantity), 0n)), Assets.fromLovelace(BigInt(value.lovelace)));
}

export function marketOrderSource(source: UTxO.UTxO, datumCbor?: string): MarketOrderManifest["source"] {
  const inline = rawInlineDatum(source), hash = source.datumOption?._tag === "DatumHash" ? bytesToHex(source.datumOption.hash) : undefined;
  const cbor = inline?.cbor ?? datumCbor;
  if (!cbor || source.scriptRef || !source.datumOption) throw new Error("Market source requires original authenticated datum bytes.");
  const digest = bytesToHex(blake2b(hexToBytes(cbor), { dkLen: 32 }));
  authenticateDatum(cbor, hash ?? inline?.hash ?? digest);
  return { ref: { txHash: TransactionHash.toHex(source.transactionId), index: Number(source.index) }, address: Address.toBech32(source.address), datumHash: digest, value: { lovelace: Assets.lovelaceOf(source.assets).toString(), assets: Assets.getUnits(source.assets).filter(u => u !== "lovelace").sort().map(unit => ({ unit, quantity: Assets.getByUnit(source.assets, unit).toString() })) } };
}
