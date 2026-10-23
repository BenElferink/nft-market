import {describe,expect,it} from "vitest";
import type { ActivityEvent } from "@aggro/api";
import { rawPeerOffer,rawPeerStub,unit as rawUnit } from "../../../../packages/tx/test-fixtures/tokenriot-raw-peer-ui";
import type {Listing,Offer} from "@aggro/types";
import {VENUE_ADDRESSES} from "@aggro/types";
import {marketAssetRouteAvailable,rawOfferTargetRequests} from "./market-asset-route";
const unit="aa".repeat(28)+"41",ref={txHash:"cc".repeat(32),index:0};
const listing:Listing={id:"jpg-v3-ask:"+ref.txHash+"#0",venue:"jpg-v3",chain:"cardano",marketProfile:"jpg-v3-ask",marketAddress:VENUE_ADDRESSES["jpg-v3"],utxo:ref,seller:"seller",priceLovelace:"10000000",name:"Raw asset",image:"",asset:{unit,policyId:unit.slice(0,56),assetName:"41",quantity:"7"},collectionPolicyId:unit.slice(0,56),marketOrder:{version:1,orderId:"jpg-v3-ask:"+ref.txHash+"#0",network:"mainnet",profile:"jpg-v3-ask",source:{ref,address:VENUE_ADDRESSES["jpg-v3"],datumHash:"dd".repeat(32),value:{lovelace:"3000000",assets:[{unit,quantity:"7"}]}},makerAuthority:"11".repeat(28),refundAddress:"owner",offered:[{unit,quantity:"7"}],obligations:[]}};
const offer:Offer={id:"offer",venue:"jpg-v2",chain:"cardano",marketProfile:"jpg-v2-swap",marketAddress:VENUE_ADDRESSES["jpg-v2"],utxo:ref,kind:"asset",offeror:"maker",policyId:unit.slice(0,56),assetName:"41",amountLovelace:"10000000",marketOrder:{...listing.marketOrder!,profile:"jpg-v2-swap",orderId:"jpg-v2-swap:"+ref.txHash+"#0",source:{...listing.marketOrder!.source,address:VENUE_ADDRESSES["jpg-v2"]},offered:[],obligations:[{payoutIndex:0,address:"maker",exact:{lovelace:"0",assets:[{unit,quantity:"7"}]}}]}};
describe("source-backed raw native asset entry points",()=>{
 it("keeps ordinary NFT routes and exposes complete raw source buys/recovery",()=>{expect(marketAssetRouteAvailable({...listing,asset:{...listing.asset,quantity:"1"},marketOrder:undefined},[])).toBe(true);expect(marketAssetRouteAvailable(listing,[])).toBe(true);expect(marketAssetRouteAvailable({...listing,recoveryOnly:true,marketOrder:{...listing.marketOrder!,offered:[]}},[])).toBe(true);});
 it("exposes fixed and wildcard existing Value offers without a listed source",()=>{const unlisted={...listing,seller:"",marketOrder:undefined};expect(marketAssetRouteAvailable(unlisted,[offer])).toBe(true);expect(marketAssetRouteAvailable(unlisted,[{...offer,marketOrder:{...offer.marketOrder!,obligations:[{payoutIndex:0,address:"maker",exact:{lovelace:"0"},wildcards:[{policyId:unit.slice(0,56),quantity:"7"}]}]}}])).toBe(true);});
 it("does not turn ordinary fungible, stale or unsafe documents into a route",()=>{expect(marketAssetRouteAvailable({...listing,marketOrder:undefined},[])).toBe(false);expect(marketAssetRouteAvailable({...listing,utxo:{...ref,index:1}},[])).toBe(false);expect(marketAssetRouteAvailable({...listing,marketProfile:"tokhun-v1",marketOrder:{...listing.marketOrder!,profile:"tokhun-v1"}},[])).toBe(false);expect(marketAssetRouteAvailable({...listing,asset:{...listing.asset,quantity:"0"}},[offer])).toBe(false);expect(marketAssetRouteAvailable({...listing,marketOrder:{...listing.marketOrder!,offered:[]}},[])).toBe(false);});
});

