import { assertJpgOwnerCancelReview } from "./jpg-owner-cancel-review";
import { assertTokenRiotRawPeerReview } from "./tokenriot-raw-peer-review";
import type { Listing, Payout, TxIntent, Venue } from "@aggro/types";
import { NFT_OUTPUT_LOVELACE, resolveChain } from "@aggro/types";
import { assertCnftPreparedOrderReview } from "./cnft-order-review";
import { assertCnftExchangePreparedReview } from "./cnft-exchange-review";
import { orderSourceKey } from "./order-source";
import { assertJpgBatchCancellationReview } from "./jpg-batch-review";
import { assertMarketOrderManifest, cardanoBech32ToHex } from "@aggro/tx";

export type OrderReview = {
  key: string;
  name: string;
  venue: Venue;
  unit: string;
  unitLabel?: string;
  rows: Payout[];
};

type Terms = NonNullable<Listing["marketTerms"]>;
const amountFields = ["sellerLovelace", "royaltyLovelace", "venueFeeLovelace", "depositLovelace", "escrowLovelace", "nftDepositLovelace"] as const;

type SourceReview = Pick<Listing,"utxo"|"venue"|"marketProfile"|"marketAddress"|"marketOrder"> & { seller?: string; offeror?: string; marketOwnerKey?: string };
function reviewedSources(intent:TxIntent):SourceReview[] {
  const b=intent.build;
  if(!b)return [];
  if(b.action==="buy"||b.action==="unlist")return b.listings;
  if(b.action==="migrate")return [b.listing];
  if(b.action==="accept-offer"||b.action==="reject-offer")return [b.offer,...b.listing?[b.listing]:[]];
  if(b.action==="cancel-offer")return b.offers??[b.offer];
  if(b.action==="settle-auction")return [b.auction,...b.bids??[]];
  if(b.action==="redeem-activity")return b.escrows;
  return [];
}
type TokenRiotOwnerReturn = "unlist" | "cancel-offer";
function manifestSourceIdentity(row:SourceReview, jpgCancellation = false, tokenRiotReturn?: TokenRiotOwnerReturn):string {
  const m=row.marketOrder;
  const value=(v:NonNullable<SourceReview["marketOrder"]>["source"]["value"])=>[v.lovelace,(v.assets??[]).map(a=>[a.unit,a.quantity])];
  return JSON.stringify([orderSourceKey(row),row.venue,row.marketProfile,row.marketAddress,m&&[m.version,m.orderId,m.network,m.profile,[m.source.ref.txHash,m.source.ref.index,m.source.address,m.source.datumHash,value(m.source.value)],m.makerAuthority,jpgCancellation || ["cnft-v1","cnft-v2","cnft-v3-direct","cnft-v3-auction"].includes(m.profile)?null:[m.refundAddress,tokenRiotReturn?[]:m.offered.map(a=>[a.unit,a.quantity]),m.walletFunding??[]],jpgCancellation ? null : tokenRiotReturn === "cancel-offer" ? [] : m.obligations.map(p=>[p.payoutIndex,p.address,value(p.exact),(p.wildcards??[]).map(w=>[w.policyId,w.quantity])])]]);
}

/** A withdrawal stops offering the source for trade. Only the exact complete
 * maker return can normalize that operation metadata; trade reviews stay exact. */
