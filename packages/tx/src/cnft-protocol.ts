import { Address, CBOR, Data, KeyHash, ScriptHash } from "@evolution-sdk/evolution";
import { blake2b } from "@noble/hashes/blake2.js";
import { authenticateDatum } from "./datum-witness.ts";
import { bytesToHex, hexToBytes } from "./hex.ts";
import { addressFromPaymentStake, scriptAddressFromHash } from "./scripts.ts";
import { CNFT_MINT_PROGRAMS } from "./cnft-programs.ts";
import type { NetworkId } from "./network.ts";
import { MARKET_AGGREGATE_MAX,splitMarketOrderPayment } from "./market-order-manifest.ts";
import {approvedFeeAuthorizationKeys} from "./approved-release.ts";
import {legacyFeePolicy} from "./legacy-fee-policy.ts";
import type { LegacyAsset } from "./legacy-market.ts";

export const CNFT_HASHES = {
  "cnft-v1": "a27b0572bf383c751e13597a600538e465bf9f4eb2df497b15101b27",
  "cnft-v2": "483788748bd6129043bfc87fba9c0b5bc7e49b892efdc9dd783e3285",
  "cnft-v3-direct": "cb08fd2cf22dc45b23a7ff9c03468d94c93133606ba2abfdc833a76a",
  "cnft-v3-escrow": "8ea445f8c91b71a539d276d4fa6002ca2df1d9edac3ceff987d8c7b4",
  "cnft-v3-exchanger": "438a0728b3fa87565f2afd0d97e3eba82471d98da138cdffb5fe9121",
} as const;
export const CNFT_ACTIVITY_POLICY = "9902279d9e834859a5fca5b9a334d070aa1ae686be2f49407aae5ea9";
export const CNFT_INCOMPATIBLE_ACTIVITY_POLICY = "525da7e55559e091dd6ed93c115c4b7d53c6416bc7de07af9587daee";
export const CNFT_BID_POLICY = "4fabd1a31118d759505cd12102df5d0eef962afa29fa10706a31b408";
export const CNFT_ACTIVITY_NAME = "4143544956495459";
export const CNFT_FEE_KEY = "815f778a2ba10aa0fdc4acf1436e701f78d6f717361d4164c95dcfb7";
export const CNFT_EXCHANGER_CONFIG = {
  rateNumerator: 0n, rateDenominator: 1n, initialAmount: 1n,
  rewardUnit: "6cfbfedd8c8ea23d264f5ae3ef039217100c210bb66de8711f21c903434e4654",
  counterUnit: "7c56403af2c295e1ad1da9e51ad2ff70ed46c967c16fd2f7f12396d7494e444558",
  emergencyKey: "01e716578abae032d84503c03c6779b3458e1a467fbe324a8f878ad2",
} as const;
export type CnftProfile = keyof typeof CNFT_HASHES;
export type CnftValue = { lovelace: bigint; assets: LegacyAsset[] };
export type CnftPayout = { key: string; value: CnftValue };
export type CnftSource = {
  profile: CnftProfile; sourceAddress: string; datumType: "hash"; datumCbor: string;
  datumHash: string; inputLovelace: bigint; inputAssets: readonly LegacyAsset[]; network: NetworkId;
};
export type CnftDirectDatum = {
  owner: string; payouts: CnftPayout[];
  close: { timeout: bigint | null; emergencyKey: string | null; value: CnftValue } | null;
  activityName: string; activityPolicy: string; boostName: string; boostPolicy: string; boostKey: string;
};
export type CnftEscrowDatum = { owner: string; data: Data.Data; unlockingValidator: string; witnessPolicy: string };
export type CnftExchangerDatum = { kind: "escrow"; owner: string } | { kind: "counter"; count: bigint; activityPolicy: string; activityName: string };
export type CnftMint = { policy: string; name: string; quantity: bigint; cbor: string; language: "PlutusV1"; redeemer: Data.Constr };
export type CnftOutput = { address: string; value: CnftValue; datumCbor?: string; datumHash?: string; label: string };
export type CnftPlan = {
  profile: CnftProfile; action: string; owner: string; actor: string; sourceValue: CnftValue;
  outputs: CnftOutput[]; sourceTransfers: Array<CnftPayout & { label: string }>; externalFunding: CnftValue;
  redeemer: Data.Constr; mint: CnftMint[]; requiredSigner: string; exactPayoutCount: number;
  validFromMs: bigint | null; validToMs: bigint | null; forbiddenOutputPolicies: string[];
  requiresOwnerInput: boolean; requiresSingleSigner: true; requiresSingleScriptInput: boolean;
  forbidsInlineDatums: true; forbidsReferenceInputs: true; migration: "two-step";
};
const maximum = 0xffffffffffffffffn;
const fields = (v: Data.Data | undefined, index: bigint, count: number) => v instanceof Data.Constr && v.index === index && v.fields.length === count ? v.fields : null;
const key = (v: Data.Data | undefined) => v instanceof Uint8Array && v.length === 28 ? bytesToHex(v) : null;
const name = (v: Data.Data | undefined) => v instanceof Uint8Array && v.length <= 32 ? bytesToHex(v) : null;
const number = (v: Data.Data | undefined) => typeof v === "bigint" && v >= 0n && v <= maximum ? v : null;
const constr = (index: bigint, values: Data.Data[] = []) => new Data.Constr({ index, fields: values });
const blank = (): CnftValue => ({ lovelace: 0n, assets: [] });
function amounts(v: CnftValue): Map<string, bigint> { return new Map([["", v.lovelace], ...v.assets.map(a => [a.unit, BigInt(a.quantity)] as [string, bigint])]); }
function value(m: Map<string, bigint>,limit=maximum): CnftValue {
  for (const [unit, q] of m) if (q < 0n || q > (unit === ""?maximum:limit) || (unit !== "" && !/^[a-f0-9]{56}(?:[a-f0-9]{2}){0,32}$/.test(unit))) throw new Error("CNFT Value is negative, malformed or overflowing.");
  return { lovelace: m.get("") ?? 0n, assets: [...m].filter(([u, q]) => u !== "" && q > 0n).sort(([a], [b]) => a.localeCompare(b)).map(([unit, q]) => ({ unit, quantity: q.toString() })) };
}
function plus(a: CnftValue, b: CnftValue): CnftValue { const m = amounts(a); for (const [u, q] of amounts(b)) m.set(u, (m.get(u) ?? 0n) + q); return value(m); }
function minus(a: CnftValue, b: CnftValue): CnftValue { const m = amounts(a); for (const [u, q] of amounts(b)) m.set(u, (m.get(u) ?? 0n) - q); return value(m); }
function positive(v: CnftValue): boolean { return v.lovelace > 0n || v.assets.length > 0; }
function oneAsset(unit: string, quantity: bigint): CnftValue { return value(new Map([[unit, quantity]])); }
function aggregatePlus(a:CnftValue,b:CnftValue):CnftValue{const m=amounts(a);for(const[u,q]of amounts(b))m.set(u,(m.get(u)??0n)+q);if(m.size>257)throw new Error("CNFT aggregate exceeds its asset bound.");return value(m,MARKET_AGGREGATE_MAX);}
function sum(values: CnftValue[]): CnftValue { return values.reduce(aggregatePlus, blank()); }
function sourceValue(source: CnftSource): CnftValue {
  if (source.inputLovelace <= 0n || source.inputLovelace > maximum || source.inputAssets.length > 64) throw new Error("CNFT requires a bounded positive source Value.");
  const seen = new Set<string>();
  for (const a of source.inputAssets) {
    if (!/^[1-9][0-9]*$/.test(a.quantity) || BigInt(a.quantity) > maximum || seen.has(a.unit)) throw new Error("Invalid or duplicate CNFT source asset.");
    seen.add(a.unit);
  }
  return value(new Map([["", source.inputLovelace], ...source.inputAssets.map(a => [a.unit, BigInt(a.quantity)] as [string, bigint])]));
}
export function parseCnftValue(v: Data.Data | undefined): CnftValue | null {
  if (!(v instanceof Map) || v.size > 64) return null;
  const result = new Map<string, bigint>(), policies = new Set<string>();
  for (const [p, tokens] of v) {
    if (!(p instanceof Uint8Array) || p.length !== 0 && p.length !== 28 || !(tokens instanceof Map) || tokens.size === 0 || tokens.size > 64) return null;
    const policy = bytesToHex(p); if (policies.has(policy)) return null; policies.add(policy);
    for (const [n, amount] of tokens) {
      const token = name(n), q = number(amount); if (token === null || q === null || policy === "" && token !== "" || result.has(policy + token)) return null;
      result.set(policy + token, q);
    }
  }
  try { return value(result); } catch { return null; }
}
export function cnftValueData(v: CnftValue): Data.Data {
  const policies = new Map<string, Map<Data.Data, Data.Data>>();
  for (const [u, q] of amounts(v)) {
    if (q === 0n) continue;
    const p = u.slice(0, 56), n = u.slice(56); if (!policies.has(p)) policies.set(p, new Map());
    policies.get(p)!.set(n ? hexToBytes(n) : new Uint8Array(), q);
  }
  return new Map([...policies].map(([p, tokens]) => [p ? hexToBytes(p) : new Uint8Array(), tokens]));
}
function option<T>(v: Data.Data | undefined, parse: (v: Data.Data | undefined) => T | null): { value: T | null } | null {
  if (fields(v, 1n, 0)) return { value: null };
  const f = fields(v, 0n, 1), parsed = f ? parse(f[0]) : null; return parsed === null ? null : { value: parsed };
}
export function parseCnftDirectDatum(v: Data.Data): CnftDirectDatum | null {
  const f = fields(v, 0n, 8), owner = f ? key(f[0]) : null;
  if (!f || owner === null || !Array.isArray(f[1]) || f[1].length === 0 || f[1].length > 32) return null;
  const payouts: CnftPayout[] = [];
  for (const raw of f[1]) { const p = fields(raw, 0n, 2), k = p ? key(p[0]) : null, v = p ? parseCnftValue(p[1]) : null; if (!k || !v) return null; payouts.push({ key: k, value: v }); }
  const close = option(f[2], raw => {
    const c = fields(raw, 0n, 3), timeout = c ? option(c[0], number) : null, emergency = c ? option(c[1], key) : null, v = c ? parseCnftValue(c[2]) : null;
    return c && timeout && emergency && v ? { timeout: timeout.value, emergencyKey: emergency.value, value: v } : null;
  });
  const activityName = name(f[3]), activityPolicy = key(f[4]), boostName = name(f[5]), boostPolicy = key(f[6]), boostKey = key(f[7]);
  if (!close || activityName === null || !activityPolicy || boostName === null || !boostPolicy || !boostKey) return null;
  return { owner, payouts, close: close.value, activityName, activityPolicy, boostName, boostPolicy, boostKey };
}
export function parseCnftEscrowDatum(v: Data.Data): CnftEscrowDatum | null {
  const f = fields(v, 0n, 4), owner = f ? key(f[0]) : null, unlockingValidator = f ? key(f[2]) : null, witnessPolicy = f ? key(f[3]) : null;
  return f && owner && unlockingValidator && witnessPolicy ? { owner, data: f[1]!, unlockingValidator, witnessPolicy } : null;
}
export function parseCnftExchangerDatum(v: Data.Data): CnftExchangerDatum | null {
  let f = fields(v, 0n, 1), p = f ? fields(f[0], 0n, 1) : null; const owner = p ? key(p[0]) : null;
  if (owner) return { kind: "escrow", owner };
  f = fields(v, 1n, 1); p = f ? fields(f[0], 0n, 3) : null;
  const count = p && typeof p[0] === "bigint" ? p[0] : null, policy = p ? key(p[1]) : null, token = p ? name(p[2]) : null;
  return count !== null && policy && token !== null ? { kind: "counter", count, activityPolicy: policy, activityName: token } : null;
}
function authenticated(source: CnftSource, profile: CnftProfile): Data.Data {
  const a = Address.fromBech32(source.sourceAddress);
  if (source.network !== "mainnet" || source.profile !== profile || a.networkId !== 1 || a.paymentCredential._tag !== "ScriptHash" || ScriptHash.toHex(a.paymentCredential) !== CNFT_HASHES[profile] || source.datumType !== "hash") throw new Error("CNFT requires its exact mainnet hash-datum deployment.");
  return authenticateDatum(source.datumCbor, source.datumHash).data;
}
function actor(address: string): string { const a = Address.fromBech32(address); if (a.networkId !== 1 || a.paymentCredential._tag !== "KeyHash") throw new Error("CNFT actor must be a mainnet payment-key wallet."); return KeyHash.toHex(a.paymentCredential); }
function mint(policy: string, token: string, quantity: bigint): CnftMint {
  if (token !== CNFT_ACTIVITY_NAME && policy !== CNFT_BID_POLICY || quantity === 0n || quantity > 0x7fffffffffffffffn || quantity < -0x8000000000000000n || !(policy in CNFT_MINT_PROGRAMS)) throw new Error("Unauthenticated CNFT mint requirement.");
  if (policy === CNFT_BID_POLICY && (quantity > 0n || token !== CNFT_HASHES["cnft-v3-escrow"])) throw new Error("CNFT existing bid recovery only burns its escrow witness.");
  return { policy, name: token, quantity, cbor: CNFT_MINT_PROGRAMS[policy as keyof typeof CNFT_MINT_PROGRAMS], language: "PlutusV1", redeemer: constr(quantity > 0n ? 0n : 1n) };
}
function hashedOutput(raw: Data.Data, v: CnftValue, label: string): CnftOutput { return { address: scriptAddressFromHash(ScriptHash.fromHex(CNFT_HASHES["cnft-v3-exchanger"]), "mainnet"), value: v, datumCbor: Data.toCBORHex(raw, CBOR.CANONICAL_OPTIONS), datumHash: bytesToHex(blake2b(hexToBytes(Data.toCBORHex(raw, CBOR.CANONICAL_OPTIONS)), { dkLen: 32 })), label }; }
function finish(plan: Omit<CnftPlan, "outputs" | "externalFunding">, payouts: CnftPayout[], extra: CnftOutput[] = [], prefix: CnftOutput[] = []): CnftPlan {
  const merged = new Map<string, CnftValue>();
  for (const p of payouts) merged.set(p.key, aggregatePlus(merged.get(p.key) ?? blank(), p.value));
  const outputs: CnftOutput[] = [...merged].filter(([, v]) => positive(v)).sort(([a], [b]) => a.localeCompare(b)).flatMap(([k, v]) => splitMarketOrderPayment({payoutIndex:0,address:addressFromPaymentStake(k,null,"mainnet"),value:{lovelace:v.lovelace.toString(),assets:v.assets}}).map(p=>({address:p.address,value:{lovelace:BigInt(p.value.lovelace),assets:p.value.assets??[]},label:k===plan.owner?"Owner payout":k===plan.actor?"Actor payout":"Protocol payout"})));
  outputs.unshift(...prefix); outputs.push(...extra);
  const owed = amounts(sum(outputs.map(o => o.value))), available = amounts(plan.sourceValue);
  for (const m of plan.mint) available.set(m.policy + m.name, (available.get(m.policy + m.name) ?? 0n) + m.quantity);
  const funding = new Map<string, bigint>();
  for (const [u, q] of owed) { const difference = q - (available.get(u) ?? 0n); if (difference > 0n) funding.set(u, difference); }
  // Every source unit must have an explicit destination or authenticated burn.
  for (const [u, q] of available) if ((owed.get(u) ?? 0n) < q) throw new Error("CNFT plan leaves source Value without a destination.");
  return { ...plan, outputs, externalFunding: value(funding,MARKET_AGGREGATE_MAX) };
}
function base(profile: CnftProfile, action: string, owner: string, signer: string, source: CnftValue): Omit<CnftPlan, "outputs" | "externalFunding"> {
  return { profile, action, owner, actor: signer, sourceValue: source, sourceTransfers: [], redeemer: constr(0n), mint: [], requiredSigner: signer, exactPayoutCount: 0, validFromMs: null, validToMs: null, forbiddenOutputPolicies: [], requiresOwnerInput: false, requiresSingleSigner: true, requiresSingleScriptInput: true, forbidsInlineDatums: true, forbidsReferenceInputs: true, migration: "two-step" };
}
function requireNFT(unit: string, q: bigint): void { if (!/^[a-f0-9]{56}(?:[a-f0-9]{2}){0,32}$/.test(unit) || q !== 1n || ["000643b0", "0014df10", "001bc280"].some(prefix => unit.slice(56).startsWith(prefix))) throw new Error("CNFT requires one explicit NFT identifier."); }
export type CnftDirectSpendInput = { source: CnftSource; actorAddress: string; action: "buy" | "accept" | "cancel" | "close" | "emergency-close"; selectedUnit?: string; selectedReceives?: readonly LegacyAsset[]; validFromMs?: bigint; validToMs?: bigint; exchangerLovelace?: bigint };
function selectedReceives(source:CnftValue,unit:string,selected:readonly LegacyAsset[]|undefined):CnftValue {
  if(selected===undefined){requireNFT(unit,amounts(source).get(unit)??0n);return oneAsset(unit,1n);}
  if(selected.length>64)throw new Error("CNFT explicit receives require one bounded raw asset selection.");
  const m=new Map<string,bigint>();for(const a of selected){if(!/^[1-9][0-9]*$/.test(a.quantity)||m.has(a.unit))throw new Error("CNFT receives are malformed or duplicate.");m.set(a.unit,BigInt(a.quantity));}
  const v=value(m);minus(source,v);return v;
}
/** Exact DirectSale settlement. Source residuals remain explicit; wallet funding
 * may only supplement the returned outputs and the network fee. */
