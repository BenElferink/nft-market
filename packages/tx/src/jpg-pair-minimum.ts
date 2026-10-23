import { Assets, type Data } from "@evolution-sdk/evolution";
import { blake2b } from "@noble/hashes/blake2.js";
import type { ProtocolParameters } from "@evolution-sdk/evolution/sdk/provider/Provider";
import { hexToBytes } from "./hex.ts";
import { normalizeForeignOutput, type ForeignSettlement } from "./foreign-settlement.ts";

type Ref = { txHash: string; index: number };
export const JPG_PAIR_SELLER_FLOOR = 2_000_000n;

/** Versioned source-bound role marker; ordinary wallet change has no authority. */
export function jpgPairProceedsTag(ask: Ref, offer: Ref): Uint8Array {
  if (ask.txHash === offer.txHash && ask.index === offer.index) throw new Error("JPG pair requires distinct source orders.");
  const domain = new TextEncoder().encode("aggro:jpg-v2-pair-proceeds:v1\0");
  const payload = new Uint8Array(domain.length + 68);
  payload.set(domain);
  let offset = domain.length;
  for (const ref of [ask, offer]) {
    if (!/^[a-f0-9]{64}$/.test(ref.txHash) || !Number.isInteger(ref.index) || ref.index < 0 || ref.index > 65535) throw new Error("Invalid JPG pair source reference.");
    payload.set(hexToBytes(ref.txHash), offset);
    payload[offset + 32] = ref.index >>> 8;
    payload[offset + 33] = ref.index & 255;
    offset += 34;
  }
  return blake2b(payload, { dkLen: 32 });
}

/** Only ordinary-minimum increases use the source-bound floor. Economic seller
 * credit stays raw; the full ledger payout is separately funded and disclosed. */
export function normalizeJpgPairProceeds(settlement: ForeignSettlement, pair: { ask: Ref; offer: Ref; rawSeller: bigint }, protocol: ProtocolParameters): ForeignSettlement {
  if (pair.rawSeller <= 0n) throw new Error("JPG offer has no positive seller proceeds.");
  if (settlement.seller === pair.rawSeller) return settlement;
  if (pair.rawSeller >= JPG_PAIR_SELLER_FLOOR || settlement.seller < pair.rawSeller) throw new Error("JPG seller normalization exceeds the supported floor.");
  const sellers = settlement.outputs.filter(output => output.label === "Seller");
  if (sellers.length !== 1 || sellers[0]!.datum !== undefined || Assets.getUnits(sellers[0]!.assets).some(unit => unit !== "lovelace")) throw new Error("Ambiguous JPG seller output.");
  const original = sellers[0]!;
  const terms = settlement.terms.payouts.filter(row => row.label === "Seller");
  if (terms.length !== 1 || terms[0]!.address !== original.address) throw new Error("Ambiguous JPG seller terms.");
  const datum: Data.Data = jpgPairProceedsTag(pair.ask, pair.offer);
  const output = normalizeForeignOutput({ ...original, assets: Assets.fromLovelace(JPG_PAIR_SELLER_FLOOR), datum }, protocol);
  if (Assets.lovelaceOf(output.assets) !== JPG_PAIR_SELLER_FLOOR) throw new Error("Current JPG seller output minimum exceeds the versioned floor.");
  return { ...settlement, seller: pair.rawSeller, price: settlement.price - settlement.seller + pair.rawSeller, outputs: settlement.outputs.map(row => row === original ? output : row), terms: { ...settlement.terms, sellerLovelace: pair.rawSeller.toString(), payouts: settlement.terms.payouts.map(row => row.label === "Seller" ? { ...row, lovelace: JPG_PAIR_SELLER_FLOOR.toString() } : row) } };
}