function tokenRiotOwnerReturn(draft: TxIntent, prepared: TxIntent): TokenRiotOwnerReturn | undefined {
  const before = draft.build, after = prepared.build;
  if (before?.action !== "unlist" && before?.action !== "cancel-offer") return undefined;
  const sources = before.action === "unlist" ? before.listings : [before.offer];
  if (!sources.some(source => source.venue === "tokenriot" || source.marketProfile === "tokenriot-market")) return undefined;
  const fail = (): never => { throw new Error("The original Token Riot source or complete owner return changed. Open a fresh recovery review."); };
  if (sources.length !== 1 || draft.kind !== before.action || prepared.kind !== draft.kind || draft.venue !== "tokenriot" || prepared.venue !== draft.venue || resolveChain(draft.chain) !== "cardano" || resolveChain(prepared.chain) !== "cardano" || draft.aggroService || prepared.aggroService || after?.action !== "unlist" && after?.action !== "cancel-offer" || after.action !== before.action || Object.entries(before).some(([key, value]) => !["action", before.action === "unlist" ? "listings" : "offer"].includes(key) && value !== undefined) || Object.entries(after).some(([key, value]) => !["action", after.action === "unlist" ? "listings" : "offer"].includes(key) && value !== undefined)) return fail();
  const resolved = after.action === "unlist" ? after.listings : [after.offer];
  if (resolved.length !== 1) return fail();
  const original: SourceReview = sources[0]!, current: SourceReview = resolved[0]!;
  const owner = (source: SourceReview) => before.action === "unlist" ? source.seller : source.offeror;
  const identity = (source: SourceReview) => JSON.stringify([orderSourceKey(source), source.venue, source.marketProfile, source.marketAddress]);
  if (original.venue !== "tokenriot" || original.marketProfile !== "tokenriot-market" || identity(original) !== identity(current) || owner(original) !== owner(current) || original.marketOwnerKey !== undefined && original.marketOwnerKey !== current.marketOwnerKey) return fail();
  // Older thin projections may have no manifest on either side. They retain
  // their existing compatibility path and acquire no manifest exception.
  if (!original.marketOrder && !current.marketOrder) return undefined;
  const manifest = current.marketOrder;
  if (!manifest) return fail();
  if (!Array.isArray(manifest.offered) || !Array.isArray(manifest.obligations) || original.marketOrder && (!Array.isArray(original.marketOrder.offered) || !Array.isArray(original.marketOrder.obligations))) return fail();
  try { assertMarketOrderManifest(manifest); if (original.marketOrder) assertMarketOrderManifest(original.marketOrder); } catch { return fail(); }
  const value = (v: typeof manifest.source.value) => JSON.stringify([v.lovelace, (v.assets ?? []).map(asset => [asset.unit, asset.quantity])]);
  const allocation = manifest.sourceAllocations;
  const refund = cardanoBech32ToHex(manifest.refundAddress), kind = Number.parseInt(refund.slice(0, 2), 16) >> 4;
  if (manifest.network !== "mainnet" || manifest.profile !== "tokenriot-market" || manifest.source.address !== current.marketAddress || orderSourceKey({ utxo: manifest.source.ref }) !== orderSourceKey(current) || manifest.refundAddress !== owner(original) || ![0, 2, 4, 6].includes(kind) || refund.slice(2, 58) !== manifest.makerAuthority || current.marketOwnerKey !== undefined && current.marketOwnerKey !== manifest.makerAuthority || manifest.offered.length !== 0 || manifest.walletFunding !== undefined && (!Array.isArray(manifest.walletFunding) || manifest.walletFunding.length !== 0) || allocation?.length !== 1 || allocation[0]!.role !== "maker" || allocation[0]!.address !== manifest.refundAddress || value(allocation[0]!.value) !== value(manifest.source.value) || before.action === "cancel-offer" && manifest.obligations.length !== 0) return fail();
  if (original.marketOrder && manifestSourceIdentity(original, false, before.action) !== manifestSourceIdentity(current, false, before.action)) return fail();
  return before.action;
}

function validTerms(terms: Terms | undefined): terms is Terms {
  return Boolean(terms && amountFields.every(field => typeof terms[field] === "string" && /^[0-9]+$/.test(terms[field])));
}

function row(label: string, lovelace: string, side: Payout["side"] = "info"): Payout {
  return { address: "", label, lovelace, side };
}

