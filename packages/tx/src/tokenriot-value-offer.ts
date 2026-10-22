import { authenticateTokenRiotConfig, authenticateTokenRiotOrder, tokenRiotOutsideTimeLock, tokenRiotPayToAddress, tokenRiotPayToFromAddress, tokenRiotRedeemer, type TokenRiotAsset, type TokenRiotInput, type TokenRiotPlan, type TokenRiotValidity } from "./tokenriot-market.ts";

export type TokenRiotValueOfferPlan = TokenRiotPlan & { priceAssets: TokenRiotAsset[] };
const sameRef = (a: TokenRiotInput, b: TokenRiotInput | { txHash: string; index: number }) => a.txHash === b.txHash && a.index === b.index;

/** C7+C4 exchanges both complete source Values. Offering.payment selects no
 * price in this branch; the actual live offered Value is the economic offer. */
export function planTokenRiotValueOffer(opts: { ask: TokenRiotInput; offer: TokenRiotInput; configuration: TokenRiotInput; walletAddress: string; validity: TokenRiotValidity; network?: string }): TokenRiotValueOfferPlan {
  const ask = authenticateTokenRiotOrder(opts.ask, opts.network), offer = authenticateTokenRiotOrder(opts.offer, opts.network), config = authenticateTokenRiotConfig(opts.configuration, opts.network);
  const d = ask.datum, bid = offer.datum, seller = tokenRiotPayToFromAddress(opts.walletAddress);
  if (d.kind !== "ask" || bid.kind !== "offer" || opts.ask.address !== opts.offer.address || sameRef(opts.ask, opts.offer) || !sameRef(opts.ask, bid.target) || bid.flag === 0n) throw new Error("Token Riot offer must bind its exact live ask and remove to its owner.");
  if (seller.payment !== d.owner.payment || seller.payment === bid.owner.payment) throw new Error("Token Riot offer requires its distinct ask owner's signature.");
  if (!tokenRiotOutsideTimeLock(d.time, opts.validity)) throw new Error("Token Riot order is timelocked for this validity range.");
  if (opts.ask.assets.length !== 1 || BigInt(opts.ask.assets[0]!.quantity) !== 1n || BigInt(opts.ask.lovelace) <= 0n || BigInt(opts.offer.lovelace) <= 0n) throw new Error("Token Riot acceptance requires one source NFT and positive source ADA.");
  const price = BigInt(opts.offer.lovelace), escrow = BigInt(opts.ask.lovelace), priceAssets = opts.offer.assets.map(a => ({ ...a })), fee = config.config.serviceFee;
  if (price + escrow > 0xffffffffffffffffn) throw new Error("Token Riot source ADA exceeds the ledger range.");
  return { kind: "acceptOffer", requiredSigner: seller.payment, outputs: [
    { address: tokenRiotPayToAddress(d.owner), lovelace: price, assets: priceAssets, label: "Seller", exactLovelace: false },
    { address: tokenRiotPayToAddress(bid.owner), lovelace: escrow, assets: opts.ask.assets.map(a => ({ ...a })), label: "NFT delivery", exactLovelace: false },
    { address: tokenRiotPayToAddress(config.config.cashier), lovelace: fee, assets: [], label: "Venue fee", exactLovelace: false },
  ], spends: [{ ref: { txHash: opts.ask.txHash, index: opts.ask.index }, redeemer: tokenRiotRedeemer.acceptOffer(opts.offer) }, { ref: { txHash: opts.offer.txHash, index: opts.offer.index }, redeemer: tokenRiotRedeemer.completeOffer() }], configurationRef: { txHash: opts.configuration.txHash, index: opts.configuration.index }, price, priceAssets, royaltyLovelace: 0n, venueFeeLovelace: fee, escrowLovelace: escrow + price };
}

export function planTokenRiotCancelValueOffer(opts: { order: TokenRiotInput; walletAddress: string; network?: string }): TokenRiotPlan {
  const order = authenticateTokenRiotOrder(opts.order, opts.network), d = order.datum, wallet = tokenRiotPayToFromAddress(opts.walletAddress);
  if (d.kind !== "offer" || wallet.payment !== d.owner.payment || BigInt(opts.order.lovelace) <= 0n) throw new Error("Token Riot offer cancellation requires its owner and complete live Value.");
  const escrow = BigInt(opts.order.lovelace);
  return { kind: "cancelOffer", requiredSigner: wallet.payment, outputs: [{ address: tokenRiotPayToAddress(d.owner), lovelace: escrow, assets: opts.order.assets.map(a => ({ ...a })), label: "Order returned", exactLovelace: false }], spends: [{ ref: { txHash: opts.order.txHash, index: opts.order.index }, redeemer: tokenRiotRedeemer.remove() }], configurationRef: null, price: 0n, royaltyLovelace: 0n, venueFeeLovelace: 0n, escrowLovelace: escrow };
}
