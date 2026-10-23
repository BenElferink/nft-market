import { Address, Assets, Data, DatumHash, KeyHash, ScriptHash } from "@evolution-sdk/evolution";
import type { NetworkId } from "./network.ts";
import { bytesToHex, hexToBytes } from "./hex.ts";

/** Source-pinned JPG contracts. The marketplace fee receiver is not a spending validator. */
export const JPG_V2_HASH = "9068a7a3f008803edac87af1619860f2cdcde40c26987325ace138ad";
export const JPG_V3_HASH = "c727443d77df6cff95dca383994f4c3024d03ff56b02ecc22b0f3f65";
export const JPG_FEE_ADDRESS = "addr1xxzvcf02fs5e282qk3pmjkau2emtcsj5wrukxak3np90n2evjel5h55fgjcxgchp830r7h2l5msrlpt8262r3nvr8eksg6pw3p";

export type JpgExpectedValue = { lovelace: bigint; tokens: Map<string, bigint>; wildcards: Map<string, bigint> };
export type JpgPayout = JpgExpectedValue & { address: string };
export type JpgDatum = { owner: string; payouts: JpgPayout[]; abi: "jpg-v2-swap" | "jpg-v3-ask" };
export type JpgTarget = { kind: "asset"; policyId: string; assetName: string } | { kind: "collection"; policyId: string };
export type JpgOrder = JpgDatum & { kind: "ask"; unit: string; price: bigint; deposit: bigint } | JpgDatum & { kind: "offer"; target: JpgTarget; amount: bigint; sellerLovelace: bigint };
export type JpgPayment = { address: string; lovelace: bigint; label: "Seller" | "Collection royalties" | "Venue fee" };

const maximum = 100_000_000_000_000n;
const constr = (index: number, fields: Data.Data[]) => new Data.Constr({ index: BigInt(index), fields });
const body = (value: Data.Data | undefined, index: bigint, length: number) => value instanceof Data.Constr && value.index === index && value.fields.length === length ? value.fields : null;
const hex = (value: Data.Data | undefined, length?: number) => value instanceof Uint8Array && (length === undefined || value.length === length) ? bytesToHex(value) : null;
const amount = (value: Data.Data | undefined, allowZero = false) => typeof value === "bigint" && value >= (allowZero ? 0n : 1n) && value <= maximum ? value : null;

/** Exact Plutus payment address, including bounded ledger stake pointers. */
export function addressFromPlutus(data: Data.Data, network: NetworkId): string | null {
  const fields = body(data, 0n, 2);
  if (!fields) return null;
  const credential = (raw: Data.Data) => {
    if (!(raw instanceof Data.Constr) || raw.fields.length !== 1 || (raw.index !== 0n && raw.index !== 1n)) return null;
    const hash = hex(raw.fields[0], 28);
    return hash === null ? null : raw.index === 0n ? KeyHash.fromHex(hash) : ScriptHash.fromHex(hash);
  };
  const payment = credential(fields[0]!);
  if (!payment) return null;
  let staking: KeyHash.KeyHash | ScriptHash.ScriptHash | undefined;
  let pointer: Address.StakePointer | undefined;
  if (!body(fields[1], 1n, 0)) {
    const some = body(fields[1], 0n, 1), inline = some ? body(some[0], 0n, 1) : null;
    const pointed = some ? body(some[0], 1n, 3) : null;
    if (pointed) {
      const [slot, txIndex, certIndex] = pointed;
      if (typeof slot !== "bigint" || slot < 0n || slot > 0xffffffffn || typeof txIndex !== "bigint" || txIndex < 0n || txIndex > 0xffffn || typeof certIndex !== "bigint" || certIndex < 0n || certIndex > 0xffffn) return null;
      pointer = { slot: Number(slot), txIndex: Number(txIndex), certIndex: Number(certIndex) };
    } else {
      const parsed = inline ? credential(inline[0]!) : null;
      if (!parsed) return null;
      staking = parsed;
    }
  }
  return Address.toBech32(new Address.Address({ networkId: network === "mainnet" ? 1 : 0, paymentCredential: payment, stakingCredential: staking, pointer }));
}

