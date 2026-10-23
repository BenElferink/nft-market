import type { ActivityEvent } from "@aggro/api";
import { isTokenRiotRawPeerOffer } from "@aggro/tx";
import type {Listing,Offer,MarketOrderManifest} from "@aggro/types";
import {isCatalogNft,marketOrderCan} from "@aggro/types";

const maximumRequested=256n*0xffffffffffffffffn;
const positive=(quantity:string|undefined):quantity is string=>typeof quantity==="string"&&/^[1-9][0-9]{0,24}$/.test(quantity);
const requested=(quantity:string|undefined)=>positive(quantity)&&BigInt(quantity)<=maximumRequested;
function bound(order:Listing|Offer,manifest:MarketOrderManifest|undefined):manifest is MarketOrderManifest{
 return !!manifest&&manifest.profile===order.marketProfile&&manifest.network==="mainnet"&&manifest.source.ref.txHash===order.utxo.txHash&&manifest.source.ref.index===order.utxo.index;
}
export type RawOfferTargetRequest={orderId:string;exactQuantity:string;wildcardQuantity:string};
/** Requested raw quantities belong to each source order, never global supply.
 * Exact quantities add across that order's fixed recipients. Policy wildcards
 * remain separate: their asset names are selected during the normal review. */
export function rawOfferTargetRequests(unit:string,offers:readonly Offer[]):RawOfferTargetRequest[]{
 if(!/^[a-f0-9]{56}(?:[a-f0-9]{2}){0,32}$/.test(unit))return[];
 const requests=new Map<string,RawOfferTargetRequest>();
 for(const offer of offers){
  const m=offer.marketOrder;if(!bound(offer,m)||!marketOrderCan(offer,"acceptOffer")&&!marketOrderCan(offer,"cancelOffer"))continue;
  const key=`${offer.marketProfile}:${offer.utxo.txHash}#${offer.utxo.index}`;
  if(m.source.address!==offer.marketAddress||m.orderId!==key)continue;
  let exact=0n,wildcard=0n,invalid=false;
  for(const p of m.obligations){
   for(const a of p.exact.assets??[]){if(a.unit!==unit)continue;if(!requested(a.quantity)){invalid=true;break;}exact+=BigInt(a.quantity);}
   for(const w of p.wildcards??[]){if(w.policyId!==unit.slice(0,56))continue;if(!requested(w.quantity)){invalid=true;break;}wildcard+=BigInt(w.quantity);}
  }
  if(invalid||exact>maximumRequested||wildcard>maximumRequested||exact===0n&&wildcard===0n)continue;
  requests.set(key,{orderId:m.orderId,exactQuantity:exact.toString(),wildcardQuantity:wildcard.toString()});
 }
 return[...requests.values()];
}
/** Native order projections are reachable without claiming global NFT supply. */
export function marketAssetRouteAvailable(listing:Listing,offers:readonly Offer[],events:readonly ActivityEvent[]=[]):boolean{
 if(isCatalogNft(listing.asset))return true;
 const unit=listing.asset.unit;
 if(!/^[a-f0-9]{56}(?:[a-f0-9]{2}){0,32}$/.test(unit)||listing.asset.quantity!==undefined&&!positive(listing.asset.quantity))return false;
 const m=listing.marketOrder;
 if(bound(listing,m)&&(marketOrderCan(listing,"buy")||marketOrderCan(listing,"unlist"))&&(m.offered.some(a=>a.unit===unit&&positive(a.quantity))||listing.recoveryOnly&&m.source.value.assets?.some(a=>a.unit===unit&&positive(a.quantity))))return true;
 return rawOfferTargetRequests(unit,offers).length>0||rawTokenRiotPeerOffers(unit,offers).length>0||rawOrderHistoryForUnit(unit,events).length>0;
}

/** An offered member locates its raw exchange without becoming a requested NFT. */
export function rawTokenRiotPeerOffers(unit:string,offers:readonly Offer[]):Offer[]{
 const found=new Map<string,Offer>();for(const offer of offers)if(isTokenRiotRawPeerOffer(offer)&&(marketOrderCan(offer,"acceptOffer")||marketOrderCan(offer,"cancelOffer"))&&offer.marketOrder?.offered.some(a=>a.unit===unit&&positive(a.quantity)))found.set(offer.marketOrder.orderId,offer);return [...found.values()];
}

/** Closed canonical orders provide history only; no current trade DTO is made. */
export function rawOrderHistoryForUnit(unit:string,events:readonly ActivityEvent[]):ActivityEvent[]{
 if(!/^[a-f0-9]{56}(?:[a-f0-9]{2}){0,32}$/.test(unit))return[];
 return events.filter(event=>{const m=event.marketOrder;if(!m||m.network!=="mainnet"||m.orderId!==`${m.profile}:${m.source.ref.txHash}#${m.source.ref.index}`)return false;const identity={venue:event.venue,marketProfile:m.profile,marketAddress:m.source.address};if(!(["buy","unlist","acceptOffer","cancelOffer"] as const).some(action=>marketOrderCan(identity,action)))return false;return m.offered.some(a=>a.unit===unit&&positive(a.quantity))||m.obligations.some(p=>p.exact.assets?.some(a=>a.unit===unit&&positive(a.quantity)))||event.members?.some(a=>a.unit===unit&&positive(a.quantity))===true;});
}