export function planCnftDirectSpend(input: CnftDirectSpendInput): CnftPlan {
  const d = parseCnftDirectDatum(authenticated(input.source, "cnft-v3-direct")); if (!d) throw new Error("Unsupported CNFT DirectSale datum.");
  const signer = actor(input.actorAddress), source = sourceValue(input.source), plan = base("cnft-v3-direct", input.action, d.owner, signer, source);
  if (input.action === "cancel" || input.action === "close" || input.action === "emergency-close") {
    if (input.action === "cancel" && signer !== d.owner || input.action === "emergency-close" && signer !== d.close?.emergencyKey) throw new Error("CNFT recovery signer does not match the datum authority.");
    if (input.action === "close") { if (d.close?.timeout == null || number(input.validFromMs) === null || input.validFromMs! <= d.close.timeout) throw new Error("CNFT close requires an expired authenticated timeout."); plan.validFromMs = input.validFromMs!; }
    if (input.action !== "cancel") { if (!d.close) throw new Error("CNFT close is not configured."); minus(source, d.close.value); }
    plan.redeemer = constr(input.action === "cancel" ? 0n : input.action === "close" ? 2n : 3n);
    plan.sourceTransfers = [{ key: d.owner, value: source, label: "Full source refund" }]; return finish(plan, plan.sourceTransfers);
  }
  if (signer === d.owner) throw new Error("CNFT trade requires distinct maker and taker.");
  if (d.activityPolicy !== CNFT_ACTIVITY_POLICY || d.activityName !== CNFT_ACTIVITY_NAME) throw new Error("CNFT Activity policy does not authenticate this DirectSale deployment.");
  if (d.close?.timeout != null) { if (number(input.validToMs) === null || input.validToMs! > d.close.timeout) throw new Error("CNFT buy interval exceeds its authenticated expiry."); plan.validToMs = input.validToMs!; }
  if (input.validFromMs !== undefined) { if (number(input.validFromMs) === null || plan.validToMs !== null && input.validFromMs >= plan.validToMs) throw new Error("Invalid CNFT validity interval."); plan.validFromMs = input.validFromMs; }
  const selected = input.selectedUnit ?? "", requested = sum(d.payouts.map(p => p.value));
  const boostUnit = d.boostPolicy + d.boostName, boostQuantity = amounts(source).get(boostUnit) ?? 0n, boost = oneAsset(boostUnit, boostQuantity);
  const remainder = minus(source, boost); let delivery: CnftValue, ownerResidual: CnftValue;
  if (input.action === "buy") {
    delivery=selectedReceives(remainder,selected,input.selectedReceives); if(!positive(delivery))throw new Error("CNFT buy requires an explicit nonempty source asset selection."); if (input.selectedReceives===undefined&&(amounts(requested).get(selected) ?? 0n) !== 0n || !d.payouts.some(p => p.key === d.owner && positive(p.value))) throw new Error("CNFT ask does not contain a distinct positive owner consideration.");
    ownerResidual = minus(remainder, delivery);
  } else {
    if(input.selectedReceives===undefined){requireNFT(selected, amounts(requested).get(selected) ?? 0n);
    if (amounts(source).has(selected) || !d.payouts.some(p => p.key === d.owner && (amounts(p.value).get(selected) ?? 0n) === 1n)) throw new Error("CNFT existing offer must request its explicit NFT for the maker.");}
    delivery = minus(remainder, { lovelace: requested.lovelace, assets: [] }); ownerResidual = blank();
    if (!positive(delivery)) throw new Error("CNFT existing offer has no positive taker proceeds.");
    if(input.selectedReceives!==undefined){const selected=selectedReceives(remainder,"",input.selectedReceives);selected.lovelace=delivery.lovelace;ownerResidual=minus(delivery,selected);delivery=selected;}
  }
  const unlocker: CnftPayout[] = [{ key: signer, value: delivery }];
  if (positive(ownerResidual)) unlocker.push({ key: d.owner, value: ownerResidual });
  if (positive(boost)) unlocker.push({ key: d.boostKey, value: boost });
  minus(source, sum(unlocker.map(p => p.value)));
  plan.sourceTransfers = unlocker.map((p,index) => ({ ...p, label: index===0 ? "Source consideration delivered to taker" : positive(boost)&&index===unlocker.length-1 ? "Source boost forwarded" : "Source residual returned to maker" }));
  if (input.action === "accept") plan.sourceTransfers.push(...d.payouts.filter(p => p.value.lovelace > 0n).map(p => ({ key: p.key, value: { lovelace: p.value.lovelace, assets: [] }, label: "Source ADA used for fixed offer payout" })));
  plan.redeemer = constr(1n, [unlocker.map(p => constr(0n, [hexToBytes(p.key), cnftValueData(p.value)]))]);
  const amount = requested.lovelace / 20_000_000n > 0n ? requested.lovelace / 20_000_000n : 1n;
  plan.mint = [mint(CNFT_ACTIVITY_POLICY, CNFT_ACTIVITY_NAME, 2n * amount)];
  const deposit = input.exchangerLovelace ?? 2_000_000n; if (deposit < 1_000_000n || deposit > maximum) throw new Error("Invalid CNFT Exchanger minimum ADA.");
  const exchange = [d.owner, signer].map(k => hashedOutput(constr(0n, [constr(0n, [hexToBytes(k)])]), { lovelace: deposit, assets: [{ unit: CNFT_ACTIVITY_POLICY + CNFT_ACTIVITY_NAME, quantity: amount.toString() }] }, "Activity escrow"));
  return finish(plan, [...d.payouts, ...unlocker], exchange);
}
/** Existing bid cancellation burns exactly the authenticated BidMinter witness.
 * Other source assets and all source ADA return to the original datum owner. */
