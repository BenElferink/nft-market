import { tokenRiotTypedOffering } from "./tokenriot-raw-peer.ts";
import { Assets, Data } from "@evolution-sdk/evolution";
import { normalizeForeignOutput } from "./foreign-settlement.ts";
const nativeRows = (assets: Assets.Assets) => Assets.getUnits(assets).filter(u=>u!=="lovelace").sort().map(unit=>({unit,quantity:Assets.getByUnit(assets,unit).toString()}));
import { tokenRiotCancelTimeLockRedeemer } from "./tokenriot-lock.ts";
import type { MarketOrderManifest, MarketSourceAllocation, MarketPaymentSelection } from "@aggro/types";
import { assertMarketOrderManifest, canonicalMarketOrderId, resolveMarketOrderPayments } from "./market-order-manifest.ts";
import { authenticateTokenRiotConfig, authenticateTokenRiotInput, parseTokenRiotDatum, TOKENRIOT_MARKET_HASH, tokenRiotOutsideTimeLock, tokenRiotPayToAddress, tokenRiotPayToFromAddress, tokenRiotRedeemer, type TokenRiotAuthenticatedOrder, type TokenRiotAsset, type TokenRiotInput, type TokenRiotPlan, type TokenRiotValidity } from "./tokenriot-market.ts";

type CompleteAuthenticatedOrder = Omit<TokenRiotAuthenticatedOrder,"datum"> & {datum:TokenRiotAuthenticatedOrder["datum"] & {recoveryTerms?:true}};
export type TokenRiotValueOrder = { manifest: MarketOrderManifest; datum: CompleteAuthenticatedOrder["datum"] };
export type TokenRiotCompletePlan = TokenRiotPlan & { manifest: MarketOrderManifest; targetManifest?: MarketOrderManifest; priceAssets: TokenRiotAsset[] };
const rawAssets = (assets: readonly TokenRiotAsset[]) => assets.map(a => ({ unit: a.unit, quantity: a.quantity.toString() })).sort((a,b)=>a.unit.localeCompare(b.unit));
const max = 0xffffffffffffffffn;
/** The original signed pAmt is typed source data for C0/C8/C7. Only the
 * separate commercial guard can authorize C6; no datum bytes are rewritten. */
export function authenticateTokenRiotCompleteOrder(source: TokenRiotInput): CompleteAuthenticatedOrder {
  const raw=authenticateTokenRiotInput(source,TOKENRIOT_MARKET_HASH,"mainnet"), normal=parseTokenRiotDatum(raw.data);
  if(normal)return {input:source,datum:normal,datumCbor:raw.datumCbor,datumHash:raw.datumHash};
  const offering=tokenRiotTypedOffering(raw.data);
  if(offering)return {input:source,datum:offering,datumCbor:raw.datumCbor,datumHash:raw.datumHash};
  const fields=(v:Data.Data|undefined,n:number)=>v instanceof Data.Constr&&v.index===0n&&v.fields.length===n?v.fields:null;
  const bytes=(v:Data.Data|undefined,min:number,max:number)=>v instanceof Uint8Array&&v.length>=min&&v.length<=max?v:null;
  const signed=(v:Data.Data|undefined)=>typeof v==="bigint"&&v>-(1n<<256n)&&v<(1n<<256n)?v:null;
  const unsigned=(v:Data.Data|undefined)=>typeof v==="bigint"&&v>=0n&&v<=max?v:null;
  const hex=(v:Uint8Array)=>Array.from(v,b=>b.toString(16).padStart(2,"0")).join("");
  const f=fields(raw.data,4),owner=f&&fields(f[0],2),p=f&&fields(f[1],4),time=f&&fields(f[2],2),royalty=f&&fields(f[3],2);
  const ownerKey=owner&&bytes(owner[0],28,28),ownerStake=owner&&bytes(owner[1],0,28),policy=p&&bytes(p[0],0,4096),name=p&&bytes(p[1],0,4096),amount=p&&signed(p[2]),anyToken=p&&signed(p[3]),start=time&&unsigned(time[0]),end=time&&unsigned(time[1]);
  if(!ownerKey||!ownerStake||ownerStake.length!==0&&ownerStake.length!==28||!policy||!name||amount===null||anyToken===null||start===null||end===null||start>end||!royalty||!Array.isArray(royalty[0])||!Array.isArray(royalty[1])||royalty[0].length>32||royalty[1].length>32)throw new Error("Unsupported typed Token Riot recovery datum.");
  for(const rawRecipient of royalty[0]){const recipient=fields(rawRecipient,2);if(!recipient||!bytes(recipient[0],0,4096)||!bytes(recipient[1],0,4096))throw new Error("Unsupported typed Token Riot royalty record.");}
  if(royalty[1].some(v=>signed(v)===null))throw new Error("Unsupported typed Token Riot royalty integer.");
  return {input:source,datum:{kind:"ask",recoveryTerms:true,owner:{payment:hex(ownerKey),stake:hex(ownerStake)},payment:{policyId:hex(policy),assetName:hex(name),amount,anyToken},time:{start,end},royalties:[]},datumCbor:raw.datumCbor,datumHash:raw.datumHash};
}
export function tokenRiotCommercialPrice(d:CompleteAuthenticatedOrder["datum"]):boolean{return !d.recoveryTerms&&d.kind==="ask"&&d.payment.amount>0n&&d.payment.amount<=max&&(d.payment.policyId!==""||d.payment.assetName===""&&d.payment.anyToken===0n);}

