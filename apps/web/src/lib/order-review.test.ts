import { describe,expect,it } from "vitest";
import type { Listing,TxIntent } from "@aggro/types";
import { VENUE_ADDRESSES } from "@aggro/types";
import { maker, makerKey, alternate, offer } from "../../../../packages/tx/test-fixtures/value-offer-ui";
import { assertPreparedOrderReview } from "./order-review";
import { sameIntentAction } from "./submit-intent";

function offerIntent():TxIntent {return {kind:"accept-offer",chain:"cardano",venue:"jpg-v2",aggroService:false,description:"Complete raw order",notes:[],payouts:[],build:{action:"accept-offer",offer:offer(),selectedPayments:[{payoutIndex:0,policyId:"ab".repeat(28),assets:[{unit:"ab".repeat(28),quantity:"3"}]}]}};}
function tokenRiotReturn(action: "unlist" | "cancel-offer") {
 const existing=offer(),unit="aa".repeat(28)+"41",incidental="bb".repeat(28),m=existing.marketOrder!;
 existing.venue="tokenriot";existing.marketProfile="tokenriot-market";existing.marketAddress=VENUE_ADDRESSES.tokenriot;
 existing.offeror=maker;existing.policyId=unit.slice(0,56);existing.assetName=unit.slice(56);existing.amountLovelace="3000000";existing.targetListing={txHash:"cc".repeat(32),index:4};
 m.profile="tokenriot-market";m.orderId=`tokenriot-market:${existing.utxo.txHash}#${existing.utxo.index}`;m.source.address=existing.marketAddress;m.source.value={lovelace:"3000000",assets:[{unit,quantity:"1"},{unit:incidental,quantity:"18446744073709551615"}]};m.makerAuthority=makerKey;m.refundAddress=maker;m.offered=structuredClone(m.source.value.assets!);m.obligations=[{payoutIndex:0,address:maker,exact:{lovelace:"9000000",assets:[{unit:"cc".repeat(28),quantity:"7"}]}}];
 const listing:Listing={id:"legacy display ID",utxo:existing.utxo,venue:"tokenriot",chain:"cardano",marketProfile:existing.marketProfile,marketAddress:existing.marketAddress,marketOwnerKey:makerKey,marketOrder:m,seller:maker,asset:{unit,policyId:unit.slice(0,56),assetName:unit.slice(56),quantity:"1"},collectionPolicyId:unit.slice(0,56),name:"Original source",image:"",priceLovelace:"9000000"};
 const draft:TxIntent={kind:action,chain:"cardano",venue:"tokenriot",aggroService:false,description:"Withdraw existing source",notes:[],payouts:[],build:action==="unlist"?{action,listings:[listing]}:{action,offer:existing}};
 const prepared=structuredClone(draft),returned=returnSource(prepared).marketOrder!;
 returned.offered=[];returned.sourceAllocations=[{role:"maker",address:maker,value:structuredClone(returned.source.value)}];
 if(action==="cancel-offer")returned.obligations=[];
 return {draft,prepared};
}
function returnSource(intent:TxIntent){const b=intent.build;if(b?.action==="unlist")return b.listings[0]!;if(b?.action==="cancel-offer")return b.offer;throw new Error("return fixture");}
describe("source-bound preparation review",()=>{
 it("allows independent current allocations without changing the original source",()=>{
  const draft=offerIntent(),prepared=structuredClone(draft);
  if(prepared.build?.action!=="accept-offer")throw new Error("fixture");
  prepared.build.offer.marketOrder!.sourceAllocations=[];
  expect(()=>assertPreparedOrderReview(draft,prepared)).not.toThrow();
 });
 it.each(["source","obligation","authority","selection","refund","offered"])("rejects changed %s during preparation",kind=>{
  const draft=offerIntent(),prepared=structuredClone(draft);
  if(prepared.build?.action!=="accept-offer")throw new Error("fixture");
  const m=prepared.build.offer.marketOrder!;
  if(kind==="source")m.source.value.lovelace="1";
  if(kind==="obligation")m.obligations[0]!.exact.lovelace="1";
  if(kind==="authority")m.makerAuthority="44".repeat(28);
  if(kind==="refund")m.refundAddress="changed";
  if(kind==="offered")m.offered=[{unit:"ab".repeat(28),quantity:"1"}];
  if(kind==="selection")prepared.build.selectedPayments![0]!.assets[0]!.quantity="4";
  expect(()=>assertPreparedOrderReview(draft,prepared)).toThrow(/changed/);
 });
 it("retains explicit empty receive selection and pending raw choices",()=>{
  const draft=offerIntent(),different=structuredClone(draft);
  if(different.build?.action!=="accept-offer")throw new Error("fixture");
  different.build.selectedReceives=[];
  expect(sameIntentAction(draft,different)).toBe(false);
  expect(()=>assertPreparedOrderReview(draft,different)).toThrow(/changed/);
 });
 it("allows a fresh royalty ceiling but preserves all selected migration prices",()=>{
  const o=offer(),listing:Listing={id:o.id,utxo:o.utxo,venue:o.venue,marketProfile:o.marketProfile,marketAddress:o.marketAddress,marketOrder:o.marketOrder,seller:o.offeror,asset:{policyId:o.policyId,assetName:o.assetName??"",unit:o.policyId+(o.assetName??""),quantity:"1"},priceLovelace:"1",collectionPolicyId:o.policyId,name:"Source",image:""};
  const draft:TxIntent={kind:"migrate",chain:"cardano",venue:o.venue,description:"Explicit prices",aggroService:true,payouts:[],notes:[],build:{action:"migrate",listing,items:[{unit:listing.asset.unit,quantity:"1",priceLovelace:"17000000"}]}};
  const prepared=structuredClone(draft);if(prepared.build?.action!=="migrate")throw new Error("fixture");
  prepared.build.items![0]!.maxRoyaltyBps="250";
  expect(()=>assertPreparedOrderReview(draft,prepared)).not.toThrow();expect(sameIntentAction(draft,prepared)).toBe(true);
  prepared.build.items![0]!.priceLovelace="29000000";
  expect(()=>assertPreparedOrderReview(draft,prepared)).toThrow(/prices changed/);expect(sameIntentAction(draft,prepared)).toBe(false);
 });
});