it("uses authenticated exact or wildcard requests while global supply is unknown",()=>{
 const unknown={...listing,seller:"",marketOrder:undefined,asset:{...listing.asset,quantity:undefined}};
 expect(marketAssetRouteAvailable(unknown,[offer])).toBe(true);
 expect(marketAssetRouteAvailable(unknown,[{...offer,marketOrder:{...offer.marketOrder!,obligations:[{payoutIndex:0,address:"maker",exact:{lovelace:"0"},wildcards:[{policyId:unit.slice(0,56),quantity:"3"}]}]}}])).toBe(true);
 expect(marketAssetRouteAvailable(unknown,[])).toBe(false);
 expect(marketAssetRouteAvailable(unknown,[{...offer,marketOrder:{...offer.marketOrder!,source:{...offer.marketOrder!.source,address:VENUE_ADDRESSES["jpg-v3"]}}}])).toBe(false);
 expect(marketAssetRouteAvailable(unknown,[{...offer,marketOrder:{...offer.marketOrder!,orderId:"unrelated"}}])).toBe(false);
 expect(marketAssetRouteAvailable(unknown,[{...offer,utxo:{...ref,index:1}}])).toBe(false);
 expect(marketAssetRouteAvailable(unknown,[{...offer,marketProfile:"tokhun-v1",marketOrder:{...offer.marketOrder!,profile:"tokhun-v1"}}])).toBe(false);
});

it("adds exact recipient requests within one source and keeps wildcards and distinct orders separate",()=>{
 const m=offer.marketOrder!,rows=[{payoutIndex:0,address:"maker",exact:{lovelace:"0",assets:[{unit,quantity:"7"}]}},{payoutIndex:1,address:"fee",exact:{lovelace:"0",assets:[{unit,quantity:"2"}]},wildcards:[{policyId:unit.slice(0,56),quantity:"3"}]}];
 const a={...offer,marketOrder:{...m,obligations:rows}};
 expect(rawOfferTargetRequests(unit,[a,{...a,projectionId:"second"}])).toEqual([{orderId:m.orderId,exactQuantity:"9",wildcardQuantity:"3"}]);
 const b={...a,utxo:{...ref,index:1},marketOrder:{...a.marketOrder,orderId:"jpg-v2-swap:"+ref.txHash+"#1",source:{...m.source,ref:{...ref,index:1}}}};
 expect(rawOfferTargetRequests(unit,[a,b])).toHaveLength(2);
 expect(rawOfferTargetRequests(unit,[{...a,marketOrder:{...a.marketOrder,obligations:[{payoutIndex:0,address:"maker",exact:{lovelace:"0",assets:[{unit,quantity:"bad"}]}}]}}])).toEqual([]);
});


it("keeps global supply separate from bounded ledger request quantities",()=>{
 const known={...listing,seller:"",marketOrder:undefined,asset:{...listing.asset,quantity:"9999999999999999999999999"}};
 expect(marketAssetRouteAvailable(known,[offer])).toBe(true);
 expect(rawOfferTargetRequests(unit,[{...offer,marketOrder:{...offer.marketOrder!,obligations:[{payoutIndex:0,address:"maker",exact:{lovelace:"0",assets:[{unit,quantity:(256n*0xffffffffffffffffn+1n).toString()}]}}]}}])).toEqual([]);
});


it("keeps a consumed raw order reachable from canonical native membership without creating current trade terms",()=>{const offer=rawPeerOffer(),stub=rawPeerStub(),event:ActivityEvent={id:"accept:raw",kind:"accept",venue:"tokenriot",label:"Raw exchange",at:"2026-10-23T00:00:00Z",ago:"1m",policyId:rawUnit.slice(0,56),unit:rawUnit,marketOrder:offer.marketOrder,targetSourceOrder:offer.targetSourceOrder,priceScope:"order",amountLovelace:"0"};expect(marketAssetRouteAvailable(stub,[],[event])).toBe(true);expect(marketAssetRouteAvailable(stub,[],[])).toBe(false);expect(marketAssetRouteAvailable({...stub,asset:{...stub.asset,unit:"ee".repeat(28)}},[],[event])).toBe(false);expect(stub.marketOrder).toBeUndefined();expect(stub.asset.quantity).toBeUndefined();});
