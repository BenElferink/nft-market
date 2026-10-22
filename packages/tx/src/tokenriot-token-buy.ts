import { authenticateTokenRiotConfig, authenticateTokenRiotOrder, tokenRiotOutsideTimeLock, tokenRiotPayToAddress, tokenRiotPayToFromAddress, tokenRiotRedeemer, type TokenRiotAsset, type TokenRiotInput, type TokenRiotPlan, type TokenRiotValidity } from "./tokenriot-market.ts";

export type TokenRiotTokenBuyPlan = TokenRiotPlan & { priceLovelace: bigint; priceAssets: TokenRiotAsset[]; paymentUnit: string; paymentQuantity: bigint };

/** Native price quantities stay in their original unit. ADA seller funding is
 * computed from actual output minima later; it is never the token quantity. */
export function planTokenRiotTokenBuy(opts: { order: TokenRiotInput; configuration: TokenRiotInput; buyerAddress: string; selectedPaymentUnit?: string; validity: TokenRiotValidity; network?: string }): TokenRiotTokenBuyPlan {
  const order = authenticateTokenRiotOrder(opts.order, opts.network), reference = authenticateTokenRiotConfig(opts.configuration, opts.network), d = order.datum;
  if (d.kind !== "ask" || d.payment.policyId === "" || d.payment.amount === 0n) throw new Error("Token Riot native purchase requires a positive token-priced ask.");
  const buyer = tokenRiotPayToFromAddress(opts.buyerAddress);
  if (buyer.payment === d.owner.payment) throw new Error("Token Riot owners cannot buy their own listing.");
  if (!tokenRiotOutsideTimeLock(d.time, opts.validity)) throw new Error("Token Riot order is timelocked for this validity range.");
  if (opts.order.assets.length !== 1 || BigInt(opts.order.assets[0]!.quantity) !== 1n || BigInt(opts.order.lovelace) <= 0n) throw new Error("Token Riot native purchase requires one NFT and positive source ADA.");
  const exact = d.payment.policyId + d.payment.assetName, unit = d.payment.anyToken === 0n ? exact : opts.selectedPaymentUnit;
  if (unit === undefined || !/^[0-9a-f]{56}(?:[0-9a-f]{2}){0,32}$/.test(unit) || unit.slice(0, 56) !== d.payment.policyId || (d.payment.anyToken === 0n && opts.selectedPaymentUnit !== undefined && opts.selectedPaymentUnit !== exact)) throw new Error("Select a payment token under the Token Riot price policy.");
  const priceAssets = [{ unit, quantity: d.payment.amount.toString() }], escrow = BigInt(opts.order.lovelace), fee = reference.config.serviceFee;
  const royalties = d.royalties.map(r => ({ address: tokenRiotPayToAddress(r.recipient), lovelace: r.lovelace, assets: [], label: "Collection royalties" as const, exactLovelace: false }));
  const royaltyLovelace = royalties.reduce((sum, r) => sum + r.lovelace, 0n);
  if (fee + royaltyLovelace > 0xffffffffffffffffn) throw new Error("Token Riot ADA obligations exceed the ledger range.");
  return { kind: "buy", requiredSigner: buyer.payment, outputs: [
    { address: tokenRiotPayToAddress(d.owner), lovelace: 0n, assets: priceAssets, label: "Seller", exactLovelace: false },
    { address: tokenRiotPayToAddress(buyer), lovelace: escrow, assets: opts.order.assets.map(a => ({ ...a })), label: "NFT delivery", exactLovelace: false },
    { address: tokenRiotPayToAddress(reference.config.cashier), lovelace: fee, assets: [], label: "Venue fee", exactLovelace: false }, ...royalties,
  ], spends: [{ ref: { txHash: opts.order.txHash, index: opts.order.index }, redeemer: tokenRiotRedeemer.buy(buyer, unit.slice(56)) }], configurationRef: { txHash: opts.configuration.txHash, index: opts.configuration.index }, price: 0n, priceLovelace: 0n, priceAssets, paymentUnit: unit, paymentQuantity: d.payment.amount, royaltyLovelace, venueFeeLovelace: fee, escrowLovelace: escrow };
}
