import type { MarketOrderManifest, MarketOrderValue, Listing, Offer } from "@aggro/types";
import { CNFT_FEE_KEY, cnftReceiptUnit, decodeCnftOrder, type CnftPlan, type CnftSource, type CnftValue } from "./cnft-protocol.ts";
import { assertMarketOrderManifest, canonicalMarketOrderId, marketOrderManifestKey } from "./market-order-manifest.ts";
import { addressFromPaymentStake } from "./scripts.ts";

const wire = (v: CnftValue): MarketOrderValue => ({ lovelace: v.lovelace.toString(), assets: [...v.assets].sort((a,b)=>a.unit.localeCompare(b.unit)) });
const address = (key: string) => addressFromPaymentStake(key,null,"mainnet");
export function cnftValueManifest(source: CnftSource, ref: {txHash:string;index:number}, plan?: CnftPlan, actorAddress?: string): MarketOrderManifest | undefined {
  const o=decodeCnftOrder(source);
  if (!o.legacy&&!o.direct) return undefined;
  const boost=o.direct ? o.direct.boostPolicy+o.direct.boostName : undefined;
  const m:MarketOrderManifest={version:1,orderId:canonicalMarketOrderId(source.profile,ref),network:"mainnet",profile:source.profile,source:{ref,address:source.sourceAddress,datumHash:source.datumHash,value:{lovelace:source.inputLovelace.toString(),assets:[...source.inputAssets].sort((a,b)=>a.unit.localeCompare(b.unit))}},makerAuthority:o.owner,refundAddress:address(o.owner),offered:source.inputAssets.filter(a=>a.unit!==boost&&!cnftReceiptUnit(a.unit)).map(a=>({...a})).sort((a,b)=>a.unit.localeCompare(b.unit)),obligations:[]};
  const add=(key:string,v:CnftValue)=>{if(v.lovelace>0n||v.assets.length)m.obligations.push({payoutIndex:m.obligations.length,address:address(key),exact:wire(v)});};
  if(o.recoveryOnly)m.offered=[];
  else if(o.direct) for(const row of o.direct.payouts)add(row.key,row.value);
  else if(o.legacy){const d=o.legacy,fee=d.price/40n<1000000n?1000000n:d.price/40n,calculated=(d.price-fee)*d.royaltyPerMille/1000n,royalty=calculated>0n&&calculated<1000000n?1000000n:calculated,seller=d.price-fee-royalty;if(seller<=0n)throw new Error("CNFT original price cannot fund its fixed positive consideration.");add(d.owner,{lovelace:seller,assets:[]});add(CNFT_FEE_KEY,{lovelace:fee,assets:[]});if(royalty>0n)add(d.royaltyKey,{lovelace:royalty,assets:[]});}
  if(plan){
    m.offered=[];m.sourceAllocations=[];
    const cancel=["cancel","close","emergency-close"].includes(plan.action);
    if(cancel){if(!actorAddress)throw new Error("CNFT recovery address missing.");m.refundAddress=plan.action==="close"||plan.action==="emergency-close"?address(o.owner):actorAddress;}
    for(const row of plan.sourceTransfers){
      if(row.value.lovelace===0n&&!row.value.assets.length)continue;
      let destination=address(row.key),role:"maker"|"taker"|"protocol"="protocol";
      if(cancel){role="maker";destination=m.refundAddress;}
      else if(row.label.includes("delivered to taker")){role="taker";m.offered.push(...row.value.assets);}
      else if(row.key===o.owner&&!row.label.includes("fixed offer payout")&&!row.label.includes("boost"))role="maker";
      m.sourceAllocations.push({role,address:destination,value:wire(row.value)});
    }
  }
  assertMarketOrderManifest(m);return m;
}
export function assertCnftValueReview(order:Listing|Offer,source:CnftSource,plan:CnftPlan,actorAddress:string):void{
  const expected=cnftValueManifest(source,order.utxo,plan,actorAddress);if(!expected)return;
  if(!order.marketOrder||order.id!==expected.orderId||marketOrderManifestKey(order.marketOrder)!==marketOrderManifestKey(expected))throw new Error("CNFT complete source, obligations or selected allocation changed.");
}
