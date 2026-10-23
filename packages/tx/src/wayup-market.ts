import { Address, Assets, Data, DatumHash, KeyHash, ScriptHash } from "@evolution-sdk/evolution";
import type { NetworkId } from "./network.ts";
import { bytesToHex, hexToBytes } from "./hex.ts";
import { addressFromPlutus } from "./jpg-market.ts";

/**
 * Independently traced from the exact mainnet PlutusV2 program retained in
 * wayup-deployment.json. No first-party source ABI is assumed. Profile gates
 * and final transaction evaluation remain separate from this pure planner.
 */
export const WAYUP_HASH = "a76f0fb801a29f591e9871576508d85b0b5f3c38774f65032f58fdad";
export const WAYUP_FEE_ADDRESS = "addr1q90s3fj0tq89s9e4qu8pk8fvu2dwd9p2k3wvladpw37j9qeg79la6tvt3a2e44s73x0rr6hfpw0zp897mv0w32xxclgs3zy35v";
export const WAYUP_MAX_ORDERS = 10;

export type WayupPayout = { address: string; lovelace: bigint };
export type WayupDatum = { owner: string; payouts: WayupPayout[] };
export type WayupAuthority = { kind: "payment" | "stake"; keyHash: string };
export type WayupOrder = WayupDatum & { kind: "ask"; unit: string; price: bigint; deposit: bigint; sellerAddress: string };
export type WayupPayment = WayupPayout & { label: "Seller" | "Collection royalties" | "Venue fee" };
export type WayupBuyOutput = { address: string; assets: Assets.Assets; datum?: Data.Data };

const maximum = 0xffffffffffffffffn;
const c = (index: number, fields: Data.Data[]) => new Data.Constr({ index: BigInt(index), fields });
const fields = (data: Data.Data | undefined, index: bigint, length: number) => data instanceof Data.Constr && data.index === index && data.fields.length === length ? data.fields : null;

function mainnetAddress(raw: string): Address.Address | null {
  try {
    const address = Address.fromBech32(raw);
    // Address.fromBech32 preserves credential kinds. Pointer/reward addresses
    // have no supported representation in the SDK's Address type.
    return address.networkId === 1 ? address : null;
  } catch { return null; }
}

/** The program compares raw owner bytes to signatories; they are often a stake key. */
export function wayupCancellationAuthority(datum: WayupDatum, walletAddress: string): WayupAuthority | null {
  if (!/^[0-9a-f]{56}$/.test(datum.owner)) return null;
  const address = mainnetAddress(walletAddress);
  if (!address || address.paymentCredential._tag !== "KeyHash") return null;
  if (KeyHash.toHex(address.paymentCredential) === datum.owner) return { kind: "payment", keyHash: datum.owner };
  if (address.stakingCredential?._tag === "KeyHash" && KeyHash.toHex(address.stakingCredential) === datum.owner) return { kind: "stake", keyHash: datum.owner };
  return null;
}

/** Exact C0[list<C0[full Address, positive ADA]>, owner bytes28]. */
export function parseWayupDatum(data: Data.Data, network: NetworkId = "mainnet"): WayupDatum | null {
  if (network !== "mainnet") return null;
  const f = fields(data, 0n, 2), ownerData = f?.[1], list = f?.[0];
  if (!f || !(ownerData instanceof Uint8Array) || ownerData.length !== 28 || !Array.isArray(list) || list.length === 0 || list.length > 32) return null;
  const payouts: WayupPayout[] = [];
  for (const raw of list) {
    const payout = fields(raw, 0n, 2), address = payout ? addressFromPlutus(payout[0]!, network) : null, lovelace = payout?.[1];
    if (!address || typeof lovelace !== "bigint" || lovelace <= 0n || lovelace > maximum) return null;
    payouts.push({ address, lovelace });
  }
  const datum = { owner: bytesToHex(ownerData), payouts };
  return payoutTotal(datum) === null ? null : datum;
}

export function decodeWayupDatum(raw: unknown, network: NetworkId = "mainnet"): WayupDatum | null {
  if (typeof raw !== "string" || raw.length === 0 || raw.length > 200_000 || !/^(?:[0-9a-fA-F]{2})+$/.test(raw)) return null;
  try { return parseWayupDatum(Data.fromCBORHex(raw), network); } catch { return null; }
}