export function planCnftEscrowCancel(source: CnftSource, ownerAddress: string): CnftPlan {
  const d = parseCnftEscrowDatum(authenticated(source, "cnft-v3-escrow")); if (!d) throw new Error("Unsupported CNFT Escrow datum.");
  const signer = actor(ownerAddress); if (signer !== d.owner) throw new Error("CNFT Escrow cancellation requires its datum owner.");
  const v = sourceValue(source), plan = base("cnft-v3-escrow", "cancel", d.owner, signer, v), witnesses = v.assets.filter(a => a.unit.slice(0, 56) === d.witnessPolicy);
  let refund = v; plan.forbiddenOutputPolicies = [d.witnessPolicy];
  if (witnesses.length) {
    if (d.witnessPolicy !== CNFT_BID_POLICY || witnesses.length !== 1 || witnesses[0]!.unit.slice(56) !== CNFT_HASHES["cnft-v3-escrow"]) throw new Error("CNFT Escrow witness burn is not authenticated.");
    const a = witnesses[0]!; plan.mint = [mint(d.witnessPolicy, a.unit.slice(56), -BigInt(a.quantity))]; refund = minus(v, oneAsset(a.unit, BigInt(a.quantity)));
  }
  plan.sourceTransfers = [{ key: d.owner, value: refund, label: "Full source refund excluding burned bid witness" }]; return finish(plan, plan.sourceTransfers);
}
export type CnftExchangeInput = { counter: CnftSource; escrows: readonly CnftSource[]; actorAddress: string };
/** Redemption uses the immutable production Exchanger parameters. Every
 * incidental source unit is retained in the counter or returned to its owner. */
