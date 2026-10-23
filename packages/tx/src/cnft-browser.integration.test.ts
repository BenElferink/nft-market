// @vitest-environment node
import { Address, AssetName, Assets, CBOR, Data, DatumHash, KeyHash, Mint, PolicyId, PrivateKey, ScriptHash, Time, TransactionHash, Transaction, TransactionBody, TransactionInput, TransactionWitnessSet, TxOut, PlutusV1, UTxO, mainnet } from "@evolution-sdk/evolution";
import type { ProtocolParameters } from "@evolution-sdk/evolution/sdk/provider/Provider";
import type { ContractRelease, PublicUTxO } from "@aggro/api";
import type { Listing, MarketAction, Offer, TxIntent } from "@aggro/types";
import { afterAll, beforeAll, describe, expect, it, vi } from "vitest";
const candidateActions = vi.hoisted(() => ({
  "cnft-v1": ["buy", "unlist"],
  "cnft-v2": ["buy", "unlist"],
  "cnft-v3-direct": ["buy", "unlist", "acceptOffer", "cancelOffer"],
  "cnft-v3-escrow": ["cancelOffer"],
  "cnft-v3-exchanger": ["cancelOffer"],
} satisfies Record<string, MarketAction[]>));
// Approve candidate actions in test catalogs only. In particular, preserve the
// actual dual escrow/counter Exchanger role instead of changing dependency roles.
vi.mock("../../../backend/registry/market-profiles.json", async original => {
  const { default: catalog } = await original<{ default: typeof import("../../../backend/registry/market-profiles.json") }>();
  return { default: { ...catalog, profiles: catalog.profiles.map(profile => {
    const approval = Object.entries(candidateActions).find(([id]) => id === profile.id)?.[1];
    return approval ? { ...profile, actions: { ...profile.actions, ...Object.fromEntries(approval.map(action => [action, true])) } } : profile;
  }) } };
});
import programs from "../test-fixtures/cnft-protocol-programs.json";
import protocol from "../test-fixtures/mainnet-protocol-2026-10-14.json";
import compatibleMainnet from "../test-fixtures/cnft-compatible-mainnet.json";
import { createCnftBrowserHarness } from "../test-fixtures/cnft-browser-harness.ts";
import { createForeignGoHarness } from "../test-fixtures/foreign-browser-harness.ts";
import { CNFT_ACTIVITY_NAME, CNFT_ACTIVITY_POLICY, CNFT_BID_POLICY, CNFT_EXCHANGER_CONFIG, CNFT_HASHES, CNFT_INCOMPATIBLE_ACTIVITY_POLICY, cnftValueData, decodeCnftOrder, type CnftProfile, type CnftSource, type CnftValue } from "./cnft-protocol.ts";
import {splitMarketOrderPayment} from "./market-order-manifest.ts";
import { cnftPresentation, planCnftSettlement } from "./cnft-settlement.ts";
import { buildUnsignedTx } from "./build-tx.ts";
import { assertFinalCnftOperation, type CnftOperation } from "./cnft-browser-flow.ts";
import { approvedReleases } from "./approved-release.ts";
import { compileRelease } from "./release-cli.ts";
import { applyFeeQuote, type FeeQuote } from "./fees.ts";
import { makePublicChainClient, type PublicAPI } from "./public-provider.ts";
import { deriveStagedRecoveryProof } from "./staged-recovery.ts";
import { legacyFeeReceipt } from "./legacy-fee-authorization.ts";
import { addressFromPaymentStake, paymentKeyHashHex, scriptAddressFromHash } from "./scripts.ts";
import { bytesToHex, hexToBytes } from "./hex.ts";
import { authenticateDatum, datumWitnessPreimages, decodeDatumTransaction, serializeDatumTransaction, withDatumWitnesses } from "./datum-witness.ts";
import { databaseBackedIntegrationEnabled } from "./integration-prerequisites.ts";
import { blake2b } from "@noble/hashes/blake2.js";
const hasDB = databaseBackedIntegrationEnabled(), ownerSeed = "11".repeat(32), buyerSeed = "22".repeat(32);
const owner=KeyHash.toHex(KeyHash.fromPrivateKey(PrivateKey.fromHex(ownerSeed))), buyerKey=KeyHash.toHex(KeyHash.fromPrivateKey(PrivateKey.fromHex(buyerSeed))), buyer=addressFromPaymentStake(buyerKey,"33".repeat(28),"mainnet"), incidental="66".repeat(28)+"61", nft="aa".repeat(28)+"41", boost="55".repeat(28);
const c=(index:number,fields:Data.Data[]=[])=>new Data.Constr({index:BigInt(index),fields}), b=(hex:string)=>hex?hexToBytes(hex):new Uint8Array(), v=(lovelace:bigint,assets:CnftValue["assets"]=[]):CnftValue=>({lovelace,assets});
const auth=KeyHash.toHex(KeyHash.fromPrivateKey(PrivateKey.fromHex("79".repeat(32))));
let release:ContractRelease,harness:ReturnType<typeof createCnftBrowserHarness>,privateHarness:ReturnType<typeof createForeignGoHarness>;const previous=approvedReleases.mainnet;
beforeAll(()=>{release=compileRelease("mainnet","01".repeat(32)+"#0","private-cnft-browser-proof",auth);approvedReleases.mainnet=release;harness=createCnftBrowserHarness();privateHarness=createForeignGoHarness(candidateActions);},60_000);
afterAll(()=>{harness?.cleanup();privateHarness?.cleanup();approvedReleases.mainnet=previous;vi.useRealTimers();});
function marker<T>(output:string,prefix:string):T { const line=output.split("\n").find(line=>line.startsWith(prefix));if(!line)throw new Error(output);return JSON.parse(line.slice(prefix.length)) as T; }
function direct(offer=false,policy=CNFT_ACTIVITY_POLICY){return c(0,[b(owner),[c(0,[b(owner),cnftValueData(offer?v(0n,[{unit:nft,quantity:"1"}]):v(100_000_000n))]),...(offer?[c(0,[b("44".repeat(28)),cnftValueData(v(2_000_000n))])]:[])],c(1),b(CNFT_ACTIVITY_NAME),b(policy),b("434e4654"),b(boost),b("44".repeat(28))]);}
function source(profile:CnftProfile,datum:Data.Data,lovelace="2000000",assets=[{unit:nft,quantity:"1"}]):PublicUTxO{const raw=Data.toCBORHex(datum,CBOR.CANONICAL_OPTIONS);return{txHash:"cc".repeat(32),index:0,address:scriptAddressFromHash(ScriptHash.fromHex(CNFT_HASHES[profile]),"mainnet"),lovelace,assets,datumType:"hash",datum:raw,datumHash:bytesToHex(blake2b(hexToBytes(raw),{dkLen:32}))};}
function asSource(row:PublicUTxO,profile:CnftProfile):CnftSource{return{profile,sourceAddress:row.address,datumType:"hash",datumCbor:row.datum!,datumHash:row.datumHash!,inputLovelace:BigInt(row.lovelace),inputAssets:row.assets,network:"mainnet"};}
function parameters():ProtocolParameters{return{...protocol,keyDeposit:BigInt(protocol.keyDeposit),poolDeposit:BigInt(protocol.poolDeposit),drepDeposit:BigInt(protocol.drepDeposit),govActionDeposit:BigInt(protocol.govActionDeposit),maxTxExMem:BigInt(protocol.maxTxExMem),maxTxExSteps:BigInt(protocol.maxTxExSteps),coinsPerUtxoByte:BigInt(protocol.coinsPerUtxoByte)};}
function escrowSource(){const datum=c(0,[b(owner),c(0,[100_000_000n,cnftValueData(v(0n,[{unit:nft,quantity:"1"}])),10n,20n]),b(CNFT_HASHES["cnft-v3-direct"]),b(CNFT_BID_POLICY)]);return source("cnft-v3-escrow",datum,"100000000",[{unit:CNFT_BID_POLICY+CNFT_HASHES["cnft-v3-escrow"],quantity:"1"},{unit:incidental,quantity:"3"}]);}
function exchangerSources(policy:string){
 const counter=source("cnft-v3-exchanger",c(1,[c(0,[10n,b(policy),b(CNFT_ACTIVITY_NAME)])]),"5000000",[{unit:CNFT_EXCHANGER_CONFIG.counterUnit,quantity:"1"},{unit:CNFT_EXCHANGER_CONFIG.rewardUnit,quantity:"100"},{unit:incidental,quantity:"7"}]);counter.txHash="de".repeat(32);
 return{counter,escrow:source("cnft-v3-exchanger",c(0,[c(0,[b(owner)])]),"2000000",[{unit:policy+CNFT_ACTIVITY_NAME,quantity:"3"},{unit:incidental,quantity:"5"}])};
}
function alteredMint(tx:Transaction.Transaction,unit:string,quantity:bigint):Mint.Mint{
 const policies=new Map<string,Map<string,bigint>>();
 for(const [policy,names]of tx.body.mint?.map??[])policies.set(PolicyId.toHex(policy),new Map([...names].map(([name,q])=>[AssetName.toHex(name),q])));
 const policy=unit.slice(0,56),names=policies.get(policy)??new Map<string,bigint>();
 if(quantity===0n)names.delete(unit.slice(56));else names.set(unit.slice(56),quantity);
 if(names.size)policies.set(policy,names);else policies.delete(policy);
 return Mint.fromCBORHex(CBOR.toCBORHex(new Map([...policies].map(([policy,names])=>[b(policy),new Map([...names].map(([name,q])=>[b(name),q]))]))));
}
function mutatedBody(result:Awaited<ReturnType<typeof build>>,patch:Partial<TransactionBody.TransactionBody>){
 const changed=withDatumWitnesses(new Transaction.Transaction({...result.tx,body:new TransactionBody.TransactionBody({...result.tx.body,...patch})}),result.settlement.datums,parameters());
 return{cbor:serializeDatumTransaction(changed),hash:TransactionHash.toHex(TransactionBody.toHash(changed.body))};
}
async function build(profile:CnftProfile,row:PublicUTxO,action:"buy"|"unlist"|"accept-offer"|"cancel-offer",counter?:PublicUTxO,selectedReceives?:Array<{unit:string;quantity:string}>){
 vi.useFakeTimers({toFake:["Date"]});vi.setSystemTime(new Date("2026-10-21T00:00:00Z"));const decoded=decodeCnftOrder(asSource(row,profile)),cancelling=action==="unlist"||action==="cancel-offer",actor=cancelling?addressFromPaymentStake(decoded.owner,"77".repeat(28),"mainnet"):buyer;
 const slot=Time.unixTimeToSlot(BigInt(Date.now()),mainnet.slotConfig), rows:PublicUTxO[]=[row,...(counter?[counter]:[]),{txHash:"ab".repeat(32),index:0,address:actor,lovelace:"1000000000",assets:[]},{txHash:"bb".repeat(32),index:0,address:actor,lovelace:"50000000",assets:[]},{txHash:"dd".repeat(32),index:0,address:actor,lovelace:"9000000000",assets:[],datumType:"hash",datumHash:"ff".repeat(32)}];
 if(action==="accept-offer")rows.push({txHash:"ee".repeat(32),index:0,address:actor,lovelace:"5000000",assets:[{unit:nft,quantity:"1"},{unit:incidental,quantity:"7"}]});
 const common={id:"cnft-proof",chain:"cardano" as const,venue:"cnftio" as const,marketProfile:profile,marketAddress:row.address,utxo:{txHash:row.txHash,index:row.index}};
 const listing:Listing={...common,...(decoded.recoveryOnly?{recoveryOnly:true}:{}),...(decoded.priceAssets?.length?{priceAssets:decoded.priceAssets}:{}),...(decoded.price===0n&&decoded.priceAssets?.length===1?{nativePrice:{policyId:decoded.priceAssets[0]!.unit.slice(0,56),assetName:decoded.priceAssets[0]!.unit.slice(56),quantity:decoded.priceAssets[0]!.quantity,anyToken:false}}:{}),marketOwnerKey:decoded.owner,seller:addressFromPaymentStake(decoded.owner,null,"mainnet"),priceLovelace:decoded.price.toString(),name:"CNFT proof",image:"",asset:{unit:decoded.unit,policyId:decoded.unit.slice(0,56),assetName:decoded.unit.slice(56),quantity:row.assets.find(a=>a.unit===decoded.unit)?.quantity??"1"},collectionPolicyId:decoded.unit.slice(0,56)};
 const offer:Offer={...common,...(decoded.recoveryOnly?{recoveryOnly:true}:{}),...(decoded.priceAssets?.length?{amountAssets:decoded.priceAssets}:{}),offeror:addressFromPaymentStake(decoded.owner,null,"mainnet"),policyId:decoded.unit.slice(0,56),assetName:decoded.unit.slice(56),kind:"asset",amountLovelace:decoded.price.toString()};
 if(action==="buy"&&decoded.priceAssets?.length)for(const[i,p]of splitMarketOrderPayment({payoutIndex:0,address:actor,value:{lovelace:"0",assets:decoded.priceAssets}}).entries())rows.push({txHash:"e5".repeat(32),index:i,address:actor,lovelace:"5000000",assets:p.value.assets??[]});
 const receipt=action==="buy"?legacyFeeReceipt(auth,row):undefined,settlement=planCnftSettlement({source:asSource(row,profile),actorAddress:actor,action,protocol:parameters(),selectedUnit:decoded.unit,selectedReceives,validFromMs:BigInt(Date.now()),validToMs:BigInt(Date.now()+300000),receipt,counter:counter?asSource(counter,"cnft-v3-exchanger"):undefined});
 if(selectedReceives!==undefined&&settlement.cnft.externalFunding.assets.length)for(const[i,p]of splitMarketOrderPayment({payoutIndex:0,address:actor,value:{lovelace:"0",assets:settlement.cnft.externalFunding.assets}}).entries())rows.push({txHash:"e6".repeat(32),index:i,address:actor,lovelace:"5000000",assets:p.value.assets??[]});
 const wallet={changeAddress:actor,addresses:[actor]},validateOnly=selectedReceives!==undefined||cancelling&&decoded.owner!==owner;
 const fixture=(intent:TxIntent,built?:{cbor:string;hash:string})=>({release,request:{cbor:built?.cbor??"",bodyHash:built?.hash??"",intent,wallet},rows,protocol,tip:Number(slot),loyalty:action==="buy",...(validateOnly?{validateOnly:true}:{seeds:[Buffer.from(cancelling?ownerSeed:buyerSeed,"hex").toString("base64") ]})});
 const draft:TxIntent={kind:action,chain:"cardano",venue:"cnftio",aggroService:action==="buy",description:"Exact CNFT browser proof",notes:[],payouts:action==="buy"?[{address:release.serviceAddress,lovelace:"5000000",label:"Aggro service fee",side:"debit"}]:[],build:action==="buy"||action==="unlist"?{action,listings:[listing],...(action==="buy"&&selectedReceives!==undefined?{selectedReceives}:{})}:action==="accept-offer"?{action,offer,assetUnit:decoded.unit,...(selectedReceives!==undefined?{selectedReceives}:{})}:{action,offer}};
 const prepared=marker<TxIntent>(await privateHarness.run(fixture(draft),"TestBrowserForeignPreparedFixture"),"PREPARED_INTENT:");
 // Unlist's generic Ask row is metadata added outside protocol presentation.
 expect(prepared.payouts.filter(p=>p.label!=="Aggro service fee"&&p.label!=="Ask")).toEqual(cnftPresentation(settlement,asSource(row,profile),action,actor));
 if(action==="unlist")expect(prepared.payouts.filter(p=>p.label==="Ask")).toEqual([{address:"",lovelace:decoded.price.toString(),label:"Ask",side:"info"}]);
 let intent=prepared;
 if(action==="buy"){const quote:FeeQuote={id:"cnft-display",programId:"browser-program",network:"mainnet",releaseId:release.id,changeAddress:actor,action,assetCount:1,confirmedCount:0,tier:0,serviceLovelace:"5000000",feeAuthorizationKeyHash:auth,expiresAt:new Date(Date.now()+300000).toISOString(),expiresAtSlot:(slot+300n).toString(),identityVerified:false};intent=applyFeeQuote(intent,quote);}
 const evaluations:string[]=[];const api={protocol:async()=>protocol,chainContext:async()=>({network:"mainnet",unixTimeMs:Date.now().toString(),slot:slot.toString(),blockSlot:slot.toString()}),utxos:async({body}:{body:{refs?:Array<{txHash:string;index:number}>;address?:string;addresses?:string[];unit?:string}})=>rows.filter(r=>body.refs?body.refs.some(ref=>r.txHash===ref.txHash&&r.index===ref.index):body.unit?r.assets.some(a=>a.unit===body.unit):body.address?r.address===body.address:body.addresses?body.addresses.includes(r.address):true),datum:async({path}:{path:{hash:string}})=>{const found=rows.find(r=>r.datumHash===path.hash);if(!found?.datum)throw new Error("datum absent");return{cbor:found.datum};},script:async({path}:{path:{hash:string}})=>{const p=Object.values(programs.programs).find(p=>p.hash===path.hash);if(!p)throw new Error("unknown program");return{language:"PlutusV1",cbor:p.cbor};},evaluate:async({body}:{body:{cbor:string}})=>{evaluations.push(body.cbor);return harness.evaluate({cbor:body.cbor,rows});}};
 const client=makePublicChainClient(api as unknown as PublicAPI,"mainnet");const built=await buildUnsignedTx({intent,wallet,client,network:"mainnet"}),tx=decodeDatumTransaction(built.cbor);
 expect(evaluations.length).toBeGreaterThanOrEqual(2);expect(await harness.evaluate({cbor:built.cbor,rows})).toHaveLength(profile==="cnft-v3-direct"&&action!=="unlist"&&action!=="cancel-offer"?2:profile==="cnft-v3-exchanger"?3:profile==="cnft-v3-escrow"?2:1);
 expect(tx.body.requiredSigners?.map(k=>KeyHash.toHex(k))).toEqual([paymentKeyHashHex(actor)]);expect(tx.body.referenceInputs?.length??0).toBe(0);expect(tx.body.inputs.some(r=>TransactionHash.toHex(r.transactionId)==="dd".repeat(32))).toBe(false);expect(datumWitnessPreimages(built.cbor)).toContain(row.datum!);
 let privateOutput:string|undefined;
 if(action!=="buy"||hasDB){privateOutput=await privateHarness.run(fixture(intent,built),"TestBrowserProducedTransactionFixture");expect(privateOutput).toContain("PASS");if(action==="buy"&&!validateOnly)expect(privateOutput).toContain("LEGACY_AUTHORIZATION:");if(validateOnly)expect(privateOutput).toContain("PRIVATE_VALIDATION:");}
 return{tx,built,rows,client,intent,prepared,settlement,actor,receipt,wallet,row,profile,fixture,privateOutput};
}
describe("CNFT private preparation and final browser body with immutable validator/mint execution",()=>{
 it.each([false,true])("buys v1 with exact ordered payouts and source-ADA Boolean %s",async flag=>{const out=await build("cnft-v1",source("cnft-v1",c(0,[b(owner),100_000_001n,c(flag?1:0)])),"buy");expect(Assets.lovelaceOf(out.tx.body.outputs[0]!.assets)).toBe(97_500_001n+(flag?2_000_000n:0n));},180_000);
 it("buys v2 with post-fee royalty rounding and exact output prefix",async()=>{await build("cnft-v2",source("cnft-v2",c(0,[b(owner),b("33".repeat(28)),c(0,[100_000_001n,75n]),c(1)])),"buy");},180_000);
 it.each(["cnft-v1","cnft-v2"] as const)("recovers %s full source with ordinary consumed owner input",async profile=>{const d=profile==="cnft-v1"?c(0,[b(owner),100_000_000n,c(0)]):c(0,[b(owner),b("33".repeat(28)),c(0,[100_000_000n,0n]),c(1)]);const out=await build(profile,source(profile,d,"3000000",[{unit:nft,quantity:"1"},{unit:incidental,quantity:"3"}]),"unlist");if(out.intent.build?.action!=="unlist")throw new Error("expected cancellation");const proof=deriveStagedRecoveryProof({cbor:out.built.cbor,hash:out.built.hash,listing:out.intent.build.listings[0]!,wallet:out.wallet,network:"mainnet"});expect(proof.address).toBe(out.actor);expect(proof.assets).toHaveLength(2);},180_000);
 it("buys DirectSale with exact990 mint and two authenticated hash escrows",async()=>{const out=await build("cnft-v3-direct",source("cnft-v3-direct",direct(),"3000000",[{unit:nft,quantity:"1"},{unit:incidental,quantity:"3"}]),"buy");expect(datumWitnessPreimages(out.built.cbor)).toHaveLength(3);},180_000);
 it("fills existing DirectSale offer service-free with full incidental Value",async()=>{await build("cnft-v3-direct",source("cnft-v3-direct",direct(true),"100000000",[{unit:incidental,quantity:"3"}]),"accept-offer");},180_000);
 it.each([false,true])("buys DirectSale with exact native/mixed consideration %s",async mixed=>{const wanted=[{unit:incidental,quantity:"100"},...(mixed?[{unit:"77".repeat(28)+"42",quantity:"250"}]:[])];const d=c(0,[b(owner),[c(0,[b(owner),cnftValueData(v(mixed?10_000_000n:0n,wanted))])],c(1),b(CNFT_ACTIVITY_NAME),b(CNFT_ACTIVITY_POLICY),b("434e4654"),b(boost),b("44".repeat(28))]);const out=await build("cnft-v3-direct",source("cnft-v3-direct",d),"buy");expect(out.tx.body.inputs.some(r=>TransactionHash.toHex(r.transactionId)==="e5".repeat(32))).toBe(true);},180_000);
 it.each(["cnft-v1","cnft-v2","cnft-v3-direct"] as const)("recovers broad %s baskets without advertising a zero-price buy",async profile=>{const d=profile==="cnft-v1"?c(0,[b(owner),100_000_000n,c(0)]):profile==="cnft-v2"?c(0,[b(owner),b("33".repeat(28)),c(0,[100_000_000n,0n]),c(1)]):direct();const out=await build(profile,source(profile,d,"3000000",[{unit:nft,quantity:"1"},{unit:"bb".repeat(28)+"42",quantity:"1"},{unit:incidental,quantity:"7"}]),"unlist");expect(out.intent.build?.action==="unlist"&&out.intent.build.listings[0]!.priceLovelace).not.toBe("0");},180_000);
 it("recovers DirectSale525 pair without admitting incompatible Activity mint",async()=>{const out=await build("cnft-v3-direct",source("cnft-v3-direct",direct(false,CNFT_INCOMPATIBLE_ACTIVITY_POLICY)),"unlist");expect(out.tx.body.mint).toBeUndefined();},180_000);
 it("cancels DirectSale service-free without Activity mint",async()=>{const out=await build("cnft-v3-direct",source("cnft-v3-direct",direct()),"unlist");expect(out.tx.body.mint).toBeUndefined();},180_000);
 it("cancels Escrow and burns exactly its authenticated BidMinter witness",async()=>{await build("cnft-v3-escrow",escrowSource(),"cancel-offer");},180_000);
 it.each([CNFT_ACTIVITY_POLICY,CNFT_INCOMPATIBLE_ACTIVITY_POLICY])("redeems Exchanger escrow under independently allowed burn policy %s",async policy=>{const{counter,escrow}=exchangerSources(policy);await build("cnft-v3-exchanger",escrow,"cancel-offer",counter);},180_000);
 it("preserves and recovers the original compatible990 mainnet basket preimage",async()=>{const row:PublicUTxO={...compatibleMainnet.source,datumType:"hash",datum:compatibleMainnet.datumCbor};const out=await build("cnft-v3-direct",row,"unlist");expect(compatibleMainnet.provenance.validContract).toBe(true);expect(datumWitnessPreimages(out.built.cbor)).toEqual([compatibleMainnet.datumCbor]);expect(out.intent.build?.action==="unlist"&&out.intent.build.listings[0]!.priceLovelace).not.toBe("0");},180_000);
 it.each(["cnft-v1","cnft-v2","cnft-v3-direct"] as const)("buys explicit raw %s basket and refunds every unselected unit",async profile=>{const d=profile==="cnft-v1"?c(0,[b(owner),100_000_000n,c(1)]):profile==="cnft-v2"?c(0,[b(owner),b("33".repeat(28)),c(0,[100_000_000n,25n]),c(1)]):direct();const extra="ab".repeat(28),selected=[{unit:nft,quantity:"1"},{unit:extra,quantity:"5"}];const out=await build(profile,source(profile,d,"3000000",[{unit:nft,quantity:"2"},{unit:extra,quantity:"9"},{unit:incidental,quantity:"7"}]),"buy",undefined,selected);const delivery=out.settlement.nftOutput!;expect(Assets.getByUnit(delivery.assets,nft)).toBe(1n);expect(Assets.getByUnit(delivery.assets,extra)).toBe(5n);expect(out.tx.body.outputs.some(o=>Assets.getByUnit(o.assets,extra)===4n&&paymentKeyHashHex(Address.toBech32(o.address))===owner)).toBe(true);if(hasDB)expect(out.privateOutput).toContain("PRIVATE_VALIDATION:");},180_000);
 it("fills an existing multi-target DirectSale offer with explicit source proceeds and complete wallet funding",async()=>{const extra="bc".repeat(28)+"42",d=c(0,[b(owner),[c(0,[b(owner),cnftValueData(v(0n,[{unit:nft,quantity:"2"},{unit:extra,quantity:"4"}]))]),c(0,[b("44".repeat(28)),cnftValueData(v(2_000_000n,[{unit:extra,quantity:"3"}]))])],c(1),b(CNFT_ACTIVITY_NAME),b(CNFT_ACTIVITY_POLICY),b("434e4654"),b(boost),b("44".repeat(28))]);const out=await build("cnft-v3-direct",source("cnft-v3-direct",d,"100000000",[{unit:incidental,quantity:"7"}]),"accept-offer",undefined,[{unit:incidental,quantity:"2"}]);expect(out.privateOutput).toContain("PRIVATE_VALIDATION:");expect(out.intent.payouts.find(p=>p.label==="Seller"&&p.side==="credit")?.assets).toEqual([{unit:incidental,quantity:"2"}]);expect(out.tx.body.outputs.some(o=>Assets.getByUnit(o.assets,incidental)===5n&&paymentKeyHashHex(Address.toBech32(o.address))===owner)).toBe(true);const changed={...out.intent,build:out.intent.build?.action==="accept-offer"?{...out.intent.build,selectedReceives:[{unit:incidental,quantity:"3"}]}:out.intent.build};await expect(privateHarness.run(out.fixture(changed,out.built),"TestBrowserProducedTransactionFixture")).rejects.toThrow();},180_000);
 it("fills ADA-only multi-target proceeds and preserves an explicit empty receive selection through Prepare",async()=>{const extra="bc".repeat(28)+"42",d=c(0,[b(owner),[c(0,[b(owner),cnftValueData(v(0n,[{unit:nft,quantity:"2"},{unit:extra,quantity:"4"}]))]),c(0,[b("44".repeat(28)),cnftValueData(v(2_000_000n))])],c(1),b(CNFT_ACTIVITY_NAME),b(CNFT_ACTIVITY_POLICY),b("434e4654"),b(boost),b("44".repeat(28))]);const out=await build("cnft-v3-direct",source("cnft-v3-direct",d,"100000000",[]),"accept-offer",undefined,[]);expect(out.intent.build?.action==="accept-offer"&&out.intent.build.selectedReceives).toEqual([]);expect(out.privateOutput).toContain("PRIVATE_VALIDATION:");},180_000);
 it("retains an ancillary receipt in source/refunds while excluding selectable membership",async()=>{const receipt=legacyFeeReceipt(auth,{txHash:"ef".repeat(32),index:1}),out=await build("cnft-v3-direct",source("cnft-v3-direct",direct(),"3000000",[{unit:nft,quantity:"1"},{unit:receipt.unit,quantity:"1"}]),"buy",undefined,[{unit:nft,quantity:"1"}]);if(out.intent.build?.action!=="buy")throw new Error();const m=out.intent.build.listings[0]!.marketOrder!;expect(m.source.value.assets).toContainEqual({unit:receipt.unit,quantity:"1"});expect(m.offered).toEqual([{unit:nft,quantity:"1"}]);expect(out.tx.body.outputs.some(o=>Assets.getByUnit(o.assets,receipt.unit)===1n&&paymentKeyHashHex(Address.toBech32(o.address))===owner)).toBe(true);if(hasDB)expect(out.privateOutput).toContain("PRIVATE_VALIDATION:");},180000);
 it("buys an explicitly selected source whose requested token unit overlaps",async()=>{const d=c(0,[b(owner),[c(0,[b(owner),cnftValueData(v(0n,[{unit:nft,quantity:"1"}]))])],c(1),b(CNFT_ACTIVITY_NAME),b(CNFT_ACTIVITY_POLICY),b("434e4654"),b(boost),b("44".repeat(28))]),out=await build("cnft-v3-direct",source("cnft-v3-direct",d,"3000000",[{unit:nft,quantity:"2"}]),"buy",undefined,[{unit:nft,quantity:"1"}]);expect(out.tx.body.outputs.some(o=>Assets.getByUnit(o.assets,nft)===2n&&paymentKeyHashHex(Address.toBech32(o.address))===owner)).toBe(true);if(hasDB)expect(out.privateOutput).toContain("PRIVATE_VALIDATION:");},180000);
 it("splits aggregate requested native consideration into bounded actual-program outputs",async()=>{const max=0xffffffffffffffffn,payment="77".repeat(28)+"41",d=c(0,[b(owner),[c(0,[b(owner),cnftValueData(v(0n,[{unit:payment,quantity:max.toString()}]))]),c(0,[b(owner),cnftValueData(v(0n,[{unit:payment,quantity:max.toString()}]))])],c(1),b(CNFT_ACTIVITY_NAME),b(CNFT_ACTIVITY_POLICY),b("434e4654"),b(boost),b("44".repeat(28))]);const out=await build("cnft-v3-direct",source("cnft-v3-direct",d),"buy",undefined,[{unit:nft,quantity:"1"}]);const paid=out.tx.body.outputs.filter(o=>Assets.getByUnit(o.assets,payment)>0n);expect(paid).toHaveLength(2);expect(paid.map(o=>Assets.getByUnit(o.assets,payment))).toEqual([max,max]);expect(out.intent.build?.action==="buy"&&out.intent.build.listings[0]?.marketOrder?.obligations).toHaveLength(2);if(hasDB)expect(out.privateOutput).toContain("PRIVATE_VALIDATION:");},180000);
 it("rejects mutations of the prepared raw source, fixed obligations and selected partition in browser and private validation",async()=>{
  const result=await build("cnft-v3-direct",source("cnft-v3-direct",direct(),"3000000",[{unit:nft,quantity:"2"},{unit:incidental,quantity:"3"}]),"buy",undefined,[{unit:nft,quantity:"1"}]);
  if(result.intent.build?.action!=="buy")throw new Error("Expected raw CNFT buy.");
  const mutations:Array<(m:NonNullable<Listing["marketOrder"]>)=>void>=[
   m=>{const a=m.source.value.assets![0]!;a.quantity=(BigInt(a.quantity)+1n).toString();},
   m=>{m.source.datumHash="ff".repeat(32);},
   m=>{m.obligations[0]!.address=buyer;},
   m=>{m.offered[0]!.quantity="2";},
   m=>{m.sourceAllocations!.find(a=>a.role==="maker")!.role="taker";},
   m=>{m.refundAddress=buyer;},
  ];
  for(const mutate of mutations){
   const changed=structuredClone(result.intent);
   if(changed.build?.action!=="buy")throw new Error("Expected raw CNFT buy.");
   mutate(changed.build.listings[0]!.marketOrder!);
   await expect(buildUnsignedTx({intent:changed,wallet:result.wallet,client:result.client,network:"mainnet"})).rejects.toThrow(/CNFT|manifest|source|offered|partition/i);
   if(hasDB)await expect(privateHarness.run(result.fixture(changed,result.built),"TestBrowserProducedTransactionFixture")).rejects.toThrow(/CNFT|manifest|source|allocation/i);
  }
 },180000);
 it("rejects altered final actor, validity, native mint/program, preimages, recipients, residuals and source Value",async()=>{
  const result=await build("cnft-v3-direct",source("cnft-v3-direct",direct()),"buy"),original=result.tx;
  const sourceUTxO=(await result.client.getUtxosByOutRef([new TransactionInput.TransactionInput({transactionId:TransactionHash.fromHex(result.row.txHash),index:BigInt(result.row.index)})]))[0]!;
  const program=Object.values(programs.programs).find(p=>p.hash===CNFT_HASHES["cnft-v3-direct"])!;
  const service={address:release.serviceAddress,assets:Assets.fromLovelace(5_000_000n),label:"Aggro service fee",hashDatum:authenticateDatum(Data.toCBORHex(new Data.Constr({index:2n,fields:[]})),DatumHash.toHex(Data.toDatumHash(new Data.Constr({index:2n,fields:[]}))))};
  const operation:CnftOperation={sources:[{utxo:sourceUTxO,source:asSource(result.row,result.profile),script:new PlutusV1.PlutusV1({bytes:b(program.cbor)})}],settlement:result.settlement,actorAddress:result.actor,outputs:[...result.settlement.outputs,result.settlement.nftOutput!,service],receipt:result.receipt,validity:{from:BigInt(Date.now()),until:BigInt(Date.now()+300000)}};
  await assertFinalCnftOperation(result.client,original,result.wallet,operation);
  const body=(patch:Partial<TransactionBody.TransactionBody>)=>new Transaction.Transaction({...original,body:new TransactionBody.TransactionBody({...original.body,...patch})});
  const first=original.body.outputs[0]!,changeIndex=operation.outputs.length;
  const mutations=[body({requiredSigners:[...(original.body.requiredSigners??[]),KeyHash.fromHex(auth)]}),body({ttl:original.body.ttl!+1n}),body({mint:undefined}),body({outputs:original.body.outputs.map((o,i)=>i===0?new TxOut.TransactionOutput({...first,address:Address.fromBech32(buyer)}):o)}),body({outputs:original.body.outputs.map((o,i)=>i===0?new TxOut.TransactionOutput({...first,assets:Assets.merge(first.assets,Assets.fromLovelace(1n))}):o)}),body({outputs:original.body.outputs.map((o,i)=>i===changeIndex?new TxOut.TransactionOutput({...o,address:Address.fromBech32(addressFromPaymentStake(owner,null,"mainnet"))}):o)}),new Transaction.Transaction({...original,witnessSet:new TransactionWitnessSet.TransactionWitnessSet({...original.witnessSet,plutusData:[]})}),new Transaction.Transaction({...original,witnessSet:new TransactionWitnessSet.TransactionWitnessSet({...original.witnessSet,plutusV1Scripts:[...(original.witnessSet.plutusV1Scripts??[]),new PlutusV1.PlutusV1({bytes:b("4100")})]})})];
  for(const changed of mutations)await expect(assertFinalCnftOperation(result.client,changed,result.wallet,operation)).rejects.toThrow(/CNFT/);
  const live={...result.client,getUtxosByOutRef:async(refs:readonly TransactionInput.TransactionInput[]) => (await result.client.getUtxosByOutRef(refs)).map(u=>TransactionHash.toHex(u.transactionId)===result.row.txHash?new UTxO.UTxO({...u,assets:Assets.merge(u.assets,Assets.fromLovelace(1n))}):u)};
  await expect(assertFinalCnftOperation(live,original,result.wallet,operation)).rejects.toThrow(/source Value/);
 },180_000);

 it.skipIf(!hasDB)("privately authorizes Activity mint plus the source-bound receipt and rejects altered actor, mint, recipient, source and review terms",async()=>{
  const result=await build("cnft-v3-direct",source("cnft-v3-direct",direct(),"3000000",[{unit:nft,quantity:"1"},{unit:incidental,quantity:"3"}]),"buy");
  const receipt=result.receipt;if(!receipt)throw new Error("Expected private receipt.");
  const activity=result.settlement.cnft.mint[0]!;
  expect(Mint.getByHex(result.tx.body.mint!,activity.policy,activity.name)).toBe(activity.quantity);
  expect(Mint.getByHex(result.tx.body.mint!,receipt.policy,receipt.unit.slice(56))).toBe(1n);
  expect(result.privateOutput).toContain("LEGACY_AUTHORIZATION:");
  const delivery=result.tx.body.outputs.findIndex(o=>Assets.getByUnit(o.assets,receipt.unit)===1n);
  expect(delivery).toBeGreaterThanOrEqual(0);expect(Assets.getByUnit(result.tx.body.outputs[delivery]!.assets,nft)).toBe(1n);
  const bodies:Partial<TransactionBody.TransactionBody>[]=[
   {requiredSigners:[KeyHash.fromHex(owner)]},
   {requiredSigners:[KeyHash.fromHex(buyerKey),KeyHash.fromHex(auth)]},
   {mint:alteredMint(result.tx,activity.policy+activity.name,activity.quantity+1n)},
   {mint:alteredMint(result.tx,receipt.unit,2n)},
   {mint:undefined},
   {mint:alteredMint(result.tx,"99".repeat(28)+"01",1n)},
   {outputs:result.tx.body.outputs.map((o,i)=>i===delivery?new TxOut.TransactionOutput({...o,address:Address.fromBech32(addressFromPaymentStake(owner,null,"mainnet"))}):o)},
   {outputs:result.tx.body.outputs.map(o=>Assets.getByUnit(o.assets,incidental)===3n?new TxOut.TransactionOutput({...o,assets:Assets.merge(o.assets,Assets.fromHexStrings(incidental.slice(0,56),incidental.slice(56),-1n,0n))}):o)},
  ];
  for(const body of bodies)await expect(privateHarness.run(result.fixture(result.intent,mutatedBody(result,body)),"TestBrowserProducedTransactionFixture")).rejects.toThrow(/CNFT|legacy|mint|foreign settlement|required operation signer/i);
  const originalFixture=result.fixture(result.intent,result.built);
  // Complete-source review rejects changed escrow before payout matching.
  await expect(privateHarness.run({...originalFixture,rows:result.rows.map(r=>r.txHash===result.row.txHash?{...r,lovelace:(BigInt(r.lovelace)+1n).toString()}:r)},"TestBrowserProducedTransactionFixture")).rejects.toThrow("CNFT complete source, obligations or selected allocation changed");
  const changedReview={...result.intent,payouts:result.intent.payouts.map(p=>p.label==="Seller"?{...p,lovelace:(BigInt(p.lovelace)+1n).toString()}:p)};
  await expect(privateHarness.run(result.fixture(changedReview,result.built),"TestBrowserProducedTransactionFixture")).rejects.toThrow(/confirmation/i);
  const missingDisclosure={...result.intent,payouts:result.intent.payouts.map(p=>p.assets?.some(a=>a.unit===incidental)?{...p,assets:p.assets.filter(a=>a.unit!==incidental)}:p)};
  await expect(privateHarness.run(result.fixture(missingDisclosure,result.built),"TestBrowserProducedTransactionFixture")).rejects.toThrow(/confirmation/i);
 },180_000);

 it.each(["bid",CNFT_ACTIVITY_POLICY,CNFT_INCOMPATIBLE_ACTIVITY_POLICY])("privately rejects non-source-derived burn and refund changes for %s",async policy=>{
  const exchange=policy==="bid"?undefined:exchangerSources(policy);
  const result=exchange?await build("cnft-v3-exchanger",exchange.escrow,"cancel-offer",exchange.counter):await build("cnft-v3-escrow",escrowSource(),"cancel-offer");
  const mint=result.settlement.cnft.mint[0]!;
  expect(mint.quantity).toBeLessThan(0n);expect(result.privateOutput).toContain("PASS");
  for(const quantity of [0n,mint.quantity-1n])await expect(privateHarness.run(result.fixture(result.intent,mutatedBody(result,{mint:quantity===0n?undefined:alteredMint(result.tx,mint.policy+mint.name,quantity)})),"TestBrowserProducedTransactionFixture")).rejects.toThrow(/mint/i);
  await expect(privateHarness.run(result.fixture(result.intent,mutatedBody(result,{requiredSigners:[KeyHash.fromHex(buyerKey)]})),"TestBrowserProducedTransactionFixture")).rejects.toThrow(/actor signer|required operation signer/i);
  const refund=result.tx.body.outputs.findIndex(o=>!o.datumOption&&Assets.getByUnit(o.assets,incidental)>0n);expect(refund).toBeGreaterThanOrEqual(0);
  const outputs=result.tx.body.outputs.map((o,i)=>i===refund?new TxOut.TransactionOutput({...o,assets:Assets.merge(o.assets,Assets.fromHexStrings(incidental.slice(0,56),incidental.slice(56),-1n,0n))}):o);
  await expect(privateHarness.run(result.fixture(result.intent,mutatedBody(result,{outputs})),"TestBrowserProducedTransactionFixture")).rejects.toThrow(/foreign settlement/i);
  if(exchange){
   const inputs=result.tx.body.inputs.filter(r=>TransactionHash.toHex(r.transactionId)!==exchange.counter.txHash);
   await expect(privateHarness.run(result.fixture(result.intent,mutatedBody(result,{inputs})),"TestBrowserProducedTransactionFixture")).rejects.toThrow(/counter.*consumed/i);
   const originalFixture=result.fixture(result.intent,result.built);
   await expect(privateHarness.run({...originalFixture,rows:result.rows.map(r=>r.txHash===exchange.counter.txHash?{...r,assets:r.assets.map(a=>a.unit===CNFT_EXCHANGER_CONFIG.rewardUnit?{...a,quantity:(BigInt(a.quantity)+1n).toString()}:a)}:r)},"TestBrowserProducedTransactionFixture")).rejects.toThrow(/foreign (offer )?settlement|terms/i);
  }
 },180_000);

 it("privately rejects owner recovery without an ordinary consumed owner input or its original source preimage",async()=>{
  const result=await build("cnft-v2",source("cnft-v2",c(0,[b(owner),b("33".repeat(28)),c(0,[100_000_000n,0n]),c(1)]),"3000000",[{unit:nft,quantity:"1"},{unit:incidental,quantity:"3"}]),"unlist");
  const inputs=result.tx.body.inputs.filter(r=>TransactionHash.toHex(r.transactionId)===result.row.txHash);
  await expect(privateHarness.run(result.fixture(result.intent,mutatedBody(result,{inputs})),"TestBrowserProducedTransactionFixture")).rejects.toThrow(/ordinary owner input/i);
  const originalFixture=result.fixture(result.intent,result.built);
  await expect(privateHarness.run({...originalFixture,rows:result.rows.map(r=>r.txHash===result.row.txHash?{...r,datum:Data.toCBORHex(c(0,[]))}:r)},"TestBrowserProducedTransactionFixture")).rejects.toThrow(/datum|preimage/i);
 },180_000);

});