function saleRows(terms: Terms, selling: boolean): Payout[] {
  const rows = [row(selling ? "Sale proceeds" : "Seller", terms.sellerLovelace, selling ? "credit" : "debit")];
  if (BigInt(terms.royaltyLovelace) > 0n) rows.push(row("Collection royalties", terms.royaltyLovelace, selling ? "info" : "debit"));
  if (BigInt(terms.venueFeeLovelace) > 0n) rows.push(row("Venue fee", terms.venueFeeLovelace, selling ? "info" : "debit"));
  if (!selling && BigInt(terms.depositLovelace) > 0n) rows.push(row("Source escrow returned to owner", terms.depositLovelace, "debit"));
  if (BigInt(terms.nftDepositLovelace) > 0n) rows.push(row(selling ? "ADA with the offeror's NFT" : "ADA with your NFT", terms.nftDepositLovelace, selling ? "info" : "debit"));
  rows.push(row(selling ? "ADA already locked in the offer" : "ADA already locked in this source", terms.escrowLovelace));
  return rows;
}

/** Mixed reviews require a canonical amount for every selected source. */
export function assertPreparedOrderReview(draft: TxIntent, prepared: TxIntent, changeAddress?: string): void {
  assertCnftPreparedOrderReview(draft,prepared);
  assertCnftExchangePreparedReview(draft,prepared);
  assertTokenRiotRawPeerReview(draft,prepared);
  const before = draft.build, after = prepared.build;
  const sameAction = prepared.kind === draft.kind && resolveChain(prepared.chain) === resolveChain(draft.chain) && prepared.aggroService === draft.aggroService;
  const sources=reviewedSources(draft),resolved=reviewedSources(prepared);
  const jpgCancellation=assertJpgBatchCancellationReview(draft,prepared,changeAddress) || assertJpgOwnerCancelReview(draft,prepared,changeAddress);
  const tokenRiotReturn = tokenRiotOwnerReturn(draft, prepared);
  if(before?.action==="cancel-offer"&&before.offers?.length){const identity=(o:typeof before.offer)=>[orderSourceKey(o),o.offeror,o.venue,o.marketProfile,o.marketAddress];if(!sameAction||after?.action!=="cancel-offer"||!after.offers?.length||JSON.stringify(before.offers.map(identity))!==JSON.stringify(after.offers?.map(identity))||JSON.stringify(identity(after.offer))!==JSON.stringify(identity(after.offers[0]!)))throw new Error("The selected offer sources or owner changed. Open a fresh review.");}
  if(sources.some(source=>source.marketOrder) && (!sameAction || after?.action!==before?.action || sources.length!==resolved.length || sources.some((source,index)=>manifestSourceIdentity(source,jpgCancellation,tokenRiotReturn)!==manifestSourceIdentity(resolved[index]!,jpgCancellation,tokenRiotReturn)))) throw new Error("The original order Value, authority or payment obligations changed. Open a fresh review.");
  const selections=(intent:TxIntent)=>{
    const b=intent.build;
    return b&&(b.action==="buy"||b.action==="accept-offer")?[b.action==="buy"?b.selectedPaymentUnit:undefined,b.selectedPayments??[],b.selectedReceives??null]:null;
  };
  if(JSON.stringify(selections(draft))!==JSON.stringify(selections(prepared)))throw new Error("The selected raw payment or receive quantities changed. Open a fresh review.");
  if(before?.action==="migrate" && before.items?.length){
    const items=(rows:NonNullable<typeof before.items>)=>rows.map(item=>[item.unit,item.quantity??"1",item.priceLovelace,item.sourceUtxo??null]);
    if(!sameAction || after?.action!=="migrate" || orderSourceKey(before.listing)!==orderSourceKey(after.listing) || JSON.stringify(items(before.items))!==JSON.stringify(items(after.items??[])))throw new Error("The selected Aggro listings or their prices changed. Open a fresh migration review.");
  }
  if (before?.action === "settle-auction") {
    const value = (v: {lovelace: string; assets?: {unit:string;quantity:string}[]}) => [v.lovelace, [...v.assets??[]].sort((a,b)=>a.unit.localeCompare(b.unit)).map(a=>[a.unit,a.quantity])];
    const identity = (source: typeof before.auction | NonNullable<typeof before.bids>[number]) => {
      const s=source.marketOrder?.source,a="offeror" in source?undefined:source.auction,b="offeror" in source?source.auctionBid:undefined;
      return JSON.stringify([orderSourceKey(source),source.venue,source.marketProfile,source.marketAddress,source.marketOrder?.orderId,s&&[s.ref.txHash,s.ref.index,s.address,s.datumHash,value(s.value)],a&&[a.deadlineMs,a.batcherDeadlineMs,a.reserveLovelace,a.highest&&[a.highest.ownerKeyHash,a.highest.amountLovelace,a.highest.bidTimeMs],a.emergencyKeyHash,value(a.advertisedValue)],b&&[b.unlockingValidatorHash,b.witnessPolicy,b.validFromMs,b.validToMs,value(b.wantedValue)]]);
    };
    if (!sameAction || after?.action !== "settle-auction" || before.auctionAction !== after.auctionAction || identity(before.auction) !== identity(after.auction) || (before.bids?.length ?? 0) !== (after.bids?.length ?? 0) || before.bids?.some((bid,i)=>identity(bid)!==identity(after.bids![i]))) throw new Error("The selected auction action or original sources changed. Open a fresh auction review.");
  }
  if ((before?.action === "buy" || before?.action === "unlist") && before.listings.length > 1 && before.listings.some(source => source.venue !== "aggro")) {
    if (!sameAction || (after?.action !== "buy" && after?.action !== "unlist") || after.action !== before.action || after.listings.length !== before.listings.length || after.listings.some((source, index) => {
      const original = before.listings[index];
      return orderSourceKey(source) !== orderSourceKey(original) || source.asset.unit !== original.asset.unit || source.venue !== original.venue || source.marketProfile !== original.marketProfile;
    })) throw new Error("The selected sources changed during preparation. Select their current outputs and review again.");
    if (!after.listings.every(source => validTerms(source.marketTerms))) throw new Error("Current settlement amounts are unavailable for a selected source. Refresh and review again.");
  }
  if (before?.action === "accept-offer" && before.listing && before.offer.venue !== "aggro") {
    if (!sameAction || after?.action !== "accept-offer" || !after.listing || orderSourceKey(before.listing) !== orderSourceKey(after.listing) || orderSourceKey(before.offer) !== orderSourceKey(after.offer) || before.listing.asset.unit !== after.listing.asset.unit || (before.assetUnit ?? before.listing.asset.unit) !== (after.assetUnit ?? after.listing.asset.unit) || before.offer.venue !== after.offer.venue || before.listing.venue !== after.listing.venue || before.listing.marketProfile !== after.listing.marketProfile || before.offer.marketProfile !== after.offer.marketProfile) throw new Error("The selected NFT or offer source changed. Open a fresh offer review.");
    if (!validTerms(after.offer.marketTerms) || !validTerms(after.listing.marketTerms)) throw new Error("Current offer proceeds or source refund are unavailable. Refresh and review again.");
  }
}