export function parseTokenRiotValueOrder(source: TokenRiotInput, target?: TokenRiotInput): TokenRiotValueOrder {
  const auth = authenticateTokenRiotCompleteOrder(source), d = auth.datum, owner = tokenRiotPayToAddress(d.owner);
  const manifest: MarketOrderManifest = { version: 1, orderId: canonicalMarketOrderId("tokenriot-market", source), network: "mainnet", profile: "tokenriot-market", source: { ref: { txHash: source.txHash, index: source.index }, address: source.address, datumHash: auth.datumHash, value: { lovelace: source.lovelace.toString(), assets: rawAssets(source.assets) } }, makerAuthority: d.owner.payment, refundAddress: owner, offered: rawAssets(source.assets), obligations: [] };
  if (d.kind === "ask") {
    if (tokenRiotCommercialPrice(d)) {
    const row: MarketOrderManifest["obligations"][number] = { payoutIndex: 0, address: owner, exact: { lovelace: "0" } };
    if (!d.payment.policyId) {
      if (d.payment.assetName || d.payment.anyToken !== 0n) throw new Error("ADA price cannot select a native token.");
      row.exact.lovelace = d.payment.amount.toString();
    } else if (d.payment.anyToken === 0n) row.exact.assets = [{ unit: d.payment.policyId+d.payment.assetName, quantity: d.payment.amount.toString() }];
    else row.wildcards = [{ policyId: d.payment.policyId, quantity: d.payment.amount.toString() }];
    manifest.obligations.push(row);
    }
    for (const royalty of d.royalties) manifest.obligations.push({ payoutIndex: manifest.obligations.length, address: tokenRiotPayToAddress(royalty.recipient), exact: { lovelace: royalty.lovelace.toString() } });
  } else if (target) {
    const ask = authenticateTokenRiotCompleteOrder(target);
    if (ask.datum.kind !== "ask" || target.txHash !== d.target.txHash || target.index !== d.target.index || source.address !== target.address) throw new Error("Token Riot Value offer requires its exact authenticated Swappable target.");
    manifest.obligations.push({ payoutIndex: 0, address: owner, exact: { lovelace: target.lovelace.toString(), assets: rawAssets(target.assets) } });
  }
  assertMarketOrderManifest(manifest);
  return { manifest, datum: d };
}
export function tokenRiotCompleteAllocation(order: TokenRiotValueOrder, address: string, role: MarketSourceAllocation["role"]): MarketOrderManifest {
  const manifest = structuredClone(order.manifest);
  if (role === "maker") manifest.offered = [];
  manifest.sourceAllocations = [{ role, address, value: structuredClone(manifest.source.value) }];
  assertMarketOrderManifest(manifest);
  return manifest;
}
export function tokenRiotCompletePaymentUnit(order: TokenRiotValueOrder, selections: readonly MarketPaymentSelection[] = [], legacyChoice?: string): string | undefined {
  if (order.datum.kind !== "ask") throw new Error("Token Riot selection requires a Swappable source.");
  const d = order.datum;
  const payments = resolveMarketOrderPayments(order.manifest,selections), assets = payments[0]?.value.assets ?? [];
  if (!d.payment.policyId) {
    if (legacyChoice) throw new Error("ADA price selects no token.");
    return undefined;
  }
  if (assets.length !== 1 || assets[0]!.quantity !== d.payment.amount.toString() || assets[0]!.unit.slice(0,56) !== d.payment.policyId || legacyChoice !== undefined && legacyChoice !== assets[0]!.unit) throw new Error("Token Riot requires one explicit complete payment unit.");
  return assets[0]!.unit;
}
export function planTokenRiotCompleteBuy(opts: { order: TokenRiotInput; configuration: TokenRiotInput; buyerAddress: string; selectedPaymentUnit?: string; validity?: TokenRiotValidity }): TokenRiotCompletePlan {
  const o = parseTokenRiotValueOrder(opts.order), cfg = authenticateTokenRiotConfig(opts.configuration), d = o.datum, buyer = tokenRiotPayToFromAddress(opts.buyerAddress);
  if (d.kind !== "ask" || !tokenRiotCommercialPrice(d) || buyer.payment === d.owner.payment) throw new Error("Token Riot Value buy requires a distinct buyer.");
  if (opts.validity && !tokenRiotOutsideTimeLock(d.time,opts.validity)) throw new Error("Token Riot source is timelocked.");
  let price = 0n, fee = cfg.config.serviceFee, token = "", priceAssets: TokenRiotAsset[] = [];
  if (!d.payment.policyId) {
    if (opts.selectedPaymentUnit !== undefined && opts.selectedPaymentUnit !== "") throw new Error("ADA price selects no native token.");
    price = d.payment.amount;
    fee = price / cfg.config.serviceDivisor > fee ? price / cfg.config.serviceDivisor : fee;
  } else {
    const exact = d.payment.policyId+d.payment.assetName, unit = d.payment.anyToken === 0n ? exact : opts.selectedPaymentUnit;
    if (unit === undefined || !/^[a-f0-9]{56}(?:[a-f0-9]{2}){0,32}$/.test(unit) || unit.slice(0,56) !== d.payment.policyId || d.payment.anyToken === 0n && opts.selectedPaymentUnit !== undefined && opts.selectedPaymentUnit !== exact) throw new Error("Select one complete Token Riot payment unit.");
    token = unit.slice(56); priceAssets = [{ unit, quantity: d.payment.amount.toString() }];
  }
  const royaltyLovelace = d.royalties.reduce((sum,r)=>sum+r.lovelace,0n), escrowLovelace = BigInt(opts.order.lovelace);
  const outputs: TokenRiotPlan["outputs"] = [
    { address: tokenRiotPayToAddress(d.owner), lovelace: price, assets: priceAssets, label: "Seller", exactLovelace: !d.payment.policyId },
    { address: tokenRiotPayToAddress(buyer), lovelace: escrowLovelace, assets: rawAssets(opts.order.assets), label: "NFT delivery", exactLovelace: false },
    { address: tokenRiotPayToAddress(cfg.config.cashier), lovelace: fee, assets: [], label: "Venue fee", exactLovelace: false },
    ...d.royalties.map(r=>({ address: tokenRiotPayToAddress(r.recipient), lovelace: r.lovelace, assets: [], label: "Collection royalties" as const, exactLovelace: false })),
  ];
  if (outputs.some(o=>o.lovelace<0n || o.lovelace>max)) throw new Error("Token Riot physical output exceeds its ledger bound.");
  return { kind: "buy", requiredSigner: buyer.payment, outputs, spends: [{ ref: opts.order, redeemer: tokenRiotRedeemer.buy(buyer,token) }], configurationRef: { txHash: opts.configuration.txHash, index: opts.configuration.index }, price, priceAssets, royaltyLovelace, venueFeeLovelace: fee, escrowLovelace, manifest: tokenRiotCompleteAllocation(o,tokenRiotPayToAddress(buyer),"taker") };
}
export function planTokenRiotCompleteRemove(opts: { order: TokenRiotInput; configuration?: TokenRiotInput; walletAddress: string; validity: TokenRiotValidity }): TokenRiotCompletePlan {
  const o = parseTokenRiotValueOrder(opts.order), d = o.datum, actor = tokenRiotPayToFromAddress(opts.walletAddress);
  if (actor.payment !== d.owner.payment) throw new Error("Token Riot Value exit requires its owner.");
  let configurationRef: TokenRiotPlan["configurationRef"] = null, fee = 0n, redeemer = tokenRiotRedeemer.remove();
  const outputs: TokenRiotPlan["outputs"] = [{ address: tokenRiotPayToAddress(d.owner), lovelace: BigInt(opts.order.lovelace), assets: rawAssets(opts.order.assets), label: "Order returned", exactLovelace: false }];
  if (d.kind === "ask" && !tokenRiotOutsideTimeLock(d.time,opts.validity)) {
    if (!opts.configuration) throw new Error("Locked Token Riot Value exit requires current configuration.");
    const cfg = authenticateTokenRiotConfig(opts.configuration); fee = cfg.config.cancellationFee;
    configurationRef = { txHash: opts.configuration.txHash, index: opts.configuration.index };
    outputs.push({ address: tokenRiotPayToAddress(cfg.config.cashier), lovelace: fee, assets: [], label: "Venue fee", exactLovelace: false });
    redeemer = tokenRiotCancelTimeLockRedeemer();
  }
  return { kind: d.kind === "ask" ? "unlist" : "cancelOffer", requiredSigner: actor.payment, outputs, spends: [{ ref: opts.order, redeemer }], configurationRef, price: 0n, priceAssets: [], royaltyLovelace: 0n, venueFeeLovelace: fee, escrowLovelace: BigInt(opts.order.lovelace), manifest: tokenRiotCompleteAllocation(o,o.manifest.refundAddress,"maker") };
}
export function planTokenRiotCompleteOffer(opts: { ask: TokenRiotInput; offer: TokenRiotInput; configuration: TokenRiotInput; walletAddress: string; validity?: TokenRiotValidity }): TokenRiotCompletePlan {
  const ask = parseTokenRiotValueOrder(opts.ask), offer = parseTokenRiotValueOrder(opts.offer,opts.ask), cfg = authenticateTokenRiotConfig(opts.configuration), d = ask.datum, b = offer.datum, actor = tokenRiotPayToFromAddress(opts.walletAddress);
  if (d.kind !== "ask" || b.kind !== "offer" || b.flag === 0n || actor.payment !== d.owner.payment || actor.payment === b.owner.payment || opts.ask.txHash === opts.offer.txHash && opts.ask.index === opts.offer.index) throw new Error("Token Riot Value fill requires its distinct bound ask owner and wallet exit.");
  if (opts.validity && !tokenRiotOutsideTimeLock(d.time,opts.validity)) throw new Error("Token Riot source is timelocked.");
  const price = BigInt(opts.offer.lovelace), escrow = BigInt(opts.ask.lovelace), priceAssets = rawAssets(opts.offer.assets), fee = cfg.config.serviceFee;
  return { kind: "acceptOffer", requiredSigner: actor.payment, outputs: [
    { address: tokenRiotPayToAddress(d.owner), lovelace: price, assets: priceAssets, label: "Seller", exactLovelace: false },
    { address: tokenRiotPayToAddress(b.owner), lovelace: escrow, assets: rawAssets(opts.ask.assets), label: "NFT delivery", exactLovelace: false },
    { address: tokenRiotPayToAddress(cfg.config.cashier), lovelace: fee, assets: [], label: "Venue fee", exactLovelace: false },
  ], spends: [{ ref: opts.ask, redeemer: tokenRiotRedeemer.acceptOffer(opts.offer) },{ ref: opts.offer, redeemer: tokenRiotRedeemer.completeOffer() }], configurationRef: { txHash: opts.configuration.txHash, index: opts.configuration.index }, price, priceAssets, royaltyLovelace: 0n, venueFeeLovelace: fee, escrowLovelace: price+escrow, manifest: tokenRiotCompleteAllocation(offer,ask.manifest.refundAddress,"taker"), targetManifest: tokenRiotCompleteAllocation(ask,offer.manifest.refundAddress,"taker") };
}