export function plutusAddress(address: string): Data.Constr {
  const parsed = Address.fromBech32(address);
  const credential = (raw: KeyHash.KeyHash | ScriptHash.ScriptHash) => constr(raw._tag === "KeyHash" ? 0 : 1, [raw.hash]);
  const stake = parsed.pointer ? constr(0, [constr(1, [BigInt(parsed.pointer.slot), BigInt(parsed.pointer.txIndex), BigInt(parsed.pointer.certIndex)])]) : parsed.stakingCredential ? constr(0, [constr(0, [credential(parsed.stakingCredential)])]) : constr(1, []);
  return constr(0, [credential(parsed.paymentCredential), stake]);
}

/** ExpectedValue is a policy -> (wildcard count, exact-token map) tuple, not a Value. */
export function parseJpgExpectedValue(data: Data.Data, maximumQuantity = maximum): JpgExpectedValue | null {
  if (!(data instanceof Map) || data.size === 0 || data.size > 64) return null;
  const tokens = new Map<string, bigint>(), wildcards = new Map<string, bigint>(), policies = new Set<string>();
  let lovelace = 0n;
  for (const [policyData, expected] of data) {
    const policy = hex(policyData);
    const tuple = body(expected, 0n, 2);
    if (policy === null || (policy.length !== 0 && policy.length !== 56) || policies.has(policy) || !tuple || !(tuple[1] instanceof Map) || tuple[1].size > 64) return null;
    policies.add(policy);
    const wildcard = typeof tuple[0] === "bigint" && tuple[0] >= 0n && tuple[0] <= maximumQuantity ? tuple[0] : null;
    if (wildcard === null || (policy === "" && wildcard !== 0n)) return null;
    if (wildcard > 0n) wildcards.set(policy, wildcard);
    const names = new Set<string>();
    for (const [nameData, quantityData] of tuple[1]) {
      const name = hex(nameData), quantity = typeof quantityData === "bigint" && quantityData > 0n && quantityData <= maximumQuantity ? quantityData : null;
      if (name === null || name.length > 64 || names.has(name) || quantity === null || (policy === "" && name !== "")) return null;
      names.add(name);
      if (policy === "") lovelace = quantity; else tokens.set(policy + name, quantity);
    }
    if (wildcard === 0n && names.size === 0) return null;
  }
  return { lovelace, tokens, wildcards };
}

export function parseJpgDatum(data: Data.Data, abi: JpgDatum["abi"], network: NetworkId): JpgDatum | null {
  const fields = body(data, 0n, 2);
  if (!fields) return null;
  const owner = hex(fields[abi === "jpg-v3-ask" ? 1 : 0], 28), list = fields[abi === "jpg-v3-ask" ? 0 : 1];
  if (owner === null || !Array.isArray(list) || list.length === 0 || list.length > 32) return null;
  const payouts: JpgPayout[] = [];
  for (const raw of list) {
    const payout = body(raw, 0n, 2), address = payout ? addressFromPlutus(payout[0]!, network) : null;
    if (!payout || !address) return null;
    const value = abi === "jpg-v3-ask" ? (() => { const lovelace = amount(payout[1]); return lovelace === null ? null : { lovelace, tokens: new Map<string, bigint>(), wildcards: new Map<string, bigint>() }; })() : parseJpgExpectedValue(payout[1]!);
    if (!value) return null;
    payouts.push({ address, ...value });
  }
  return { owner, payouts, abi };
}

export function jpgMarketplaceFee(datum: JpgDatum): bigint {
  if (datum.abi !== "jpg-v3-ask") return 0n;
  return datum.payouts.reduce((sum, payout) => sum + payout.lovelace, 0n) * 50n / 49n / 50n;
}

