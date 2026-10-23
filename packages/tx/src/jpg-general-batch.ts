import { Assets } from "@evolution-sdk/evolution";
import type { ProtocolParameters } from "@evolution-sdk/evolution/sdk/provider/Provider";
import type { Listing, MarketOrderManifest, MarketPaymentSelection, Payout, TxBuildSpec } from "@aggro/types";
import { assertMarketOrderManifest, marketOrderAssets, marketOrderManifestKey, resolveMarketOrderPayments } from "./market-order-manifest.ts";
import { normalizeForeignOutput, type ForeignOutput } from "./foreign-settlement.ts";
import { jpgGeneralPresentation, parseJpgGeneralValue, planJpgGeneralValue, type JpgGeneralValue } from "./jpg-general-value.ts";
import { parseJpgPairedSource } from "./jpg-paired-value.ts";
import { parseJpgValueOffer } from "./jpg-value-offer.ts";
import { jpgValuePaymentKey, type JpgValueSource } from "./jpg-value-ask.ts";
import type { MarketOrderWalletValue } from "./market-order-wallet.ts";

export function isJpgGeneralBatchBuild(spec: TxBuildSpec): boolean {
 return (spec.action==="buy"||spec.action==="unlist")&&spec.listings.length===2&&spec.listings.every(l=>l.venue==="jpg-v2"&&l.marketProfile==="jpg-v2-swap")&&spec.listings.some(l=>l.marketOrder!==undefined);
}

/** Global wire indexes follow selected source order. Manifests remain local to
 * their original datums; a choice is never replayed against the next source. */
export function jpgGeneralBatchPaymentSelections(manifests: readonly MarketOrderManifest[], selected: readonly MarketPaymentSelection[]): MarketPaymentSelection[][] {
 if(manifests.length<1||manifests.length>2)throw new Error("JPG Value batch requires one or two exact sources.");
 const seen=new Set<string>();let count=0;
 for(const m of manifests){assertMarketOrderManifest(m);const id=`${m.source.ref.txHash}#${m.source.ref.index}`;if(m.network!=="mainnet"||m.profile!=="jpg-v2-swap"||seen.has(id))throw new Error("JPG Value batch repeats a source or mixes deployments.");seen.add(id);count+=m.obligations.length;}
 const result=manifests.map(()=>[] as MarketPaymentSelection[]);
 for(const row of selected){if(!Number.isSafeInteger(row.payoutIndex)||row.payoutIndex<0||row.payoutIndex>=count)throw new Error("JPG batch choice has no original source payout.");let offset=0;for(const [index,m]of manifests.entries()){const end=offset+m.obligations.length;if(row.payoutIndex<end){result[index]!.push({...structuredClone(row),payoutIndex:row.payoutIndex-offset});break;}offset=end;}}
 manifests.forEach((m,i)=>resolveMarketOrderPayments(m,result[i]!));return result;
}

/** This view labels global selection indexes only; it is not a synthetic source
 * order. Authorization always resolves each original manifest independently. */
export function jpgGeneralBatchPaymentRows(manifests:readonly MarketOrderManifest[]):MarketOrderManifest["obligations"]{
 let offset=0;return manifests.flatMap(m=>{const rows=m.obligations.map(p=>({...structuredClone(p),payoutIndex:offset+p.payoutIndex}));offset+=m.obligations.length;return rows;});
}

export function jpgGeneralBatchFundingStatus(manifests:readonly MarketOrderManifest[],selected:readonly MarketPaymentSelection[],value:MarketOrderWalletValue):{ready:boolean;error?:string}{
 try{const choices=jpgGeneralBatchPaymentSelections(manifests,selected),needed=new Map<string,bigint>();manifests.forEach((m,i)=>{for(const p of resolveMarketOrderPayments(m,choices[i]!))for(const a of p.value.assets??[])needed.set(a.unit,(needed.get(a.unit)??0n)+BigInt(a.quantity));});const held=new Map(value.assets.map(a=>[a.unit,BigInt(a.quantity)]));if(BigInt(value.lovelace)<=0n)throw new Error("Refresh ordinary wallet ADA for fees and current output minimums.");if([...needed].some(([u,q])=>(held.get(u)??0n)<q))throw new Error("The wallet must fund both sources' named and wildcard quantities together.");return{ready:true};}catch(error){return{ready:false,error:error instanceof Error?error.message:"Choose every source payment."};}
}

export type JpgGeneralBatchItem={order:JpgGeneralValue;manifest:MarketOrderManifest;outputs:ForeignOutput[];terms:NonNullable<Listing["marketTerms"]>;priceAssets:Array<{unit:string;quantity:string}>;presentation:Payout[];requiredSigner:string};
export type JpgGeneralBatchPlan={action:"buy"|"unlist";items:JpgGeneralBatchItem[];outputs:ForeignOutput[];presentation:Payout[];priceAssets:Array<{unit:string;quantity:string}>;requiredSigner:string};