export function planCnftExchange(input: CnftExchangeInput): CnftPlan {
  const d = parseCnftExchangerDatum(authenticated(input.counter, "cnft-v3-exchanger")); if (d?.kind !== "counter") throw new Error("CNFT exchange requires its authenticated counter datum.");
  if (d.activityName !== CNFT_ACTIVITY_NAME || ![CNFT_ACTIVITY_POLICY, CNFT_INCOMPATIBLE_ACTIVITY_POLICY].includes(d.activityPolicy)) throw new Error("CNFT exchange Activity burn policy is unauthenticated.");
  const counter = sourceValue(input.counter), counterAmount = amounts(counter).get(CNFT_EXCHANGER_CONFIG.counterUnit) ?? 0n;
  if (counterAmount !== 1n || input.escrows.length === 0 || input.escrows.length > 32) throw new Error("CNFT exchange requires one counter NFT and bounded Activity escrows.");
  const signer = actor(input.actorAddress), plan = base("cnft-v3-exchanger", "exchange", "", signer, counter), activityUnit = d.activityPolicy + d.activityName, payouts: CnftPayout[] = [];
  let burn = 0n, rewards = 0n;
  const rate = CNFT_EXCHANGER_CONFIG.initialAmount;
  for (const source of input.escrows) {
    const ed = parseCnftExchangerDatum(authenticated(source, "cnft-v3-exchanger")); if (ed?.kind !== "escrow") throw new Error("CNFT exchange accepts Activity escrow datums only.");
    // Source identity belongs to the caller's resolved OutRef set. Equal datums
    // can be distinct UTxOs; this plan never deduplicates by datum hash.
    const v = sourceValue(source), q = amounts(v).get(activityUnit) ?? 0n;
    if (q <= 0n || (amounts(v).get(CNFT_EXCHANGER_CONFIG.counterUnit) ?? 0n) !== 0n) throw new Error("CNFT exchange escrow has no Activity or contains a counter NFT.");
    burn += q; rewards += q * rate; if (burn > maximum || rewards > maximum) throw new Error("CNFT exchange amount overflow.");
    const refund = minus(v, oneAsset(activityUnit, q)), payout = aggregatePlus(refund, oneAsset(CNFT_EXCHANGER_CONFIG.rewardUnit, q * rate));
    payouts.push({ key: ed.owner, value: payout }); plan.sourceTransfers.push({ key: ed.owner, value: payout, label: "Activity residual and counter rewards delivered to owner" }); plan.sourceValue = aggregatePlus(plan.sourceValue, v);
  }
  const continued = minus(counter, oneAsset(CNFT_EXCHANGER_CONFIG.rewardUnit, rewards));
  plan.sourceTransfers.push({ key: CNFT_HASHES["cnft-v3-exchanger"], value: continued, label: "Counter residual retained at Exchanger" });
  const continuedDatum = constr(1n, [constr(0n, [d.count + burn, hexToBytes(d.activityPolicy), hexToBytes(d.activityName)])]);
  plan.mint = [mint(d.activityPolicy, d.activityName, -burn)]; plan.requiresSingleScriptInput = false;
  return finish(plan, payouts, [hashedOutput(continuedDatum, continued, "Updated Activity counter")]);
}

