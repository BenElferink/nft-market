import {describe,expect,it} from "vitest";
import {jpgAdaAliasFixture,aliasWallet,aliasMaker,aliasSecondWallet,aliasProtocol} from "../test-fixtures/jpg-ada-alias.ts";
import {planJpgValueOffer} from "./jpg-value-offer.ts";
import {valueOfferIntent} from "./value-offer-intent.ts";


describe("existing JPG ADA-only recipient authority",()=>{
 it.each([{},{paired:true,wildcard:true},{secondKey:true},{paired:true,secondKey:true,wildcard:true},{paired:true,sameAddress:true,wildcard:true}])("credits original ADA-only wallet payouts once $paired $secondKey",options=>{
  const f=jpgAdaAliasFixture(options),p=f.prepared();
  expect(p.settlement.price).toBe(100000000n);expect(p.settlement.seller).toBe(84000000n);
  expect(p.intent.payouts.filter(r=>r.side==="credit").reduce((q,r)=>q+BigInt(r.lovelace),0n)).toBe(92000000n);
  expect(p.intent.payouts.filter(r=>r.label==="Offer recipient"&&r.side==="credit").map(r=>[r.address,r.lovelace])).toEqual([[f.firstAlias,"5000000"],[f.secondAlias,"3000000"]]);
  expect(p.settlement.manifest.sourceAllocations?.reduce((q,r)=>q+BigInt(r.value.lovelace),0n)).toBe(100000000n);
  expect(f.intent.payouts.filter(r=>r.side==="credit").reduce((q,r)=>q+BigInt(r.lovelace),0n)).toBe(92000000n);
 });
 it("rejects exact-plus-wild native aliases at every connected payment key",()=>{
  for(const secondKey of [false,true]){const f=jpgAdaAliasFixture({secondKey,nativeAlias:true,wildcard:true});
   expect(()=>planJpgValueOffer(f.sourceView,"accept-offer",aliasWallet,aliasProtocol,f.selected,f.addresses)).toThrow(/native offer recipient/);
   expect(()=>valueOfferIntent(f.offer,"accept-offer",aliasWallet,f.selected,f.addresses)).toThrow(/native assets must leave/);
  }
 });
 it("keeps maker distinct even when claimed through another connected address",()=>{const f=jpgAdaAliasFixture();expect(()=>planJpgValueOffer(f.sourceView,"accept-offer",aliasWallet,aliasProtocol,[],[aliasMaker,aliasSecondWallet])).toThrow(/maker/);});
});