// Normalize ledger outputs without converting their minimum ADA into price.
export function tokenRiotCompleteView(plan: TokenRiotCompletePlan, protocol: Parameters<typeof normalizeForeignOutput>[1], wallet: string, action: "buy"|"unlist"|"accept-offer"|"cancel-offer", primary: TokenRiotInput): { outputs: import("./foreign-settlement.ts").ForeignOutput[]; terms: import("./foreign-settlement.ts").ForeignTerms; payouts: import("@aggro/types").Payout[]; minimum: bigint } {
  const ordered = [...plan.outputs.filter(p=>p.label!=="NFT delivery"),...plan.outputs.filter(p=>p.label==="NFT delivery")];
  let minimum = 0n;
  const outputs = ordered.map(p=>{
    let assets = Assets.fromLovelace(p.lovelace);
    for (const a of p.assets) assets = Assets.merge(assets,Assets.fromHexStrings(a.unit.slice(0,56),a.unit.slice(56),BigInt(a.quantity)));
    const label = p.label==="NFT delivery" ? action==="accept-offer" ? "ADA with the offeror's NFT" : "ADA with your NFT" : p.label==="Order returned" ? "Returned to you" : p.label;
    const out = normalizeForeignOutput({ address:p.address,assets,label },protocol);
    if (p.exactLovelace && Assets.lovelaceOf(out.assets)!==p.lovelace) throw new Error("Token Riot exact seller price is below the current minimum UTxO.");
    minimum += Assets.lovelaceOf(out.assets)-p.lovelace;
    return out;
  });
  const delivery=outputs.find(p=>p.label==="ADA with your NFT" || p.label==="ADA with the offeror's NFT");
  const terms: import("./foreign-settlement.ts").ForeignTerms = { payouts:outputs.filter(p=>["Seller","Venue fee","Collection royalties"].includes(p.label)).map(p=>({ address:p.address,lovelace:Assets.lovelaceOf(p.assets).toString(),label:p.label,...(nativeRows(p.assets).length ? {assets:nativeRows(p.assets)}:{}) })),sellerLovelace:action==="buy" || action==="accept-offer" ? plan.price.toString():"0",royaltyLovelace:plan.royaltyLovelace.toString(),venueFeeLovelace:plan.venueFeeLovelace.toString(),depositLovelace:primary.lovelace.toString(),escrowLovelace:primary.lovelace.toString(),nftDepositLovelace:delivery ? Assets.lovelaceOf(delivery.assets).toString():"0" };
  const payouts: import("@aggro/types").Payout[]=[];
  for (const p of plan.outputs) {
    if (p.label==="NFT delivery") {
      payouts.push({address:p.address,lovelace:terms.nftDepositLovelace,label:action==="accept-offer"?"ADA with requested assets":"ADA with received assets",side:"info"},{address:p.address,lovelace:"0",assets:rawAssets(p.assets),label:action==="accept-offer"?"Complete target delivered to offeror":"Assets delivered to you",side:action==="accept-offer"?"debit":"credit"});
    } else if (p.label==="Order returned") payouts.push({address:p.address,lovelace:primary.lovelace.toString(),assets:rawAssets(p.assets),label:"Returned to you",side:"info"});
    else payouts.push({address:p.address,lovelace:p.lovelace.toString(),assets:rawAssets(p.assets),label:p.label,side:action==="accept-offer" && p.label==="Seller" ? "credit" : action==="buy" || action==="unlist" || action==="accept-offer" && p.label==="Venue fee" ? "debit":"info"});
  }
  if (minimum>0n) payouts.push({address:wallet,lovelace:minimum.toString(),label:"Additional output funding",side:"debit"});
  return { outputs,terms,payouts,minimum };
}
