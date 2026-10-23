import type { MarketOrderManifest, TxIntent } from "@aggro/types";
export const jpgCancelSourceIdentity=(m:MarketOrderManifest|undefined)=>m?JSON.stringify([m.version,m.orderId,m.profile,m.network,m.makerAuthority,m.source.ref.txHash,m.source.ref.index,m.source.address,m.source.datumHash,m.source.value.lovelace,(m.source.value.assets??[]).map(a=>[a.unit,a.quantity])]):null;
const value=(m:MarketOrderManifest["source"]["value"])=>JSON.stringify([m.lovelace,m.assets??[]]);
export function assertJpgOwnerCancelReview(draft:TxIntent,prepared:TxIntent,changeAddress?:string):boolean{
 const before=draft.build,after=prepared.build;
 if(before?.action!=="cancel-offer"||before.offer.marketProfile!=="jpg-v2-swap"||(!before.jpgCancelSource&&!before.offers?.length))return false;
 const fail=()=>{throw new Error("The original JPG offer/source owner return changed. Open a fresh recovery review.");};
 if(after?.action!=="cancel-offer"||prepared.aggroService||!changeAddress)return fail();
 const offers=before.offers??[before.offer],resolved=after.offers??[after.offer];
 if((before.jpgCancelSource?offers.length!==1||before.offers!==undefined:offers.length!==2)||offers.length!==resolved.length||Boolean(before.jpgCancelSource)!==Boolean(after.jpgCancelSource)||JSON.stringify(after.offer)!==JSON.stringify(resolved[0]))return fail();
 const original=[...offers.map(o=>o.marketOrder),...(before.jpgCancelSource?[before.jpgCancelSource]:[])],returned=[...resolved.map(o=>o.marketOrder),...(after.jpgCancelSource?[after.jpgCancelSource]:[])];
 if(original.length!==2||returned.length!==2||original.some(m=>!m)||returned.some(m=>!m)||new Set(original.map(m=>m!.makerAuthority)).size!==1)return fail();
 for(const [i,m]of returned.entries()){
  const initial=original[i]!,allocation=m?.sourceAllocations;
  if(!m||!initial||jpgCancelSourceIdentity(initial)!==jpgCancelSourceIdentity(m)||m.offered.length||m.obligations.length||m.walletFunding?.length||m.refundAddress!==changeAddress||allocation?.length!==1||allocation[0]!.role!=="maker"||allocation[0]!.address!==changeAddress||value(allocation[0]!.value)!==value(m.source.value))return fail();
 }
 for(const [i,o]of offers.entries()){const r=resolved[i]!;if(JSON.stringify([o.id,o.venue,o.utxo,o.marketProfile,o.marketAddress,o.offeror,o.kind,o.policyId,o.assetName??"",o.amountLovelace])!==JSON.stringify([r.id,r.venue,r.utxo,r.marketProfile,r.marketAddress,r.offeror,r.kind,r.policyId,r.assetName??"",r.amountLovelace]))return fail();}
 return true;
}