async function buildEscrowBatch(count:number){
 vi.useFakeTimers({toFake:["Date"]});vi.setSystemTime(new Date("2026-10-21T00:00:00Z"));
 const actor=addressFromPaymentStake(owner,"77".repeat(28),"mainnet"),slot=Time.unixTimeToSlot(BigInt(Date.now()),mainnet.slotConfig),sources=Array.from({length:count},(_,i)=>({...escrowSource(),index:i})),rows:PublicUTxO[]=[...sources,{txHash:"ab".repeat(32),index:0,address:actor,lovelace:"1000000000",assets:[]},{txHash:"bb".repeat(32),index:0,address:actor,lovelace:"50000000",assets:[]}];
 const offers:Offer[]=sources.map(row=>{const decoded=decodeCnftOrder(asSource(row,"cnft-v3-escrow"));return{id:"escrow-batch-"+row.index,utxo:{txHash:row.txHash,index:row.index},chain:"cardano",venue:"cnftio",marketProfile:"cnft-v3-escrow",marketAddress:row.address,offeror:addressFromPaymentStake(owner,null,"mainnet"),kind:"asset",policyId:decoded.unit.slice(0,56),assetName:decoded.unit.slice(56),amountLovelace:decoded.price.toString()}});
 const wallet={changeAddress:actor,addresses:[actor]},draft:TxIntent={kind:"cancel-offer",chain:"cardano",venue:"cnftio",aggroService:false,description:"Cancel selected existing escrows",notes:[],payouts:[],build:{action:"cancel-offer",offer:offers[0]!,offers}};
 const fixture=(intent:TxIntent,built?:{cbor:string;hash:string})=>({release,request:{cbor:built?.cbor??"",bodyHash:built?.hash??"",intent,wallet},rows,protocol,tip:Number(slot),validateOnly:true});
 const prepared=marker<TxIntent>(await privateHarness.run(fixture(draft),"TestBrowserForeignPreparedFixture"),"PREPARED_INTENT:");
 const api={protocol:async()=>protocol,chainContext:async()=>({network:"mainnet",unixTimeMs:Date.now().toString(),slot:slot.toString(),blockSlot:slot.toString()}),utxos:async({body}:{body:{refs?:Array<{txHash:string;index:number}>;address?:string;addresses?:string[]}})=>rows.filter(r=>body.refs?body.refs.some(ref=>r.txHash===ref.txHash&&r.index===ref.index):body.address?r.address===body.address:body.addresses?body.addresses.includes(r.address):true),datum:async({path}:{path:{hash:string}})=>({cbor:rows.find(r=>r.datumHash===path.hash)!.datum!}),script:async({path}:{path:{hash:string}})=>({language:"PlutusV1",cbor:Object.values(programs.programs).find(p=>p.hash===path.hash)!.cbor}),evaluate:async({body}:{body:{cbor:string}})=>harness.evaluate({cbor:body.cbor,rows})};
 const client=makePublicChainClient(api as unknown as PublicAPI,"mainnet"),built=await buildUnsignedTx({intent:prepared,wallet,client,network:"mainnet"}),tx=decodeDatumTransaction(built.cbor);
 expect(await harness.evaluate({cbor:built.cbor,rows})).toHaveLength(count+1);expect(tx.body.requiredSigners?.map(k=>KeyHash.toHex(k))).toEqual([owner]);expect(tx.body.outputs.filter(o=>Assets.getByUnit(o.assets,incidental)===3n)).toHaveLength(count);expect([...tx.body.mint!.map.values()].flatMap(m=>[...m.values()])).toEqual([-BigInt(count)]);
 expect(await privateHarness.run(fixture(prepared,built),"TestBrowserProducedTransactionFixture")).toContain("PRIVATE_VALIDATION:");
 return{tx,built,prepared,fixture,rows};
}
describe("bounded CNFT escrow batch cancellation",()=>{
 it.each([2,3])("cancels %i explicit existing sources with complete refunds and one aggregate burn",async count=>{await buildEscrowBatch(count);},180000);
 it("rejects batch refund, burn, source and review mutations at the independent private boundary",async()=>{
  const out=await buildEscrowBatch(2),datums=[authenticateDatum(out.rows[0]!.datum!,out.rows[0]!.datumHash!)];
  const refund=out.tx.body.outputs.findIndex(o=>Assets.getByUnit(o.assets,incidental)===3n),original=out.tx.body.outputs[refund]!;
  for(const patch of [{outputs:out.tx.body.outputs.map((o,i)=>i===refund?new TxOut.TransactionOutput({...original,address:Address.fromBech32(buyer)}):o)},{mint:alteredMint(out.tx,CNFT_BID_POLICY+CNFT_HASHES["cnft-v3-escrow"],-1n)}]){
   const tx=withDatumWitnesses(new Transaction.Transaction({...out.tx,body:new TransactionBody.TransactionBody({...out.tx.body,...patch})}),datums,parameters());
   await expect(privateHarness.run(out.fixture(out.prepared,{cbor:serializeDatumTransaction(tx),hash:TransactionHash.toHex(TransactionBody.toHash(tx.body))}),"TestBrowserProducedTransactionFixture")).rejects.toThrow();
  }
  const changed=structuredClone(out.prepared);if(changed.build?.action!=="cancel-offer"||!changed.build.offers)throw new Error("fixture");changed.build.offers[1]!.marketOrder!.source.value.lovelace="1";
  await expect(privateHarness.run(out.fixture(changed,out.built),"TestBrowserProducedTransactionFixture")).rejects.toThrow();
  changed.build.offers[1]!.utxo.index=99;await expect(privateHarness.run(out.fixture(changed,out.built),"TestBrowserProducedTransactionFixture")).rejects.toThrow();
 },180000);
});
