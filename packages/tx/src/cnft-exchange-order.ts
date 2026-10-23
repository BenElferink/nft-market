import type { CNFTExchangeCounter, MarketOrderManifest, MarketOrderValue } from "@aggro/types";
import { authenticateDatum } from "./datum-witness.ts";
import { CNFT_ACTIVITY_NAME,CNFT_ACTIVITY_POLICY,CNFT_INCOMPATIBLE_ACTIVITY_POLICY,CNFT_EXCHANGER_CONFIG,parseCnftExchangerDatum,planCnftExchange,type CnftSource,type CnftValue } from "./cnft-protocol.ts";
import { addressFromPaymentStake } from "./scripts.ts";
import { assertMarketOrderManifest,canonicalMarketOrderId } from "./market-order-manifest.ts";
const wire=(v:CnftValue):MarketOrderValue=>({lovelace:v.lovelace.toString(),assets:[...v.assets].sort((a,b)=>a.unit.localeCompare(b.unit))});
export function cnftExchangeEscrowManifest(source:CnftSource,ref:{txHash:string;index:number},activityUnit?:string):MarketOrderManifest{
 const d=parseCnftExchangerDatum(authenticateDatum(source.datumCbor,source.datumHash).data);if(d?.kind!=="escrow")throw new Error("CNFT Activity source is not an escrow.");
 const owner=addressFromPaymentStake(d.owner,null,"mainnet"),m:MarketOrderManifest={version:1,orderId:canonicalMarketOrderId("cnft-v3-exchanger",ref),network:"mainnet",profile:"cnft-v3-exchanger",source:{ref,address:source.sourceAddress,datumHash:source.datumHash,value:wire({lovelace:source.inputLovelace,assets:[...source.inputAssets]})},makerAuthority:d.owner,refundAddress:owner,offered:[],obligations:[]};
 if(activityUnit){const q=source.inputAssets.find(a=>a.unit===activityUnit);if(!q||BigInt(q.quantity)<=0n)throw new Error("CNFT Activity source lacks the selected counter policy.");m.sourceAllocations=[{role:"maker",address:owner,value:wire({lovelace:source.inputLovelace,assets:source.inputAssets.filter(a=>a.unit!==activityUnit)})},{role:"burn",value:{lovelace:"0",assets:[{...q}]}}];}
 assertMarketOrderManifest(m);return m;
}
export function cnftExchangeCounterState(counter:CnftSource,ref:{txHash:string;index:number},escrows:readonly CnftSource[]=[]):CNFTExchangeCounter{
 const d=parseCnftExchangerDatum(authenticateDatum(counter.datumCbor,counter.datumHash).data);if(d?.kind!=="counter"||d.activityName!==CNFT_ACTIVITY_NAME||![CNFT_ACTIVITY_POLICY,CNFT_INCOMPATIBLE_ACTIVITY_POLICY].includes(d.activityPolicy)||counter.inputAssets.find(a=>a.unit===CNFT_EXCHANGER_CONFIG.counterUnit)?.quantity!=="1")throw new Error("CNFT Activity counter datum, policy or NFT differs.");
 const s:CNFTExchangeCounter={source:{ref,address:counter.sourceAddress,datumHash:counter.datumHash,value:wire({lovelace:counter.inputLovelace,assets:[...counter.inputAssets]})},count:d.count.toString(),activityUnit:d.activityPolicy+d.activityName,rewardUnit:CNFT_EXCHANGER_CONFIG.rewardUnit,rewardRate:"1",burnQuantity:"0",nextCount:d.count.toString(),continuationValue:wire({lovelace:counter.inputLovelace,assets:[...counter.inputAssets]}),rewards:[]};
 if(!escrows.length)return s;
 const p=planCnftExchange({counter,escrows,actorAddress:addressFromPaymentStake(CNFT_EXCHANGER_CONFIG.emergencyKey,null,"mainnet")}),burn=-p.mint[0]!.quantity;
 s.burnQuantity=burn.toString();s.nextCount=(d.count+burn).toString();s.continuationValue=wire(p.outputs.find(o=>o.datumCbor)!.value);
 const rewards=new Map<string,bigint>();for(const e of escrows){const d=parseCnftExchangerDatum(authenticateDatum(e.datumCbor,e.datumHash).data);if(d?.kind!=="escrow")throw new Error("CNFT Activity source changed.");rewards.set(d.owner,(rewards.get(d.owner)??0n)+BigInt(e.inputAssets.find(a=>a.unit===s.activityUnit)!.quantity));}
 s.rewards=[...rewards].sort(([a],[b])=>a.localeCompare(b)).map(([key,q],payoutIndex)=>({payoutIndex,address:addressFromPaymentStake(key,null,"mainnet"),value:{lovelace:"0",assets:[{unit:s.rewardUnit,quantity:q.toString()}]}}));return s;
}
const valueKey=(v:MarketOrderValue)=>[v.lovelace,[...v.assets??[]].sort((a,b)=>a.unit.localeCompare(b.unit)).map(a=>[a.unit,a.quantity])];
export function cnftExchangeCounterKey(s:CNFTExchangeCounter,originalOnly=false):string{return JSON.stringify([[s.source.ref.txHash,s.source.ref.index,s.source.address,s.source.datumHash,valueKey(s.source.value)],s.count,s.activityUnit,s.rewardUnit,s.rewardRate,...originalOnly?[]:[s.burnQuantity,s.nextCount,valueKey(s.continuationValue),s.rewards.map(p=>[p.payoutIndex,p.address,valueKey(p.value)])]]);}