/** One observable NFT ask or one requested NFT bid; bundles and token swaps fail closed. */
export function classifyJpgOrder(datum: JpgDatum, assets: Assets.Assets): JpgOrder | null {
  const offered = Assets.getUnits(assets).filter(unit => unit !== "lovelace" && Assets.getByUnit(assets, unit) > 0n);
  const requested = datum.payouts.flatMap(payout => [...payout.tokens].map(([unit, quantity]) => ({ unit, quantity, payout })));
  const wildcards = datum.payouts.flatMap(payout => [...payout.wildcards].map(([policyId, quantity]) => ({ policyId, quantity, payout })));
  const requiredAda = datum.payouts.reduce((sum, payout) => sum + payout.lovelace, 0n);
  if (offered.length === 1 && Assets.getByUnit(assets, offered[0]!) === 1n && requested.length === 0 && wildcards.length === 0) {
    if (!datum.payouts.some(payout => paymentOwner(payout.address) === datum.owner && payout.lovelace > 0n)) return null;
    const price = requiredAda + jpgMarketplaceFee(datum);
    return price > 0n && price <= maximum ? { ...datum, kind: "ask", unit: offered[0]!, price, deposit: Assets.lovelaceOf(assets) } : null;
  }
  if (datum.abi !== "jpg-v2-swap" || offered.length !== 0 || requested.length + wildcards.length !== 1) return null;
  const target = requested.length === 1 ? (() => { const item = requested[0]!; return item.quantity === 1n && paymentOwner(item.payout.address) === datum.owner ? { kind: "asset" as const, policyId: item.unit.slice(0, 56), assetName: item.unit.slice(56) } : null; })() : (() => { const item = wildcards[0]!; return item.quantity === 1n && paymentOwner(item.payout.address) === datum.owner ? { kind: "collection" as const, policyId: item.policyId } : null; })();
  const offeredAda = Assets.lovelaceOf(assets), sellerLovelace = offeredAda - requiredAda;
  return target && sellerLovelace > 0n ? { ...datum, kind: "offer", target, amount: offeredAda, sellerLovelace } : null;
}

function paymentOwner(address: string): string | null {
  const credential = Address.fromBech32(address).paymentCredential;
  return credential._tag === "KeyHash" ? KeyHash.toHex(credential) : null;
}

export function jpgPayments(datum: JpgDatum): JpgPayment[] {
  const payouts: JpgPayment[] = datum.payouts.filter(payout => payout.lovelace > 0n).map(payout => ({ address: payout.address, lovelace: payout.lovelace, label: payout.address === JPG_FEE_ADDRESS ? "Venue fee" : paymentOwner(payout.address) === datum.owner ? "Seller" : "Collection royalties" }));
  const fee = jpgMarketplaceFee(datum);
  return fee > 0n ? [{ address: JPG_FEE_ADDRESS, lovelace: fee, label: "Venue fee" }, ...payouts] : payouts;
}

/** Exact V2 wildcard semantics: deduct named tokens first, then count remaining token quantities. */
export function jpgExpectedValueSatisfied(expected: JpgExpectedValue, actual: Assets.Assets): boolean {
  if (Assets.lovelaceOf(actual) < expected.lovelace) return false;
  for (const [unit, quantity] of expected.tokens) if (Assets.getByUnit(actual, unit) < quantity) return false;
  for (const [policyId, quantity] of expected.wildcards) {
    const remaining = Assets.getUnits(actual).filter(unit => unit !== "lovelace" && unit.slice(0, 56) === policyId).reduce((sum, unit) => sum + Assets.getByUnit(actual, unit) - (expected.tokens.get(unit) ?? 0n), 0n);
    if (remaining < quantity) return false;
  }
  return true;
}

export const jpgRedeemer = {
  buy: (abi: JpgDatum["abi"], offset: number): Data.Constr => {
    if (!Number.isSafeInteger(offset) || offset < 0) throw new Error("Invalid JPG payout offset.");
    return abi === "jpg-v3-ask" ? constr(0, [BigInt(offset)]) : constr(1, []);
  },
  cancel: (abi: JpgDatum["abi"]): Data.Constr => constr(abi === "jpg-v3-ask" ? 1 : 0, []),
};

/** V3 uses the hash of Aiken's serialized OutputReference, then an inline bytes datum. */
export function jpgPayoutTag(ref: { txHash: string; index: number }): Uint8Array {
  if (!/^[a-f0-9]{64}$/i.test(ref.txHash) || !Number.isSafeInteger(ref.index) || ref.index < 0 || ref.index > 65535) throw new Error("Invalid JPG spent output reference.");
  return DatumHash.toBytes(Data.toDatumHash(constr(0, [constr(0, [hexToBytes(ref.txHash)]), BigInt(ref.index)])));
}