export type CnftLegacyDatum = { owner: string; price: bigint; royaltyKey: string; royaltyPerMille: bigint; refundInputAda: boolean };
/** The final field is Bool, with C1=True. The deployed decoder does not treat
 * it as Maybe; both boolean forms are independently executed in the tests. */
export function parseCnftLegacyDatum(raw: Data.Data, profile: "cnft-v1" | "cnft-v2"): CnftLegacyDatum | null {
  const f = fields(raw, 0n, profile === "cnft-v1" ? 3 : 4), owner = f ? key(f[0]) : null;
  if (!f || !owner) return null;
  const last = f.at(-1), refund = fields(last, 1n, 0) ? true : fields(last, 0n, 0) ? false : null;
  const priceFields = profile === "cnft-v2" ? fields(f[2], 0n, 2) : null;
  const price = profile === "cnft-v1" ? number(f[1]) : priceFields ? number(priceFields[0]) : null;
  const royaltyPerMille = profile === "cnft-v1" ? 0n : priceFields ? number(priceFields[1]) : null;
  const royaltyKey = profile === "cnft-v1" ? "" : key(f[1]);
  if (refund === null || price === null || price <= 0n || royaltyPerMille === null || royaltyPerMille > 1000n || royaltyKey === null) return null;
  return { owner, price, royaltyKey, royaltyPerMille, refundInputAda: refund };
}
/** Legacy buys require exact ordered ADA outputs. The fixed prefix must never
 * be merged, topped up, reordered, assigned a datum, or given native assets. */
