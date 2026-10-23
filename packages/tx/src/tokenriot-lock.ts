import { Data } from "@evolution-sdk/evolution";
import { authenticateTokenRiotConfig, authenticateTokenRiotOrder, tokenRiotOutsideTimeLock, tokenRiotPayToAddress, tokenRiotPayToFromAddress, type TokenRiotInput, type TokenRiotPlan, type TokenRiotValidity } from "./tokenriot-market.ts";

export const tokenRiotCancelTimeLockRedeemer = () => new Data.Constr({ index: 8n, fields: [] });

/** Paid owner recovery is a separate branch from free C0 removal. Every source
 * asset and all source ADA return to the exact datum owner address. The caller
 * resolves the live configuration and discloses its cancellation fee/minima. */
export function planTokenRiotCancelTimeLock(opts: { order: TokenRiotInput; configuration: TokenRiotInput; walletAddress: string; validity: TokenRiotValidity; network?: string }): TokenRiotPlan {
  const order = authenticateTokenRiotOrder(opts.order, opts.network), reference = authenticateTokenRiotConfig(opts.configuration, opts.network), d = order.datum;
  const wallet = tokenRiotPayToFromAddress(opts.walletAddress);
  if (d.kind !== "ask" || wallet.payment !== d.owner.payment) throw new Error("Token Riot paid lock recovery requires its ask owner's payment key.");
  if (tokenRiotOutsideTimeLock(d.time, opts.validity)) throw new Error("Unlocked Token Riot orders use ordinary owner removal.");
  if (opts.order.assets.length !== 1 || BigInt(opts.order.assets[0]!.quantity) !== 1n || BigInt(opts.order.lovelace) <= 0n) throw new Error("Token Riot lock recovery requires one NFT and positive source ADA.");
  const escrow = BigInt(opts.order.lovelace), fee = reference.config.cancellationFee;
  return { kind: "unlist", requiredSigner: wallet.payment, outputs: [
    { address: tokenRiotPayToAddress(d.owner), lovelace: escrow, assets: opts.order.assets.map(a => ({ ...a })), label: "Order returned", exactLovelace: false },
    { address: tokenRiotPayToAddress(reference.config.cashier), lovelace: fee, assets: [], label: "Venue fee", exactLovelace: false },
  ], spends: [{ ref: { txHash: opts.order.txHash, index: opts.order.index }, redeemer: tokenRiotCancelTimeLockRedeemer() }], configurationRef: { txHash: opts.configuration.txHash, index: opts.configuration.index }, price: 0n, royaltyLovelace: 0n, venueFeeLovelace: fee, escrowLovelace: escrow };
}
