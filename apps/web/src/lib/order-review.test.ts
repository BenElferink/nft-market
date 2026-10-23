import { describe,expect,it } from "vitest";
import type { Listing,TxIntent } from "@aggro/types";
import { offer } from "../../../../packages/tx/test-fixtures/value-offer-ui";
import { assertPreparedOrderReview } from "./order-review";
import { sameIntentAction } from "./submit-intent";

function offerIntent():TxIntent {return {kind:"accept-offer",chain:"cardano",venue:"jpg-v2",aggroService:false,description:"Complete raw order",notes:[],payouts:[],build:{action:"accept-offer",offer:offer(),selectedPayments:[{payoutIndex:0,policyId:"ab".repeat(28),assets:[{unit:"ab".repeat(28),quantity:"3"}]}]}};}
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