export function planCnftLegacySpend(input: { source: CnftSource; actorAddress: string; action: "buy" | "cancel"; selectedUnit?: string;selectedReceives?:readonly LegacyAsset[] }): CnftPlan {
  const profile = input.source.profile; if (profile !== "cnft-v1" && profile !== "cnft-v2") throw new Error("Unsupported CNFT legacy profile.");
  const d = parseCnftLegacyDatum(authenticated(input.source, profile), profile); if (!d) throw new Error("Unsupported CNFT legacy datum.");
  const signer = actor(input.actorAddress), source = sourceValue(input.source), plan = base(profile, input.action, d.owner, signer, source);
  if (input.action === "cancel") {
    if (signer !== d.owner) throw new Error("CNFT legacy cancellation requires its owner signer and ordinary input.");
    plan.requiresOwnerInput = true; plan.sourceTransfers = [{ key: d.owner, value: source, label: "Full source refund" }]; return finish(plan, plan.sourceTransfers);
  }
  if (signer === d.owner) throw new Error("CNFT buy requires distinct maker and taker.");
  const delivery=selectedReceives(source,input.selectedUnit??"",input.selectedReceives);
  if(!positive(delivery))throw new Error("CNFT legacy buy requires an explicit nonempty source asset selection.");
  const fee = d.price / 40n > 1_000_000n ? d.price / 40n : 1_000_000n;
  const royaltyProduct = (d.price - fee) * d.royaltyPerMille / 1000n;
  const royalty = d.royaltyPerMille === 0n || royaltyProduct === 0n ? 0n : royaltyProduct > 1_000_000n ? royaltyProduct : 1_000_000n;
  const seller = d.price + (d.refundInputAda ? source.lovelace : 0n) - fee - royalty;
  if (seller <= 0n || seller > maximum || royalty < 0n || royalty > maximum) throw new Error("CNFT exact seller proceeds are not a positive bounded ADA output.");
  const prefix: CnftOutput[] = [
    { address: addressFromPaymentStake(d.owner, null, "mainnet"), value: { lovelace: seller, assets: [] }, label: "Exact seller payout" },
    { address: addressFromPaymentStake(CNFT_FEE_KEY, null, "mainnet"), value: { lovelace: fee, assets: [] }, label: "Exact venue fee" },
  ];
  // The program selects the royalty branch by datum percentage, even when its
  // computed amount is zero. Such a zero-ADA output cannot pass ledger minima.
  if (d.royaltyPerMille > 0n) { if (royalty === 0n) throw new Error("CNFT royalty output cannot meet ledger minimum ADA."); prefix.push({ address: addressFromPaymentStake(d.royaltyKey, null, "mainnet"), value: { lovelace: royalty, assets: [] }, label: "Exact collection royalties" }); }
  plan.exactPayoutCount = prefix.length; plan.redeemer = constr(1n);
  const residual = minus(source, delivery);
  plan.sourceTransfers = [{ key: signer, value: delivery, label: "Source NFT delivered to taker" }, { key: d.owner, value: residual, label: "Full source residual returned to maker" }];
  const laterResidual = d.refundInputAda ? { ...residual, lovelace: 0n } : residual;
  return finish(plan, [{ key: signer, value: delivery }, { key: d.owner, value: laterResidual }], [], prefix);
}