export function planJpgGeneralBatch(sources:readonly JpgValueSource[],wallet:string,protocol:ProtocolParameters,action:"buy"|"unlist",selected:readonly MarketPaymentSelection[]=[],walletAddresses:readonly string[]=[]):JpgGeneralBatchPlan{
 if(sources.length!==2)throw new Error("JPG batch requires exactly two selected sources.");
 const orders=sources.map(s=>action==="buy"?parseJpgGeneralValue(s):(s.inputAssets.length ? parseJpgPairedSource(s) : parseJpgValueOffer(s)));
 const manifests=orders.map(o=>o.manifest),refs=manifests.map(m=>m.orderId);if(new Set(refs).size!==2)throw new Error("JPG batch repeats an original source.");
 const keys=new Set([wallet,...walletAddresses].map(jpgValuePaymentKey)),owner=manifests[0]!.makerAuthority;
 if(action==="unlist"&&(selected.length||manifests.some(m=>m.makerAuthority!==owner)||!keys.has(owner)))throw new Error("JPG cancellation batch requires the same controlled source owner without payments.");
 const choices=action==="buy"?jpgGeneralBatchPaymentSelections(manifests,selected):[[],[]];
 const items:JpgGeneralBatchItem[]=orders.map((order,i)=>{
  const source=sources[i]!;
  if(action==="buy"){
   if(keys.has(order.manifest.makerAuthority)||order.manifest.obligations.some(p=>keys.has(jpgValuePaymentKey(p.address))))throw new Error("JPG batch maker or recipient aliases the connected wallet.");
   const p=planJpgGeneralValue(source,wallet,protocol,choices[i]!);return{order:p.order,manifest:p.manifest,outputs:[...p.outputs,p.nftOutput!],terms:p.terms,priceAssets:p.priceAssets,presentation:jpgGeneralPresentation(p),requiredSigner:p.requiredSigner};
  }
  const manifest:MarketOrderManifest={...structuredClone(order.manifest),refundAddress:wallet,offered:[],obligations:[],sourceAllocations:[{role:"maker",address:wallet,value:{lovelace:source.inputLovelace.toString(),assets:source.inputAssets.map(a=>({...a}))}}]};
  assertMarketOrderManifest(manifest);
  const refund=normalizeForeignOutput({address:wallet,assets:marketOrderAssets(manifest.source.value),label:"Returned to you"},protocol),coins=Assets.lovelaceOf(refund.assets),minimum=coins-source.inputLovelace;
  return{order,manifest,outputs:[refund],priceAssets:[],requiredSigner:owner,terms:{payouts:[],sellerLovelace:"0",royaltyLovelace:"0",venueFeeLovelace:"0",depositLovelace:coins.toString(),escrowLovelace:source.inputLovelace.toString(),nftDepositLovelace:"0"},presentation:[{address:wallet,lovelace:coins.toString(),assets:source.inputAssets.map(a=>({...a})),label:"Returned to you",side:"info"},{address:"",lovelace:order.price.toString(),label:"Ask",side:"info"},...(minimum>0n?[{address:wallet,lovelace:minimum.toString(),label:"Additional output funding",side:"debit" as const}]:[])]};
 });
 const outputs=items.flatMap(p=>p.outputs);if(outputs.length+(action==="buy"?1:0)>256)throw new Error("JPG batch exceeds the complete physical output bound.");
 const native=new Map<string,bigint>();for(const p of items)for(const a of p.priceAssets)native.set(a.unit,(native.get(a.unit)??0n)+BigInt(a.quantity));
 return{action,items,outputs,presentation:items.flatMap(p=>p.presentation),requiredSigner:items[0]!.requiredSigner,priceAssets:[...native].sort(([a],[b])=>a.localeCompare(b)).map(([unit,q])=>({unit,quantity:q.toString()}))};
}

export function assertJpgGeneralBatchListing(listing:Listing,item:JpgGeneralBatchItem):void{
 const m=listing.marketOrder,expected=item.manifest,focus=item.order.source.inputAssets.find(a=>a.unit===listing.asset.unit);
 if(!m||marketOrderManifestKey(m)!==marketOrderManifestKey(expected)||listing.marketProfile!=="jpg-v2-swap"||listing.venue!=="jpg-v2"||listing.marketAddress!==item.order.source.sourceAddress||listing.marketOwnerKey!==expected.makerAuthority||listing.seller!==item.order.manifest.refundAddress||!focus||listing.asset.quantity!==focus.quantity||listing.asset.unit!==listing.asset.policyId+listing.asset.assetName||listing.collectionPolicyId!==listing.asset.policyId||listing.nativePrice||listing.priceLovelace!==item.order.price.toString()||JSON.stringify(listing.priceAssets??[])!==JSON.stringify(item.priceAssets))throw new Error("JPG batch original source, complete allocations or price changed after review.");
}
