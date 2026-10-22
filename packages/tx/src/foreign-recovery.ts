import { Data } from "@evolution-sdk/evolution";
import { parseJabRecoveryDatum } from "./jab-recovery.ts";
import { bytesToHex } from "./hex.ts";
import type { NetworkId } from "./network.ts";
import { addressFromPaymentStake } from "./scripts.ts";
import { typedJpgRecoveryPayouts } from "./jpg-recovery.ts";
import { addressFromPlutus } from "./jpg-market.ts";
import { wayupCancellationAuthority } from "./wayup-market.ts";

export type ForeignRecovery = { owner: string; address?: string; redeemer: Data.Constr; authority?: "payment-or-stake" };

/** The cancel branch eagerly decodes the payout types but ignores their
 * economics. A refund address still needs an authenticated owner credential;
 * raw owner bytes alone do not say whether they identify payment or stake. */
function wayupRecoveryAddress(owner: string, payouts: Data.Data[], network: NetworkId): string | null {
  for (const row of payouts) {
    if (!(row instanceof Data.Constr)) return null;
    const rawAddress = row.fields[0]!;
    const address = addressFromPlutus(rawAddress, network);
    if (address && wayupCancellationAuthority({ owner, payouts: [] }, address)) return address;
    if (!(rawAddress instanceof Data.Constr)) continue;
    const payment = rawAddress.fields[0], someStake = rawAddress.fields[1];
    const stake = someStake instanceof Data.Constr && someStake.index === 0n ? someStake.fields[0] : null;
    if (payment instanceof Data.Constr && payment.index === 0n && payment.fields[0] instanceof Uint8Array && bytesToHex(payment.fields[0]) === owner && stake instanceof Data.Constr && stake.index === 1n) {
      // Pointer stake does not authenticate a stake owner. Only the exact
      // payment owner may use its ordinary same-key enterprise refund.
      return addressFromPaymentStake(owner, null, network);
    }
  }
  return null;
}

/** Cancellation authority only: no price, payout or target is inferred. The
 * caller authenticates the exact deployed script/raw datum and returns every
 * original asset and ADA before independently evaluating the final body.
 * This authority parser imposes no signed bound on the source output Value;
 * ledger output quantities remain positive uint64, independently of mint. */
export function parseForeignRecovery(data: Data.Data, profile: string, network: NetworkId): ForeignRecovery | null {
  if (network !== "mainnet" || !(data instanceof Data.Constr) || data.index !== 0n) return null;
  const fields = data.fields;
  let owner: string | null = null, address: string | undefined;
  let authority: ForeignRecovery["authority"];
  const key = (raw: Data.Data | undefined) => raw instanceof Uint8Array && raw.length === 28 ? bytesToHex(raw) : null;
  if (profile === "jpg-v2-swap" && fields.length === 2 && typedJpgRecoveryPayouts(fields[1], profile)) owner = key(fields[0]);
  else if (profile === "jpg-v3-ask" && fields.length === 2 && typedJpgRecoveryPayouts(fields[0], profile)) owner = key(fields[1]);
  else if ((profile === "jab-instant-buy" && fields.length === 5) || (profile === "jab-offer" && fields.length === 6)) {
    const decoded = parseJabRecoveryDatum(data, profile, network);
    if (!decoded) return null;
    owner = decoded.owner; address = decoded.address;
  } else if (profile === "wayup-ask" && fields.length === 2 && Array.isArray(fields[0]) && typedJpgRecoveryPayouts(fields[0], "jpg-v3-ask")) {
    owner = key(fields[1]);
    if (owner === null) return null;
    const refund = wayupRecoveryAddress(owner, fields[0], network);
    if (!refund) return null;
    address = refund;
    authority = "payment-or-stake";
  }
  return owner === null ? null : { owner, address:address ?? addressFromPaymentStake(owner,null,network), redeemer: new Data.Constr({ index: profile === "jpg-v2-swap" ? 0n : 1n, fields: [] }), ...(authority ? { authority } : {}) };
}
