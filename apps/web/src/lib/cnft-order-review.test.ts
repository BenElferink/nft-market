import {describe,expect,it} from "vitest";
import type {Listing,TxIntent,MarketOrderManifest} from "@aggro/types";
import {assertCnftPreparedOrderReview} from "./cnft-order-review";
import {addressFromPaymentStake} from "@aggro/tx/scripts";
const unit="aa".repeat(28),ref={txHash:"cc".repeat(32),index:0};
const m:MarketOrderManifest={version:1,orderId:"cnft-v1:"+ref.txHash+"#0",network:"mainnet",profile:"cnft-v1",source:{ref,address:"source",datumHash:"dd".repeat(32),value:{lovelace:"3000000",assets:[{unit,quantity:"7"}]}},makerAuthority:"11".repeat(28),refundAddress:"owner",offered:[{unit,quantity:"7"}],obligations:[{payoutIndex:0,address:"owner",exact:{lovelace:"100000000"}}]};
const l:Listing={id:m.orderId,venue:"cnftio",chain:"cardano",utxo:ref,marketProfile:"cnft-v1",asset:{unit,policyId:unit,assetName:"",quantity:"7"},seller:"owner",priceLovelace:"100000000",name:"Raw",image:"",collectionPolicyId:unit,marketOrder:m};
const draft:TxIntent={kind:"buy",chain:"cardano",venue:"cnftio",aggroService:true,description:"Raw",notes:[],payouts:[],build:{action:"buy",listings:[l],selectedReceives:[{unit,quantity:"2"}]}};
function prepared(){const p=structuredClone(draft);if(p.build?.action!=="buy")throw new Error();p.build.listings[0]!.marketOrder!.offered=[{unit,quantity:"2"}];return p;}
describe("CNFT preparation preserves user raw intent",()=>{
 it("admits authoritative source partition enrichment",()=>expect(()=>assertCnftPreparedOrderReview(draft,prepared())).not.toThrow());
 it.each(["choice","recipient","source","membership"])("rejects changed %s before showing a signing review",field=>{const p=prepared();if(p.build?.action!=="buy")throw new Error();const order=p.build.listings[0]!.marketOrder!;if(field==="choice")p.build.selectedReceives=[{unit,quantity:"3"}];else if(field==="recipient")order.obligations[0]!.address="other";else if(field==="source")order.source.value.lovelace="1";else order.offered=[{unit,quantity:"3"}];expect(()=>assertCnftPreparedOrderReview(draft,p)).toThrow(/choices changed/);});
 it("binds the configured exit branch and original CloseInfo before displaying a review",()=>{
  const owner=addressFromPaymentStake(m.makerAuthority,null,"mainnet"),model={...l,marketProfile:"cnft-v3-direct",cnftClose:{timeout:"123000",emergencyKey:"22".repeat(28),requiredValue:{lovelace:"1"}},marketOrder:{...m,profile:"cnft-v3-direct",refundAddress:owner}};
  const before:TxIntent={...draft,kind:"unlist",aggroService:false,build:{action:"unlist",listings:[model],cnftAction:"close"}},after=structuredClone(before);
  expect(()=>assertCnftPreparedOrderReview(before,after)).not.toThrow();
  if(after.build?.action!=="unlist")throw new Error();after.build.cnftAction="emergency-close";expect(()=>assertCnftPreparedOrderReview(before,after)).toThrow(/choices changed/);
  after.build.cnftAction="close";after.build.listings[0]!.cnftClose!.requiredValue.lovelace="2";expect(()=>assertCnftPreparedOrderReview(before,after)).toThrow(/choices changed/);
 });
});