function payoutTotal(datum: WayupDatum): bigint | null {
  if (!/^[0-9a-f]{56}$/.test(datum.owner) || datum.payouts.length === 0 || datum.payouts.length > 32) return null;
  let total = 0n;
  for (const payout of datum.payouts) {
    if (!mainnetAddress(payout.address) || payout.lovelace <= 0n || payout.lovelace > maximum) return null;
    total += payout.lovelace;
    if (total > maximum) return null;
  }
  return total;
}

/** Normal buy branch: integer gross-up, 1 ADA minimum, 10 ADA cap. */
export function wayupMarketplaceFee(datum: WayupDatum): bigint {
  const total = payoutTotal(datum);
  if (total === null) throw new Error("Invalid Wayup payouts.");
  if (total >= 490_000_000n) return 10_000_000n;
  const fee = (1000n * total / 980n) * 20n / 1000n;
  return fee < 1_000_000n ? 1_000_000n : fee;
}

/** Single-NFT ADA asks only; native offers, bundles and token prices are excluded. */
export function classifyWayupOrder(datum: WayupDatum, assets: Assets.Assets): WayupOrder | null {
  const total = payoutTotal(datum);
  const units = Assets.getUnits(assets).filter(unit => unit !== "lovelace");
  const unit = units[0], deposit = Assets.lovelaceOf(assets);
  if (total === null || units.length !== 1 || !unit || !/^[0-9a-f]{56}(?:[0-9a-f]{2}){0,32}$/.test(unit) || Assets.getByUnit(assets, unit) !== 1n || deposit < 0n || deposit > maximum) return null;
  const seller = datum.payouts.find(payout => wayupCancellationAuthority(datum, payout.address) !== null);
  const price = total + wayupMarketplaceFee(datum);
  return seller && price <= maximum ? { ...datum, kind: "ask", unit, price, deposit, sellerAddress: seller.address } : null;
}

/** Preserve duplicate addresses and payout order; each occupies a distinct output. */
export function wayupPayments(datum: WayupDatum): WayupPayment[] {
  return [
    { address: WAYUP_FEE_ADDRESS, lovelace: wayupMarketplaceFee(datum), label: "Venue fee" },
    ...datum.payouts.map(payout => ({ ...payout, label: wayupCancellationAuthority(datum, payout.address) ? "Seller" as const : "Collection royalties" as const })),
  ];
}

export function wayupOrderAddressMatches(address: string, network: NetworkId = "mainnet"): boolean {
  if (network !== "mainnet") return false;
  const parsed = mainnetAddress(address);
  return parsed?.paymentCredential._tag === "ScriptHash" && ScriptHash.toHex(parsed.paymentCredential) === WAYUP_HASH;
}

export const wayupRedeemer = {
  buy: (offset: number): Data.Constr => {
    if (!Number.isSafeInteger(offset) || offset < 0 || offset > 65535) throw new Error("Invalid Wayup payout offset.");
    return c(0, [BigInt(offset)]);
  },
  cancel: (): Data.Constr => c(1, []),
};

/** BLAKE2b-256(serialiseData(own OutputReference)), placed in an inline bytes datum. */
export function wayupPayoutTag(ref: { txHash: string; index: number }): Uint8Array {
  if (!/^[a-f0-9]{64}$/i.test(ref.txHash) || !Number.isSafeInteger(ref.index) || ref.index < 0 || ref.index > 65535) throw new Error("Invalid Wayup spent output reference.");
  return DatumHash.toBytes(Data.toDatumHash(c(0, [c(0, [hexToBytes(ref.txHash)]), BigInt(ref.index)])));
}

/** Pure normal-branch check; minUTxO, conservation, delivery and budgets are separate. */
export function wayupBuyOutputsSatisfied(datum: WayupDatum, ref: { txHash: string; index: number }, offset: number, outputs: readonly WayupBuyOutput[]): boolean {
  try {
    wayupRedeemer.buy(offset);
    const expected = wayupPayments(datum), marker = wayupPayoutTag(ref);
    if (offset + expected.length > outputs.length) return false;
    return expected.every((payout, index) => {
      const output = outputs[offset + index]!;
      if (output.address !== payout.address || Assets.lovelaceOf(output.assets) < payout.lovelace || Assets.getUnits(output.assets).some(unit => unit !== "lovelace")) return false;
      return index === 0 ? output.datum instanceof Uint8Array && bytesToHex(output.datum) === bytesToHex(marker) : output.datum === undefined;
    });
  } catch { return false; }
}
