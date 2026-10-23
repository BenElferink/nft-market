import { Address, Data, KeyHash } from "@evolution-sdk/evolution";
import { addressFromPlutus } from "./jpg-market.ts";
import { bytesToHex } from "./hex.ts";
import type { NetworkId } from "./network.ts";
import { addressFromPaymentStake } from "./scripts.ts";

export type JabRecoveryDatum = { owner: string; address: string; target?: { kind: "asset" | "collection"; policyId: string; assetName?: string } };
const fields = (data: Data.Data | undefined, index: bigint, count: number) => data instanceof Data.Constr && data.index === index && data.fields.length === count ? data.fields : null;
function credential(data: Data.Data | undefined): boolean { return data instanceof Data.Constr && (data.index === 0n || data.index === 1n) && data.fields.length === 1 && data.fields[0] instanceof Uint8Array; }
function typedAddress(data: Data.Data | undefined): boolean {
  const f = fields(data, 0n, 2);
  if (!f || !credential(f[0])) return false;
  if (fields(f[1], 1n, 0)) return true;
  const some = fields(f[1], 0n, 1), inline = some && fields(some[0], 0n, 1), pointer = some && fields(some[0], 1n, 3);
  return Boolean(inline && credential(inline[0]) || pointer && pointer.every(value => typeof value === "bigint"));
}
function withdrawal(data: Data.Data | undefined): boolean {
  const address = fields(data, 0n, 1);
  if (address) return typedAddress(address[0]);
  const token = fields(data, 1n, 1), pair = token && fields(token[0], 0n, 2);
  return Boolean(pair && pair[0] instanceof Uint8Array && typeof pair[1] === "bigint");
}
function option(data: Data.Data | undefined, validate: (value: Data.Data | undefined) => boolean): boolean { const some = fields(data, 0n, 1); return Boolean(fields(data, 1n, 0) || some && validate(some[0])); }
function royalty(data: Data.Data | undefined): boolean { const f = fields(data, 0n, 2); return Boolean(f && typeof f[0] === "bigint" && withdrawal(f[1])); }
function wanted(data: Data.Data | undefined): boolean {
  const any = fields(data, 1n, 1), specific = fields(data, 0n, 1), asset = specific && fields(specific[0], 0n, 2);
  return Boolean(any && any[0] instanceof Uint8Array || asset && asset.every(value => value instanceof Uint8Array));
}

/** Exact deployed V2 cancellation still type-decodes every datum field. These
 * checks intentionally impose no buy/fill price, rate or escrow constraints.
 * Valid full owner addresses, including pointers, are preserved. Typed pointer
 * data outside address bounds retains payment-key-only owner recovery. The
 * actual source Value and original datum authentication belong to the caller. */
export function parseJabRecoveryDatum(data: Data.Data, profile: string, network: NetworkId): JabRecoveryDatum | null {
  if (network !== "mainnet" || profile !== "jab-instant-buy" && profile !== "jab-offer") return null;
  const offer = profile === "jab-offer", f = fields(data, 0n, offer ? 6 : 5);
  if (!f || !typedAddress(f[0]) || !withdrawal(f[1]) || !option(f[2], withdrawal) || typeof f[3] !== "bigint" || offer && !wanted(f[4]) || !option(f[offer ? 5 : 4], royalty)) return null;
  let address = addressFromPlutus(f[0]!, network);
  if (!address) {
    const owner = fields(f[0], 0n, 2), payment = owner && fields(owner[0], 0n, 1), some = owner && fields(owner[1], 0n, 1), pointer = some && fields(some[0], 1n, 3);
    if (!payment || !(payment[0] instanceof Uint8Array) || payment[0].length !== 28 || !pointer) return null;
    // Pointer staking data is not cancellation authority. Refund to an
    // ordinary enterprise address for the exact authenticated payment key.
    address = addressFromPaymentStake(bytesToHex(payment[0]), null, network);
  }
  const payment = Address.fromBech32(address).paymentCredential;
  if (payment._tag !== "KeyHash") return null;
  const result: JabRecoveryDatum = { owner: KeyHash.toHex(payment), address };
  if (offer) {
    const any = fields(f[4], 1n, 1), specific = fields(f[4], 0n, 1), asset = specific && fields(specific[0], 0n, 2);
    if (any?.[0] instanceof Uint8Array && any[0].length === 28) result.target = { kind: "collection", policyId: bytesToHex(any[0]) };
    else if (asset?.[0] instanceof Uint8Array && asset[0].length === 28 && asset[1] instanceof Uint8Array && asset[1].length <= 32) result.target = { kind: "asset", policyId: bytesToHex(asset[0]), assetName: bytesToHex(asset[1]) };
  }
  return result;
}
