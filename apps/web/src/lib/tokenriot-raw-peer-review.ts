import type { MarketOrderManifest, TxIntent } from "@aggro/types";
import { isTokenRiotRawPeerOffer } from "@aggro/tx";
export function rawPeerIdentity(m:MarketOrderManifest|undefined):string|null{
 if(!m)return null;const assets=(a:{unit:string;quantity:string}[]|undefined)=>[...a??[]].sort((x,y)=>x.unit.localeCompare(y.unit)).map(a=>[a.unit,a.quantity]);const value=(v:MarketOrderManifest["source"]["value"])=>[v.lovelace,assets(v.assets)];
 return JSON.stringify([m.version,m.orderId,m.profile,m.network,[m.source.ref.txHash,m.source.ref.index,m.source.address,m.source.datumHash,value(m.source.value)],m.makerAuthority,m.refundAddress,assets(m.offered),m.obligations.map(p=>[p.payoutIndex,p.address,value(p.exact),p.wildcards??[]]),m.walletFunding??[]]);
}
export function assertTokenRiotRawPeerReview(draft:TxIntent,prepared:TxIntent):void{
 const a=draft.build,b=prepared.build,before=a?.action==="accept-offer"?a.sourceOrder:undefined,after=b?.action==="accept-offer"?b.sourceOrder:undefined;
 if(!before&&!after)return;
 if(!before||!after||a?.action!=="accept-offer"||b?.action!=="accept-offer"||prepared.kind!==draft.kind||prepared.aggroService||a.listing||b.listing||!isTokenRiotRawPeerOffer(b.offer)||rawPeerIdentity(before)!==rawPeerIdentity(after)||rawPeerIdentity(a.offer.targetSourceOrder)!==rawPeerIdentity(b.offer.targetSourceOrder))throw new Error("The original Token Riot ADA peer changed. Open a fresh exchange review.");
 const source=b.offer.marketOrder;
 if(!source)throw new Error("The original Offering is unavailable.");
 const one=(m:MarketOrderManifest,address:string)=>JSON.stringify(m.sourceAllocations)===JSON.stringify([{role:"taker",address,value:m.source.value}]);
 if(!one(source,after.refundAddress)||!one(after,b.offer.offeror))throw new Error("The original Token Riot source allocation changed. Open a fresh exchange review.");
}