export type CnftOrder = { profile: CnftProfile; owner: string; kind: "ask" | "asset"; unit: string; price: bigint; priceAssets?: LegacyAsset[]; recoveryOnly?: boolean; legacy?: CnftLegacyDatum; direct?: CnftDirectDatum; escrow?: CnftEscrowDatum; exchanger?: CnftExchangerDatum };
function singleNFT(v: CnftValue, excluded = ""): string {
  const candidates = v.assets.filter(a => a.unit !== excluded && a.quantity === "1" && !["000643b0", "0014df10", "001bc280"].some(prefix => a.unit.slice(56).startsWith(prefix)));
  if (candidates.length !== 1) throw new Error("CNFT requires one unambiguous NFT target."); return candidates[0]!.unit;
}
function representative(v: CnftValue, excluded = ""): string { const assets = v.assets.filter(a => a.unit !== excluded).sort((a,b) => a.unit.localeCompare(b.unit)); const nft = assets.find(a => a.quantity === "1" && !["000643b0", "0014df10", "001bc280"].some(prefix => a.unit.slice(56).startsWith(prefix))); const unit = nft?.unit ?? assets[0]?.unit; if (!unit) throw new Error("CNFT source has no authenticated asset identifier for recovery presentation."); return unit; }
function decodeCnftOrderUnfiltered(source: CnftSource): CnftOrder {
  const raw = authenticated(source, source.profile), v = sourceValue(source), profile = source.profile;
  if (profile === "cnft-v1" || profile === "cnft-v2") { const d = parseCnftLegacyDatum(raw, profile); if (!d) throw new Error("Unsupported CNFT legacy datum."); const unit=representative(v); return { profile, owner: d.owner, kind: "ask", unit, price: d.price, legacy: d }; }
  if (profile === "cnft-v3-direct") {
    const d = parseCnftDirectDatum(raw); if (!d) throw new Error("Unsupported CNFT DirectSale datum."); let requested:CnftValue;try{requested=sum(d.payouts.map(p=>p.value));}catch{return{profile,owner:d.owner,kind:"ask",unit:representative(v,d.boostPolicy+d.boostName),price:0n,recoveryOnly:true,direct:d};} let offered = "";
    try { offered = singleNFT(v, d.boostPolicy + d.boostName); } catch { /* An ADA-funded offer requests its NFT in the datum. */ }
    const compatible = d.activityPolicy === CNFT_ACTIVITY_POLICY && d.activityName === CNFT_ACTIVITY_NAME;
    if (offered) { const recoveryOnly = !positive(requested) || !compatible; return { profile, owner: d.owner, kind: "ask", unit: offered, price: recoveryOnly ? 0n : requested.lovelace, ...(requested.assets.length ? {priceAssets:requested.assets} : {}), ...(recoveryOnly ? {recoveryOnly:true} : {}), direct: d }; }
    if (v.assets.some(a => a.unit !== d.boostPolicy + d.boostName && (a.quantity === "1" && !["000643b0", "0014df10", "001bc280"].some(prefix => a.unit.slice(56).startsWith(prefix)) || requested.assets.length===0&&requested.lovelace>0n))) return {profile,owner:d.owner,kind:"ask",unit:representative(v,d.boostPolicy+d.boostName),price:compatible?requested.lovelace:0n,...(requested.assets.length?{priceAssets:requested.assets}:{}),...(!compatible?{recoveryOnly:true}:{}),direct:d};
    let unit: string; try { unit = representative(requested); } catch { return {profile,owner:d.owner,kind:"asset",unit:representative(requested),price:0n,recoveryOnly:true,direct:d}; } if(v.assets.some(a=>a.unit===unit))return{profile,owner:d.owner,kind:"ask",unit:representative(v,d.boostPolicy+d.boostName),price:compatible?requested.lovelace:0n,...(requested.assets.length?{priceAssets:requested.assets}:{}),...(!compatible?{recoveryOnly:true}:{}),direct:d}; if(!d.payouts.some(p=>p.key===d.owner&&p.value.assets.some(a=>a.unit===unit&&BigInt(a.quantity)>0n)))throw new Error("CNFT offer representative requested recipient differs from maker.");
    const price = v.lovelace - requested.lovelace; const priceAssets = v.assets.filter(a => a.unit !== d.boostPolicy+d.boostName), recoveryOnly = price < 0n || price === 0n && priceAssets.length === 0 || !compatible; return { profile, owner: d.owner, kind: "asset", unit, price:recoveryOnly ? 0n : price, ...(priceAssets.length ? {priceAssets} : {}), ...(recoveryOnly ? {recoveryOnly:true} : {}), direct: d };
  }
  if (profile === "cnft-v3-escrow") { const d = parseCnftEscrowDatum(raw), f = d ? fields(d.data, 0n, 4) : null, price = f ? number(f[0]) : null, wanted = f ? parseCnftValue(f[1]) : null; if (!d || !f || price === null || price <= 0n || !wanted) throw new Error("CNFT Escrow is not an existing auction bid."); let unit: string; try { unit = singleNFT(wanted); } catch { return {profile,owner:d.owner,kind:"asset",unit:representative(wanted),price:0n,recoveryOnly:true,escrow:d}; } return { profile, owner: d.owner, kind: "asset", unit, price, escrow: d }; }
  const d = parseCnftExchangerDatum(raw); if (d?.kind !== "escrow") throw new Error("CNFT Exchanger counter requires its operator configuration action."); return { profile, owner: d.owner, kind: "asset", unit: CNFT_EXCHANGER_CONFIG.rewardUnit, price: v.lovelace, exchanger: d };
}

export function cnftReceiptUnit(unit:string):boolean{return approvedFeeAuthorizationKeys("mainnet").some(key=>unit.startsWith(legacyFeePolicy(key)));}
export function decodeCnftOrder(source:CnftSource):CnftOrder{
 const o=decodeCnftOrderUnfiltered(source);
 if(o.legacy){const d=o.legacy,fee=d.price/40n<1000000n?1000000n:d.price/40n,calculated=(d.price-fee)*d.royaltyPerMille/1000n,royalty=calculated>0n&&calculated<1000000n?1000000n:calculated;if(d.price-fee-royalty<=0n){o.recoveryOnly=true;o.price=0n;}}
 if((o.legacy||o.direct)&&o.kind==="ask"&&cnftReceiptUnit(o.unit)){
  const boost=o.direct?o.direct.boostPolicy+o.direct.boostName:undefined,unit=source.inputAssets.filter(a=>a.unit!==boost&&!cnftReceiptUnit(a.unit)).sort((a,b)=>a.unit.localeCompare(b.unit))[0]?.unit;if(unit)o.unit=unit;
 }
 return o;
}
