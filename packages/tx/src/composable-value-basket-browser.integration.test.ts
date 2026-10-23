// @vitest-environment node
import { Address, Assets, Data, DatumHash, InlineDatum, KeyHash, PrivateKey, ScriptHash, Time, Transaction, TransactionBody, TransactionHash, TxOut, mainnet } from "@evolution-sdk/evolution";
import type { ContractRelease, PublicUTxO } from "@aggro/api";
import type { Listing, TxIntent } from "@aggro/types";
import { afterAll, beforeAll, describe, expect, it } from "vitest";
import jpgDeployment from "../test-fixtures/jpg-deployments.json";
import wayupDeployment from "../test-fixtures/wayup-deployment.json";
import protocol from "../test-fixtures/mainnet-protocol-2026-10-14.json";
import { createForeignGoHarness } from "../test-fixtures/foreign-browser-harness.ts";
import { approvedReleases } from "./approved-release.ts";
import { buildUnsignedTx } from "./build-tx.ts";
import { askDatum, registryDatum } from "./plutus-data.ts";
import { compileRelease } from "./release-cli.ts";
import { addressFromPaymentStake, scriptAddressFromHash } from "./scripts.ts";
import { plutusAddress, JPG_V3_HASH } from "./jpg-market.ts";
import { WAYUP_HASH } from "./wayup-market.ts";
import { hexToBytes } from "./hex.ts";
import { aggroServiceFee, applyFeeQuote, type FeeQuote } from "./fees.ts";
import { authenticateDatum, datumWitnessPreimages, decodeDatumTransaction, serializeDatumTransaction, transactionRedeemers, withDatumWitnesses } from "./datum-witness.ts";
import { jpgValueSourceFromUtxo } from "./jpg-value-ask.ts";
import { planJpgV3Basket } from "./jpg-v3-basket.ts";
import { planVenueValue } from "./venue-value.ts";
import { decodeUTxO, makePublicChainClient, type PublicAPI } from "./public-provider.ts";
import { databaseBackedIntegrationEnabled } from "./integration-prerequisites.ts";

