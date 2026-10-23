import { Address, CBOR, Data, KeyHash, ScriptHash } from "@evolution-sdk/evolution";
import { blake2b } from "@noble/hashes/blake2.js";
import { authenticateDatum } from "./datum-witness.ts";
import { bytesToHex, hexToBytes } from "./hex.ts";
import { addressFromPaymentStake, scriptAddressFromHash } from "./scripts.ts";
import { CNFT_ACTIVITY_NAME, CNFT_ACTIVITY_POLICY, CNFT_BID_POLICY, CNFT_HASHES, parseCnftEscrowDatum, parseCnftValue, type CnftMint, type CnftOutput, type CnftValue } from "./cnft-protocol.ts";
import { CNFT_MINT_PROGRAMS } from "./cnft-programs.ts";

export const CNFT_AUCTION_HASH = "46940c5c982734e46592c785fe3a2aa56c15327625f11dfa62ef8fc1";
export type CnftAuctionAction = "collect-bids" | "close" | "emergency-close";
export type CnftAuctionSource = {
  sourceRef: { txHash: string; index: number }; sourceAddress: string;
  datumType: "hash"; datumCbor: string; datumHash: string;
  inputLovelace: bigint; inputAssets: readonly { unit: string; quantity: string }[]; network: "mainnet" | "preprod";
  referenceScript?: unknown;
};
export type CnftAuctionBid = { owner: string; amount: bigint; time: bigint };
export type CnftAuctionDatum = {
  seller: string; deadline: bigint; batcherDeadline: bigint; minimum: bigint;
  percentages: Array<{ key: string; perMille: bigint }>; highest: CnftAuctionBid | null;
  escrow: string; value: CnftValue; bidPolicy: string; activityName: string; activityPolicy: string;
  emergencyKey: string | null; boostName: string; boostPolicy: string; boostKey: string; raw: Data.Constr;
};
export type CnftAuctionAllocation = { source: CnftAuctionSource["sourceRef"]; role: "maker" | "taker" | "protocol" | "continuation" | "burn"; address?: string; value: CnftValue };
export type CnftAuctionPlan = {
  action: CnftAuctionAction; auction: CnftAuctionDatum; actor: string; requiredSigner: string;
  sources: Array<{ source: CnftAuctionSource; redeemer: Data.Constr }>;
  outputs: CnftOutput[]; allocations: CnftAuctionAllocation[]; sourceValue: CnftValue; externalFunding: CnftValue;
  mint: CnftMint[]; winner: CnftAuctionBid | null; economicPrice: bigint;
  validFromMs: bigint; validToMs: bigint;
};
const maximum = 0xffffffffffffffffn, unitPattern = /^[a-f0-9]{56}(?:[a-f0-9]{2}){0,32}$/;
const c = (index: bigint, fields: Data.Data[] = []) => new Data.Constr({ index, fields });
const fields = (raw: Data.Data | undefined, index: bigint, count: number) => raw instanceof Data.Constr && raw.index === index && raw.fields.length === count ? raw.fields : null;
const key = (raw: Data.Data | undefined) => raw instanceof Uint8Array && raw.length === 28 ? bytesToHex(raw) : null;
const name = (raw: Data.Data | undefined) => raw instanceof Uint8Array && raw.length <= 32 ? bytesToHex(raw) : null;
const number = (raw: Data.Data | undefined, positive = false) => typeof raw === "bigint" && raw >= (positive ? 1n : 0n) && raw <= maximum ? raw : null;
const amounts = (v: CnftValue) => new Map<string, bigint>([["", v.lovelace], ...v.assets.map(a => [a.unit, BigInt(a.quantity)] as [string, bigint])]);
const empty = (): CnftValue => ({ lovelace: 0n, assets: [] });
function value(m: Map<string, bigint>, bounded = true): CnftValue {
  for (const [unit, quantity] of m) if (quantity < 0n || bounded && quantity > maximum || unit !== "" && !unitPattern.test(unit)) throw new Error("CNFT auction Value is invalid or overflowing.");
  return { lovelace: m.get("") ?? 0n, assets: [...m].filter(([u, q]) => u !== "" && q > 0n).sort(([a], [b]) => a.localeCompare(b)).map(([unit, q]) => ({ unit, quantity: q.toString() })) };
}
function plus(a: CnftValue, b: CnftValue, bounded = true): CnftValue { const m = amounts(a); for (const [u, q] of amounts(b)) m.set(u, (m.get(u) ?? 0n) + q); return value(m, bounded); }
function minus(a: CnftValue, b: CnftValue): CnftValue { const m = amounts(a); for (const [u, q] of amounts(b)) m.set(u, (m.get(u) ?? 0n) - q); return value(m); }
const single = (unit: string, quantity: bigint) => value(new Map([[unit, quantity]]));
const positive = (v: CnftValue) => v.lovelace > 0n || v.assets.length > 0;
const sameValue = (a: CnftValue, b: CnftValue) => a.lovelace === b.lovelace && JSON.stringify(a.assets) === JSON.stringify(b.assets);
const refId = (r: CnftAuctionSource["sourceRef"]) => `${r.txHash}#${r.index}`;
const addressFor = (key: string) => addressFromPaymentStake(key, null, "mainnet");
function sourceValue(source: CnftAuctionSource): CnftValue {
  if (source.inputLovelace <= 0n || source.inputLovelace > maximum || source.inputAssets.length > 64) throw new Error("CNFT auction requires a bounded positive source Value.");
  const seen = new Set<string>();
  for (const asset of source.inputAssets) { if (!/^[1-9][0-9]*$/.test(asset.quantity) || BigInt(asset.quantity) > maximum || seen.has(asset.unit)) throw new Error("CNFT auction source units are malformed or duplicate."); seen.add(asset.unit); }
  return value(new Map([["", source.inputLovelace], ...source.inputAssets.map(a => [a.unit, BigInt(a.quantity)] as [string, bigint])]));
}
function authenticateSource(source: CnftAuctionSource, hash: string): Data.Data {
  const a = Address.fromBech32(source.sourceAddress), ref = source.sourceRef;
  if (source.network !== "mainnet" || source.datumType !== "hash" || source.referenceScript || !/^[a-f0-9]{64}$/.test(ref.txHash) || !Number.isSafeInteger(ref.index) || ref.index < 0 || ref.index > 65535 || a.networkId !== 1 || a.paymentCredential._tag !== "ScriptHash" || ScriptHash.toHex(a.paymentCredential) !== hash) throw new Error("CNFT auction requires its exact mainnet source deployment and original datum.");
  return authenticateDatum(source.datumCbor, source.datumHash).data;
}
export function parseCnftAuction(source: CnftAuctionSource): CnftAuctionDatum {
  const raw = authenticateSource(source, CNFT_AUCTION_HASH), f = fields(raw, 0n, 15);
  if (!f || !(raw instanceof Data.Constr)) throw new Error("Malformed CNFT Auction datum.");
  const seller = key(f[0]), deadline = number(f[1]), batcherDeadline = number(f[2]), minimum = number(f[3]), escrow = key(f[6]), advertised = parseCnftValue(f[7]), bidPolicy = key(f[8]), activityName = name(f[9]), activityPolicy = key(f[10]), boostName = name(f[12]), boostPolicy = key(f[13]), boostKey = key(f[14]);
  if (!seller || deadline === null || batcherDeadline === null || minimum === null || !escrow || !bidPolicy || !advertised || !positive(advertised) || activityName === null || !activityPolicy || boostName === null || !boostPolicy || !boostKey || !(f[4] instanceof Map) || f[4].size > 32) throw new Error("CNFT auction authority, Value or bounds differ.");
  const percentages: CnftAuctionDatum["percentages"] = [], seen = new Set<string>();
  for (const [k, q] of f[4]) { const recipient = key(k), perMille = number(q); if (!recipient || perMille === null || perMille > 1000n || seen.has(recipient)) throw new Error("CNFT payout percentages are invalid or duplicate."); seen.add(recipient); percentages.push({ key: recipient, perMille }); }
  let highest: CnftAuctionBid | null = null;
  const high = fields(f[5], 0n, 1);
  if (high) { const b = fields(high[0], 0n, 3), owner = b && key(b[0]), amount = b && number(b[1], true), time = b && number(b[2]); if (!owner || amount === null || time === null) throw new Error("Malformed CNFT high bid."); highest = { owner, amount, time }; } else if (!fields(f[5], 1n, 0)) throw new Error("Malformed CNFT high bid option.");
  const emergency = fields(f[11], 0n, 1), emergencyKey = emergency ? key(emergency[0]) : null;
  if (emergency ? !emergencyKey : !fields(f[11], 1n, 0)) throw new Error("Malformed CNFT emergency authority.");
  return { seller, deadline, batcherDeadline, minimum, percentages, highest, escrow, value: advertised, bidPolicy, activityName, activityPolicy, emergencyKey, boostName, boostPolicy, boostKey, raw };
}
function hashedOutput(address: string, datum: Data.Data, v: CnftValue, label: string, canonical = false): CnftOutput { const datumCbor = Data.toCBORHex(datum, canonical ? CBOR.CANONICAL_OPTIONS : CBOR.CML_DATA_DEFAULT_OPTIONS); return { address, value: v, datumCbor, datumHash: bytesToHex(blake2b(hexToBytes(datumCbor), { dkLen: 32 })), label }; }
function mint(policy: typeof CNFT_BID_POLICY | typeof CNFT_ACTIVITY_POLICY, token: string, quantity: bigint): CnftMint {
  if (quantity === 0n || quantity > 0x7fffffffffffffffn || quantity < -0x8000000000000000n) throw new Error("CNFT auction mint quantity is invalid.");
  return { policy, name: token, quantity, cbor: CNFT_MINT_PROGRAMS[policy], language: "PlutusV1", redeemer: c(quantity > 0n ? 0n : 1n) };
}
function payment(plan: CnftAuctionPlan, recipient: string, v: CnftValue, label: string) { value(amounts(v)); if (positive(v)) plan.outputs.push({ address: addressFor(recipient), value: v, label }); }
function allocate(plan: CnftAuctionPlan, source: CnftAuctionSource, role: CnftAuctionAllocation["role"], address: string | undefined, v: CnftValue) { if (positive(v)) plan.allocations.push({ source: source.sourceRef, role, ...(address ? { address } : {}), value: v }); }
function finish(plan: CnftAuctionPlan): CnftAuctionPlan {
  const owed = plan.outputs.reduce((a, o) => plus(a, o.value, false), empty()), available = amounts(plan.sourceValue), totals = amounts(owed), funding = new Map<string, bigint>();
  for (const m of plan.mint) available.set(m.policy + m.name, (available.get(m.policy + m.name) ?? 0n) + m.quantity);
  for (const [u, q] of totals) { const difference = q - (available.get(u) ?? 0n); if (difference > 0n) funding.set(u, difference); }
  for (const [u, q] of available) if (q < 0n || (totals.get(u) ?? 0n) < q) throw new Error("CNFT auction leaves source Value without a reviewed destination.");
  for (const { source } of plan.sources) { const allocated = plan.allocations.filter(a => refId(a.source) === refId(source.sourceRef)).reduce((a, row) => plus(a, row.value, false), empty()); if (!sameValue(sourceValue(source), allocated)) throw new Error("CNFT auction source allocation is incomplete or duplicated."); }
  plan.externalFunding = value(funding, false); return plan;
}
export function planCnftAuction(input: { auction: CnftAuctionSource; bids?: readonly CnftAuctionSource[]; actorAddress: string; action: CnftAuctionAction; validFromMs: bigint; validToMs: bigint }): CnftAuctionPlan {
  const { auction: source, action, validFromMs, validToMs } = input, d = parseCnftAuction(source), address = Address.fromBech32(input.actorAddress);
  if (!["collect-bids", "close", "emergency-close"].includes(action)) throw new Error("Unknown CNFT auction action.");
  if (address.networkId !== 1 || address.paymentCredential._tag !== "KeyHash" || number(validFromMs) === null || number(validToMs) === null || validFromMs >= validToMs) throw new Error("CNFT auction requires an ordinary actor and authoritative validity interval.");
  const actor = KeyHash.toHex(address.paymentCredential), v = sourceValue(source), bids = input.bids ?? [];
  minus(v, plus(d.value, single("", d.highest?.amount ?? 0n)));
  const plan: CnftAuctionPlan = { action, auction: d, actor, requiredSigner: actor, sources: [{ source, redeemer: c(action === "collect-bids" ? 0n : action === "close" ? 1n : 2n) }], outputs: [], allocations: [], sourceValue: v, externalFunding: empty(), mint: [], winner: null, economicPrice: 0n, validFromMs, validToMs };
  if (action === "collect-bids") return collect(plan, source, bids);
  if (bids.length) throw new Error("CNFT closing cannot include uncollected Escrow sources.");
  if (action === "close" && validFromMs <= d.batcherDeadline) throw new Error("CNFT close requires its batcher deadline to have passed.");
  if (action === "emergency-close" && actor !== d.emergencyKey) throw new Error("CNFT emergency close requires its datum authority.");
  if (action === "emergency-close" || !d.highest) {
    const held = single("", d.highest?.amount ?? 0n), refund = minus(v, held);
    if (d.highest) { payment(plan, d.highest.owner, held, "Held bid returned to bidder"); allocate(plan, source, "maker", addressFor(d.highest.owner), held); }
    payment(plan, d.seller, refund, "Complete auction Value returned to seller"); allocate(plan, source, "maker", addressFor(d.seller), refund); return finish(plan);
  }
  return close(plan, source);
}
function collect(plan: CnftAuctionPlan, auction: CnftAuctionSource, bids: readonly CnftAuctionSource[]): CnftAuctionPlan {
  const d = plan.auction, original = sourceValue(auction);
  if(d.escrow!==CNFT_HASHES["cnft-v3-escrow"]||d.bidPolicy!==CNFT_BID_POLICY)throw new Error("CNFT collection requires authenticated Escrow and BidMinter deployments.");
  if (bids.length === 0 || bids.length > 16) throw new Error("CNFT collection requires one to sixteen existing Escrow bids.");
  const sorted = [...bids].sort((a, b) => a.sourceRef.txHash.localeCompare(b.sourceRef.txHash) || a.sourceRef.index - b.sourceRef.index).reverse(), seen = new Set([refId(auction.sourceRef)]), candidates: Array<{ source: CnftAuctionSource; bid: CnftAuctionBid; value: CnftValue }> = [];
  for (const source of sorted) {
    if (seen.has(refId(source.sourceRef))) throw new Error("Duplicate CNFT auction/bid source."); seen.add(refId(source.sourceRef));
    const escrow = parseCnftEscrowDatum(authenticateSource(source, CNFT_HASHES["cnft-v3-escrow"])), f = escrow && fields(escrow.data, 0n, 4);
    if (!escrow || !f || escrow.unlockingValidator !== CNFT_AUCTION_HASH || escrow.witnessPolicy !== CNFT_BID_POLICY) throw new Error("Escrow bid is not bound to the authenticated auction protocol.");
    const amount = number(f[0], true), wanted = parseCnftValue(f[1]), start = number(f[2]), time = number(f[3]);
    if (amount === null || !wanted || start === null || time === null || start > time || time >= d.deadline) throw new Error("CNFT original bid validity or amount is invalid.");
    minus(wanted, d.value);
    const v = sourceValue(source), witness = CNFT_BID_POLICY + CNFT_HASHES["cnft-v3-escrow"];
    if ((amounts(v).get(witness) ?? 0n) !== 1n || v.lovelace < amount || v.assets.some(a => a.unit.startsWith(CNFT_BID_POLICY) && a.unit !== witness)) throw new Error("CNFT bid lacks one exact witness or its complete ADA.");
    plan.sources.push({ source, redeemer: c(1n) }); plan.sourceValue = plus(plan.sourceValue, v, false); candidates.push({ source, bid: { owner: escrow.owner, amount, time }, value: v });
  }
  let winner = d.highest;
  for (const { bid } of candidates) if (!winner || bid.amount > winner.amount || bid.amount === winner.amount && bid.time < winner.time) winner = bid;
  const old = d.highest?.amount ?? 0n, threshold = d.highest ? old + 1n : d.minimum;
  if (!winner || winner.amount < threshold) throw new Error("CNFT collected high bid does not exceed the reserve/high bid."); plan.winner = winner;
  const next = new Data.Constr({ index: 0n, fields: d.raw.fields.map((f, i) => i === 5 ? c(0n, [c(0n, [hexToBytes(winner!.owner), winner!.amount, winner!.time])]) : f) });
  plan.outputs.push(hashedOutput(auction.sourceAddress, next, plus(original, single("", winner.amount - old)), "Updated auction: highest bid held; assets remain locked"));
  const retained = minus(original, single("", old)); allocate(plan, auction, "continuation", auction.sourceAddress, retained);
  if (d.highest) { payment(plan, d.highest.owner, single("", old), "Previous high bid returned"); allocate(plan, auction, "maker", addressFor(d.highest.owner), single("", old)); }
  for (const row of candidates) {
    const witness = single(CNFT_BID_POLICY + CNFT_HASHES["cnft-v3-escrow"], 1n); let refund = minus(row.value, witness); allocate(plan, row.source, "burn", undefined, witness);
    if (row.bid === winner) { refund = minus(refund, single("", winner.amount)); allocate(plan, row.source, "continuation", auction.sourceAddress, single("", winner.amount)); }
    payment(plan, row.bid.owner, refund, "Escrow bid and complete residual refund"); allocate(plan, row.source, "maker", addressFor(row.bid.owner), refund);
  }
  plan.mint = [mint(CNFT_BID_POLICY, CNFT_HASHES["cnft-v3-escrow"], -BigInt(bids.length))]; return finish(plan);
}
function close(plan: CnftAuctionPlan, source: CnftAuctionSource): CnftAuctionPlan {
  const d = plan.auction, b = d.highest;
  if(!d.percentages.length)throw new Error("CNFT winning close requires authenticated payout percentages.");
  if (b?.owner === d.seller) throw new Error("CNFT seller/high-bid identity cannot satisfy two distinct Activity escrows; emergency recovery is required.");
  if (!b || d.activityPolicy !== CNFT_ACTIVITY_POLICY || d.activityName !== CNFT_ACTIVITY_NAME) throw new Error("CNFT auction Activity deployment is not authenticated.");
  plan.winner = b; plan.economicPrice = b.amount;
  const v = sourceValue(source), boostUnit = d.boostPolicy + d.boostName, boost = single(boostUnit, amounts(v).get(boostUnit) ?? 0n), delivery = d.value, sourceDelivery = value(new Map([...amounts(delivery)].filter(([u]) => u !== boostUnit))), residual = minus(minus(minus(v, boost), sourceDelivery), single("", b.amount));
  payment(plan, b.owner, delivery, "Advertised auction Value delivered to highest bidder"); allocate(plan, source, "taker", addressFor(b.owner), sourceDelivery);
  payment(plan, d.boostKey, boost, "Source Boost forwarded to authenticated recipient"); allocate(plan, source, "protocol", addressFor(d.boostKey), boost);
  payment(plan, d.seller, residual, "Complete incidental auction Value returned to seller"); allocate(plan, source, "maker", addressFor(d.seller), residual);
  const percentages = [...d.percentages].sort((a, b) => a.perMille < b.perMille ? -1 : a.perMille > b.perMille ? 1 : 0); let left = b.amount, denominator = 1000n;
  for (const [index, x] of percentages.entries()) { let q = left; if (index < percentages.length - 1) { if (denominator <= 0n) throw new Error("Invalid CNFT percentage denominator."); q = left * x.perMille / denominator; if (q < 1000000n) q = 1000000n; left -= q; denominator -= x.perMille; } if (q <= 0n) throw new Error("CNFT distribution has nonpositive remainder."); payment(plan, x.key, single("", q), "Winning bid distributed by authenticated percentages"); allocate(plan, source, "maker", addressFor(x.key), single("", q)); }
  const amount = b.amount / 20000000n > 0n ? b.amount / 20000000n : 1n; plan.mint = [mint(CNFT_ACTIVITY_POLICY, CNFT_ACTIVITY_NAME, amount * 2n)];
  for (const owner of [d.seller, b.owner]) plan.outputs.push(hashedOutput(scriptAddressFromHash(ScriptHash.fromHex(CNFT_HASHES["cnft-v3-exchanger"]), "mainnet"), c(0n, [c(0n, [hexToBytes(owner)])]), { lovelace: 2000000n, assets: [{ unit: CNFT_ACTIVITY_POLICY + CNFT_ACTIVITY_NAME, quantity: amount.toString() }] }, "Auction Activity escrow", true));
  return finish(plan);
}
