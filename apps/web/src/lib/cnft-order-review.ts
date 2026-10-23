import type { Listing, Offer, TxIntent } from "@aggro/types";

import { paymentKeyHashHex } from "./cardano-address";
const marketOrderManifestKey=(v:NonNullable<Listing["marketOrder"]>)=>JSON.stringify([v.version,v.orderId,v.profile,v.network,[v.source.ref.txHash,v.source.ref.index,v.source.address,v.source.datumHash,v.source.value.lovelace,(v.source.value.assets??[]).map(a=>[a.unit,a.quantity])],v.makerAuthority,v.obligations.map(p=>[p.payoutIndex,p.address,p.exact.lovelace,(p.exact.assets??[]).map(a=>[a.unit,a.quantity]),p.wildcards??[]])]);
const cnft=(row:Listing|Offer)=>!!row.marketOrder&&["cnft-v1","cnft-v2","cnft-v3-direct"].includes(row.marketProfile??"");
function sources(intent:TxIntent):(Listing|Offer)[]{const b=intent.build;if(b?.action==="buy"||b?.action==="unlist")return b.listings;if(b?.action==="accept-offer"||b?.action==="cancel-offer")return[b.offer];return[];}
export function assertCnftPreparedOrderReview(before:TxIntent,after:TxIntent):void{
 const rows=sources(before);if(!rows.some(cnft))return;
 const changed=()=>{throw new Error("The selected CNFT source, fixed recipients or raw receive choices changed. Open a fresh review.");};
 const next=sources(after);if(rows.length!==1||next.length!==1||before.kind!==after.kind||before.build?.action!==after.build?.action||before.aggroService!==after.aggroService)changed();
 const b=before.build,a=after.build;if(!b||!a)return changed();
 const exit=(x:TxIntent["build"])=>x&&(x.action==="unlist"||x.action==="cancel-offer")?x.cnftAction:undefined;
 if(exit(b)!==exit(a))changed();
 const selected=(x:TxIntent["build"])=>x&&(x.action==="buy"||x.action==="accept-offer")?x.selectedReceives:undefined;
 const key=(v:ReturnType<typeof selected>)=>v===undefined?undefined:JSON.stringify([...v].sort((a,b)=>a.unit.localeCompare(b.unit)).map(a=>[a.unit,a.quantity]));
 if(key(selected(b))!==key(selected(a)))changed();
 const original=rows[0]!,current=next[0]!,m=original.marketOrder,n=current.marketOrder;
 const close=(s:(Listing|Offer)["cnftClose"])=>s?JSON.stringify([s.timeout??null,s.emergencyKey??null,s.requiredValue.lovelace,[...(s.requiredValue.assets??[])].sort((a,b)=>a.unit.localeCompare(b.unit))]):null;
 if(exit(b)&&close(original.cnftClose)!==close(current.cnftClose))changed();
 if(!m||!n||m.source.ref.txHash!==n.source.ref.txHash||m.source.ref.index!==n.source.ref.index||original.venue!==current.venue||original.marketProfile!==current.marketProfile||original.marketAddress!==current.marketAddress) return changed();
 const immutable=(v:typeof m)=>marketOrderManifestKey({...v,refundAddress:m.refundAddress,offered:[],sourceAllocations:undefined,walletFunding:undefined});
 if(immutable(m)!==immutable(n))changed();
 if(b.action==="unlist"||b.action==="cancel-offer"){try{if(paymentKeyHashHex(n.refundAddress)!==m.makerAuthority)changed();}catch{return changed();}}
 else if(n.refundAddress!==m.refundAddress||selected(b)!==undefined&&key(n.offered)!==key(selected(b)))changed();
}