type Profile="aggro"|"jpg-v3-ask"|"wayup-ask";
const key=KeyHash.toHex(KeyHash.fromPrivateKey(PrivateKey.fromHex("11".repeat(32)))),stake=KeyHash.toHex(KeyHash.fromPrivateKey(PrivateKey.fromHex("22".repeat(32)))),wallet=addressFromPaymentStake(key,stake,"mainnet"),seller=addressFromPaymentStake("33".repeat(28),"44".repeat(28),"mainnet"),royalty=addressFromPaymentStake("55".repeat(28),null,"mainnet"),authority=KeyHash.toHex(KeyHash.fromPrivateKey(PrivateKey.fromHex("79".repeat(32))));
const c=(...fields:Data.Data[])=>new Data.Constr({index:0n,fields}),hasDB=databaseBackedIntegrationEnabled();
let release:ContractRelease,harness:ReturnType<typeof createForeignGoHarness>;const previous=approvedReleases.mainnet;
beforeAll(()=>{release=compileRelease("mainnet","01".repeat(32)+"#0","composed-full-value",authority);approvedReleases.mainnet=release;harness=createForeignGoHarness({});},60000);
afterAll(()=>{harness?.cleanup();approvedReleases.mainnet=previous;});
const marker=<T>(output:string,prefix:string):T=>{const line=output.split("\n").find(l=>l.startsWith(prefix));if(!line)throw new Error(output);return JSON.parse(line.slice(prefix.length)) as T;};
async function environment(profiles:Profile[],action:"buy"|"unlist"="buy",options:{inline?:boolean;overlap?:boolean;tiny?:boolean}={}){
 const rows:PublicUTxO[]=[{txHash:"aa".repeat(32),index:0,address:wallet,lovelace:"9000000000",assets:[]},{txHash:"bb".repeat(32),index:0,address:wallet,lovelace:"60000000",assets:[]}],listings:Listing[]=[],sources:PublicUTxO[]=[];
 const api={protocol:async()=>protocol,chainContext:async()=>{const slot=Time.unixTimeToSlot(BigInt(Date.now()),mainnet.slotConfig).toString();return{network:"mainnet",slot,blockSlot:slot,unixTimeMs:Date.now().toString()};},utxos:async({body}:{body:{refs?:Array<{txHash:string;index:number}>;addresses?:string[];address?:string;unit?:string}})=>rows.filter(r=>body.refs?body.refs.some(ref=>ref.txHash===r.txHash&&ref.index===r.index):body.addresses?body.addresses.includes(r.address):body.address?body.address===r.address:r.assets.some(a=>a.unit===body.unit)),datum:async({path}:{path:{hash:string}})=>{const row=rows.find(r=>r.datumHash===path.hash);if(!row)throw new Error("Unknown composed datum");return{cbor:row.datum!};},script:async({path}:{path:{hash:string}})=>({language:"PlutusV2" as const,cbor:path.hash===JPG_V3_HASH?jpgDeployment.profiles.find(p=>p.id==="jpg-v3-ask")!.cbor:path.hash===WAYUP_HASH?wayupDeployment.cbor:undefined}),evaluate:async({body}:{body:{cbor:string}})=>marker<Array<{tag:"spend";index:number;memory:string;cpu:string}>>(await harness.run({cbor:body.cbor,rows,protocol},"TestBrowserScriptEvaluationFixture"),"SCRIPT_EVALUATION:")};
 const client=makePublicChainClient(api as unknown as PublicAPI,"mainnet"),parameters=await client.getProtocolParameters();
 for(const[index,profile]of profiles.entries()){
  const policy=(options.overlap&&profile!=="aggro"?"70":(0x70+index).toString(16)).repeat(28),unit=policy+"01",owner=action==="buy"?"33".repeat(28):profile==="wayup-ask"?stake:key,payout=action==="buy"?seller:profile==="wayup-ask"?addressFromPaymentStake("77".repeat(28),stake,"mainnet"):wallet;
  const datum=profile==="aggro"?askDatum({sellerVkh:owner,stakeHex:action==="buy"?"44".repeat(28):stake,policyId:policy,assetName:"01",price:50000000n,maxRoyaltyBps:500n}):c([c(plutusAddress(royalty),options.tiny?1n:1000000n),c(plutusAddress(payout),options.tiny?2n:48000000n)],hexToBytes(owner));
  const raw=Data.toCBORHex(datum),hash=DatumHash.toHex(Data.toDatumHash(datum)),address=profile==="aggro"?release.scripts.ask!.address!:scriptAddressFromHash(ScriptHash.fromHex(profile==="jpg-v3-ask"?JPG_V3_HASH:WAYUP_HASH),"mainnet"),assets=profile==="aggro"?[{unit,quantity:"1"}]:[{unit,quantity:"7"},{unit:policy+"02",quantity:"1"},{unit:(0xc0+index).toString(16).repeat(28),quantity:"9007199254740993"},{unit:(0xd0+index).toString(16).repeat(28)+"42",quantity:"18446744073709551615"}];
  const source:PublicUTxO={txHash:"cc".repeat(32),index,address,lovelace:options.tiny&&profile!=="aggro"?"500000":"3000000",assets,datumType:profile==="aggro"||options.inline?"inline":"hash",datum:raw,...(profile!=="aggro"&&!options.inline?{datumHash:hash}:{})};rows.push(source);sources.push(source);
  const common={id:`source-${index}`,chain:"cardano" as const,venue:profile==="aggro"?"aggro" as const:profile==="jpg-v3-ask"?"jpg-v3" as const:"wayup" as const,utxo:{txHash:source.txHash,index},seller:payout,name:`Raw source ${index}`,image:"",asset:{unit,policyId:policy,assetName:"01",quantity:assets[0]!.quantity},collectionPolicyId:policy};
  if(profile==="aggro"){
   listings.push({...common,priceLovelace:"50000000"});
   if(action==="buy")rows.push({txHash:"dd".repeat(32),index,address:release.scripts.registry!.address!,lovelace:"3000000",assets:[{unit:release.scripts.registry!.hash+policy,quantity:"1"}],datumType:"inline",datum:Data.toCBORHex(registryDatum({policyId:policy,ownerVkh:"55".repeat(28),royaltyBps:500n,metadataHash:"99".repeat(32)}))});
  }else{
   const u=decodeUTxO(source),w=source.datumType==="hash"?authenticateDatum(raw,hash):undefined,rawSource=jpgValueSourceFromUtxo(u,w),plan=profile==="jpg-v3-ask"?planJpgV3Basket(rawSource,wallet,parameters,action):planVenueValue(rawSource,action,wallet,parameters);
   listings.push({...common,marketProfile:profile,marketAddress:address,marketOwnerKey:owner,priceLovelace:plan.price.toString(),marketTerms:plan.terms,marketOrder:plan.manifest});
  }
 }
 const charged=action==="buy"||profiles.includes("aggro"),intent:TxIntent={kind:action,chain:"cardano",venue:listings[0]!.venue,description:"Compose existing complete raw sources",aggroService:charged,payouts:charged?[{address:release.serviceAddress,lovelace:aggroServiceFee(profiles.length).toString(),label:"Aggro service fee",side:"debit"}]:[],notes:[],build:{action,listings}};
 return{profiles,action,rows,listings,sources,client,intent,charged};
}
type Environment=Awaited<ReturnType<typeof environment>>;
const fixture=(e:Environment,intent:TxIntent,built?:{cbor:string;hash:string})=>({release,protocol,rows:e.rows,tip:Number(Time.unixTimeToSlot(BigInt(Date.now()),mainnet.slotConfig)),request:{cbor:built?.cbor??"",bodyHash:built?.hash??"",intent,wallet:{changeAddress:wallet,addresses:[wallet]}},loyalty:e.charged,validateOnly:true});
async function build(e:Environment){
 const prepared=marker<TxIntent>(await harness.run(fixture(e,e.intent),"TestBrowserForeignPreparedFixture"),"PREPARED_INTENT:"),quote:FeeQuote|undefined=e.charged?{id:"composed-basket-display",programId:"browser-program",network:"mainnet",releaseId:release.id,changeAddress:wallet,action:e.action,assetCount:e.profiles.length,confirmedCount:0,tier:0,serviceLovelace:aggroServiceFee(e.profiles.length).toString(),feeAuthorizationKeyHash:authority,identityVerified:false,expiresAt:new Date(Date.now()+300000).toISOString(),expiresAtSlot:(Time.unixTimeToSlot(BigInt(Date.now()),mainnet.slotConfig)+300n).toString()}:undefined,intent=quote?applyFeeQuote(prepared,quote):prepared;
 const built=await buildUnsignedTx({intent,wallet:{changeAddress:wallet,addresses:[wallet]},network:"mainnet",client:e.client}),tx=decodeDatumTransaction(built.cbor);
 expect(transactionRedeemers(tx)).toHaveLength(e.profiles.length);expect(tx.body.mint).toBeUndefined();
 for(const source of e.sources){if(source.datumType==="hash")expect(datumWitnessPreimages(built.cbor)).toContain(source.datum);const sourceIndex=tx.body.inputs.findIndex(r=>TransactionHash.toHex(r.transactionId)===source.txHash&&r.index===BigInt(source.index));expect(sourceIndex).toBeGreaterThanOrEqual(0);if(source.assets.length>1){const outputs=tx.body.outputs.filter(o=>Address.toBech32(o.address)===wallet&&Assets.getByUnit(o.assets,source.assets[0]!.unit)===BigInt(source.assets[0]!.quantity));expect(outputs.length).toBeGreaterThanOrEqual(1);for(const a of source.assets){const q=tx.body.outputs.filter(o=>Address.toBech32(o.address)===wallet).reduce((sum,o)=>sum+Assets.getByUnit(o.assets,a.unit),0n);expect(q).toBeGreaterThanOrEqual(BigInt(a.quantity));}}}
 if(quote)expect(quote.assetCount).toBe(e.sources.length);
 return{e,intent,built,tx};
}
describe("complete V3/Wayup source composition",()=>{
 it("executes the ten-Wayup complete-basket capacity boundary",async()=>{const r=await build(await environment(Array<Profile>(10).fill("wayup-ask")));expect(transactionRedeemers(r.tx)).toHaveLength(10);},180000);
 const forms:Array<{profiles:Profile[];action:"buy"|"unlist";inline?:boolean;overlap?:boolean;tiny?:boolean}>=[{profiles:["aggro","jpg-v3-ask","wayup-ask"],action:"buy"},{profiles:["wayup-ask","jpg-v3-ask","aggro"],action:"buy",inline:true},{profiles:["jpg-v3-ask","jpg-v3-ask","wayup-ask"],action:"buy",overlap:true},{profiles:["wayup-ask","wayup-ask"],action:"buy",overlap:true,tiny:true},{profiles:["jpg-v3-ask","wayup-ask"],action:"unlist"},{profiles:["aggro","wayup-ask","jpg-v3-ask"],action:"unlist"}];
 it.each(forms)("prepares and executes ordered mixed source Values $profiles/$action",async f=>{const result=await build(await environment(f.profiles,f.action,f));if(!result.e.charged)expect(await harness.run(fixture(result.e,result.intent,result.built),"TestBrowserProducedTransactionFixture")).toContain("PRIVATE_VALIDATION:");},180000);
 it.skipIf(!hasDB).each(forms)("actual private source-count quote + Validate-only $profiles/$action",async f=>{const result=await build(await environment(f.profiles,f.action,f));expect(await harness.run(fixture(result.e,result.intent,result.built),"TestBrowserProducedTransactionFixture")).toContain("PRIVATE_VALIDATION:");},180000);
 it.skipIf(!hasDB)("rejects conserved basket underdelivery, source refund diversion and source-tag changes",async()=>{const r=await build(await environment(["aggro","jpg-v3-ask","wayup-ask"])),parameters=await r.e.client.getProtocolParameters(),witnesses=r.e.sources.filter(s=>s.datumType==="hash").map(s=>authenticateDatum(s.datum!,s.datumHash!));for(const mutation of ["member","refund","tag"]){const outputs=[...r.tx.body.outputs],unit=r.e.sources[1]!.assets[0]!.unit,index=mutation==="member"?outputs.findIndex(o=>Assets.getByUnit(o.assets,unit)>0n):mutation==="refund"?outputs.findIndex(o=>Address.toBech32(o.address)===seller&&!o.datumOption&&Assets.lovelaceOf(o.assets)===3000000n):outputs.findIndex(o=>o.datumOption?._tag==="InlineDatum"&&o.datumOption.data instanceof Uint8Array);const o=outputs[index]!;outputs[index]=new TxOut.TransactionOutput({...o,...(mutation==="member"?{assets:Assets.merge(o.assets,Assets.fromHexStrings(unit.slice(0,56),unit.slice(56),-1n,0n))}:mutation==="refund"?{address:Address.fromBech32(wallet)}:{datumOption:new InlineDatum.InlineDatum({data:new Uint8Array(32)})})});if(mutation==="member"){const change=outputs.findIndex(o=>Address.toBech32(o.address)===wallet&&!o.datumOption&&Assets.getUnits(o.assets).length===1);outputs[change]=new TxOut.TransactionOutput({...outputs[change]!,assets:Assets.merge(outputs[change]!.assets,Assets.fromHexStrings(unit.slice(0,56),unit.slice(56),1n,0n))});}const body=new TransactionBody.TransactionBody({...r.tx.body,outputs}),altered=withDatumWitnesses(new Transaction.Transaction({...r.tx,body}),witnesses,parameters);await expect(harness.run(fixture(r.e,r.intent,{cbor:serializeDatumTransaction(altered),hash:TransactionHash.toHex(TransactionBody.toHash(body))}),"TestBrowserProducedTransactionFixture")).rejects.toThrow();}},180000);
});