/** Pure Aggro previews retain their ordered sale split before preparation. */
function aggroBuyReviews(intent: TxIntent, listings: Listing[]): OrderReview[] {
  const splits = intent.payouts.filter(payout => payout.label === "Seller" || payout.label === "Collection royalties");
  let index = 0;
  const groups: OrderReview[] = [];
  for (const source of listings) {
    const seller = splits[index++];
    if (seller?.label !== "Seller" || seller.address !== source.seller) return [];
    const rows = [seller];
    if (splits[index]?.label === "Collection royalties") rows.push(splits[index++]);
    if (rows.reduce((sum, payout) => sum + BigInt(payout.lovelace), 0n) !== BigInt(source.priceLovelace)) return [];
    rows.push(row("ADA with your NFT", NFT_OUTPUT_LOVELACE.toString(), "debit"));
    groups.push({ key: orderSourceKey(source), name: source.name, venue: source.venue, unit: source.asset.unit, rows });
  }
  return index === splits.length ? groups : [];
}

export function orderReviews(intent: TxIntent): OrderReview[] {
  const spec = intent.build;
  if (spec?.action === "redeem-activity" && spec.exchangeCounter) {
    const c=spec.exchangeCounter;
    return spec.escrows.map(source=>{const m=source.marketOrder!,quantity=m.source.value.assets?.find(a=>a.unit===c.activityUnit)?.quantity??"0";return {key:orderSourceKey(source),name:"Existing Activity escrow",venue:source.venue,unit:c.activityUnit,rows:[{address:m.refundAddress,label:"Complete original source remainder",side:"info" as const,lovelace:m.source.value.lovelace,assets:m.source.value.assets?.filter(a=>a.unit!==c.activityUnit)},{address:m.refundAddress,label:"Owner Activity reward",side:"info" as const,lovelace:"0",assets:[{unit:c.rewardUnit,quantity:(BigInt(quantity)*BigInt(c.rewardRate)).toString()}]}]};});
  }
  if (spec?.action === "buy") {
    if (spec.listings.every(source => source.venue === "aggro")) return aggroBuyReviews(intent, spec.listings);
    if (!spec.listings.every(source => validTerms(source.marketTerms))) return [];
    return spec.listings.map(source => ({ key: orderSourceKey(source), name: source.name, venue: source.venue, unit: source.asset.unit, rows: saleRows(source.marketTerms!, false) }));
  }
  if (spec?.action === "unlist" && spec.listings.some(source => source.venue !== "aggro") && spec.listings.every(source => validTerms(source.marketTerms))) {
    return spec.listings.map(source => {
      const terms = source.marketTerms!;
      const rows = [row("Returned to you", terms.depositLovelace), row("Ask", source.priceLovelace), row("ADA already locked in this source", terms.escrowLovelace)];
      const additional = BigInt(terms.depositLovelace) - BigInt(terms.escrowLovelace);
      if (additional > 0n) rows.push(row("Additional output funding", additional.toString(), "debit"));
      return { key: orderSourceKey(source), name: source.name, venue: source.venue, unit: source.asset.unit, rows };
    });
  }
  if(spec?.action==="accept-offer"&&spec.sourceOrder&&spec.offer.marketOrder){
    const m=spec.offer.marketOrder,p=spec.sourceOrder;
    return [{key:m.orderId,name:"Complete native Offering",venue:"tokenriot",unit:spec.offer.policyId+(spec.offer.assetName??""),unitLabel:"Native asset unit",rows:[{address:p.refundAddress,lovelace:m.source.value.lovelace,assets:m.source.value.assets,label:"Complete native Offering to peer owner",side:"credit"}]},{key:p.orderId,name:"Original ADA protocol peer",venue:"tokenriot",unit:"",unitLabel:"ADA-only source; no NFT listing",rows:[{address:spec.offer.offeror,lovelace:p.source.value.lovelace,label:"Original peer ADA to Offering maker",side:"info"}]}];
  }
  if (spec?.action === "accept-offer" && spec.offer.venue !== "aggro" && validTerms(spec.offer.marketTerms)) {
    const unit = spec.listing?.asset.unit ?? spec.assetUnit ?? spec.offer.policyId + (spec.offer.assetName ?? "");
    const groups: OrderReview[] = [{ key: orderSourceKey(spec.offer), name: "Existing offer", venue: spec.offer.venue, unit, rows: saleRows(spec.offer.marketTerms, true) }];
    if (spec.listing && validTerms(spec.listing.marketTerms)) groups.push({ key: orderSourceKey(spec.listing), name: spec.listing.name, venue: spec.listing.venue, unit, rows: [row("Original listing ADA returned", spec.listing.marketTerms.depositLovelace)] });
    return groups;
  }
  return [];
}

export const ORDER_FINANCIAL_LABELS = new Set(["Seller", "Sellers", "Collection royalties", "Collections royalties", "Venue fee", "Venue fee and royalties", "Venue fees and treasury funding", "Source escrow returned to owner", "ADA with your NFT", "ADA with the offeror's NFT", "ADA already locked in the order"]);