describe("Token Riot exact existing-owner return review",()=>{
 it.each(["unlist","cancel-offer"] as const)("accepts only the complete maker return for %s",action=>{
  const {draft,prepared}=tokenRiotReturn(action);
  expect(returnSource(draft).marketOrder!.obligations).not.toHaveLength(0);
  expect(()=>assertPreparedOrderReview(draft,prepared)).not.toThrow();
  expect(returnSource(prepared).marketOrder!.sourceAllocations![0]!.value.assets![1]!.quantity).toBe("18446744073709551615");
  if(action==="unlist")expect(returnSource(prepared).marketOrder!.obligations).toEqual(returnSource(draft).marketOrder!.obligations);
  else expect(returnSource(prepared).marketOrder!.obligations).toEqual([]);
 });
 it.each(["unlist","cancel-offer"] as const)("retains original thin projection compatibility for %s",action=>{
  const {draft,prepared}=tokenRiotReturn(action);
  delete returnSource(draft).marketOrder;
  expect(()=>assertPreparedOrderReview(draft,prepared)).not.toThrow();
  delete returnSource(prepared).marketOrder;
  expect(()=>assertPreparedOrderReview(draft,prepared)).not.toThrow();
 });
 const mutations: Array<[string,(intent:TxIntent)=>void]>=[
  ["source ADA",intent=>{const m=returnSource(intent).marketOrder!;m.source.value.lovelace="3000001";m.sourceAllocations![0]!.value.lovelace="3000001";}],
  ["source native quantity",intent=>{const m=returnSource(intent).marketOrder!;m.source.value.assets![1]!.quantity="18446744073709551614";m.sourceAllocations![0]!.value.assets![1]!.quantity="18446744073709551614";}],
  ["original datum",intent=>{returnSource(intent).marketOrder!.source.datumHash="44".repeat(32);}],
  ["source ref",intent=>{const m=returnSource(intent).marketOrder!;m.source.ref.index=2;m.orderId=`tokenriot-market:${m.source.ref.txHash}#2`;}],
  ["order ID",intent=>{returnSource(intent).marketOrder!.orderId="changed";}],
  ["network",intent=>{returnSource(intent).marketOrder!.network="preview";}],
  ["profile",intent=>{returnSource(intent).marketOrder!.profile="jpg-v2-swap";}],
  ["maker",intent=>{returnSource(intent).marketOrder!.makerAuthority="44".repeat(28);}],
  ["projected owner",intent=>{const source=returnSource(intent);if("seller" in source)source.seller=alternate;else source.offeror=alternate;}],
  ["refund",intent=>{const m=returnSource(intent).marketOrder!;m.refundAddress=alternate;m.sourceAllocations![0]!.address=alternate;}],
  ["allocation recipient",intent=>{returnSource(intent).marketOrder!.sourceAllocations![0]!.address=alternate;}],
  ["allocation role",intent=>{returnSource(intent).marketOrder!.sourceAllocations![0]!.role="continuation";}],
  ["allocation quantity",intent=>{returnSource(intent).marketOrder!.sourceAllocations![0]!.value.assets![1]!.quantity="7";}],
  ["split allocation",intent=>{const m=returnSource(intent).marketOrder!;m.sourceAllocations![0]!.value.lovelace="2999999";m.sourceAllocations!.push({role:"maker",address:maker,value:{lovelace:"1"}});}],
  ["missing allocation",intent=>{delete returnSource(intent).marketOrder!.sourceAllocations;}],
  ["remaining offered Value",intent=>{const m=returnSource(intent).marketOrder!;m.offered=structuredClone(m.source.value.assets!);}],
  ["wallet funding",intent=>{returnSource(intent).marketOrder!.walletFunding=[{address:maker,value:{lovelace:"0",assets:[{unit:"aa".repeat(28),quantity:"1"}]}}];}],
  ["missing prepared manifest",intent=>{delete returnSource(intent).marketOrder;}],
  ["extra source",intent=>{const b=intent.build;if(b?.action==="unlist")b.listings.push(structuredClone(b.listings[0]!));else if(b?.action==="cancel-offer")b.offers=[b.offer];}],
 ];
 for(const action of ["unlist","cancel-offer"] as const)it.each(mutations)(`${action} rejects changed %s`,(_name,mutate)=>{
  const {draft,prepared}=tokenRiotReturn(action);mutate(prepared);
  expect(()=>assertPreparedOrderReview(draft,prepared)).toThrow(/changed/);
 });
 it("preserves exact unlist obligations and requires cancelled target obligations to be empty",()=>{
  const unlist=tokenRiotReturn("unlist"),cancel=tokenRiotReturn("cancel-offer");
  returnSource(unlist.prepared).marketOrder!.obligations=[];
  returnSource(cancel.prepared).marketOrder!.obligations=structuredClone(returnSource(cancel.draft).marketOrder!.obligations);
  expect(()=>assertPreparedOrderReview(unlist.draft,unlist.prepared)).toThrow(/changed/);
  expect(()=>assertPreparedOrderReview(cancel.draft,cancel.prepared)).toThrow(/changed/);
 });
 it("does not normalize Token Riot buy or existing-offer acceptance",()=>{
  const unlist=tokenRiotReturn("unlist"),cancel=tokenRiotReturn("cancel-offer"),beforeListing=returnSource(unlist.draft),afterListing=returnSource(unlist.prepared),beforeOffer=returnSource(cancel.draft),afterOffer=returnSource(cancel.prepared);
  if(!("asset" in beforeListing)||!("asset" in afterListing)||!("offeror" in beforeOffer)||!("offeror" in afterOffer))throw new Error("trade fixture");
  const buy=(listing:Listing):TxIntent=>({...unlist.draft,kind:"buy",aggroService:true,build:{action:"buy",listings:[listing]}});
  const accept=(existing:typeof beforeOffer):TxIntent=>({...cancel.draft,kind:"accept-offer",build:{action:"accept-offer",offer:existing}});
  expect(()=>assertPreparedOrderReview(buy(beforeListing),buy(afterListing))).toThrow(/changed/);
  expect(()=>assertPreparedOrderReview(accept(beforeOffer),accept(afterOffer))).toThrow(/changed/);
 });
 it("does not grant another venue an owner-return identity exception",()=>{
  const {draft,prepared}=tokenRiotReturn("unlist");
  for(const intent of [draft,prepared]){intent.venue="jpg-v2";const source=returnSource(intent);source.venue="jpg-v2";source.marketProfile="jpg-v2-swap";source.marketAddress=VENUE_ADDRESSES["jpg-v2"];const m=source.marketOrder!;m.profile="jpg-v2-swap";m.orderId=`jpg-v2-swap:${m.source.ref.txHash}#${m.source.ref.index}`;m.source.address=source.marketAddress;}
  expect(()=>assertPreparedOrderReview(draft,prepared)).toThrow(/changed/);
 });
});
