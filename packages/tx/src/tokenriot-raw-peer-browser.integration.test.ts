// @vitest-environment node
import { execFile } from "node:child_process";
import { mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { promisify } from "node:util";
import { Address, Assets, Data, KeyHash, PrivateKey, Time, Transaction, TransactionBody, TransactionHash, TxOut, mainnet } from "@evolution-sdk/evolution";
import { blake2b } from "@noble/hashes/blake2.js";
import type { ContractRelease, PublicUTxO } from "@aggro/api";
import type { Listing, Offer, TxIntent } from "@aggro/types";
import { afterAll, beforeAll, describe, expect, it } from "vitest";
import evidence from "../test-fixtures/tokenriot-mainnet.json";
import protocol from "../test-fixtures/mainnet-protocol-2026-10-14.json";
import { approvedReleases } from "./approved-release.ts";
import { buildUnsignedTx, type BuildWallet } from "./build-tx.ts";
import { compileRelease } from "./release-cli.ts";
import { applyFeeQuote, type FeeQuote } from "./fees.ts";
import { bytesToHex, hexToBytes } from "./hex.ts";
import { makePublicChainClient, type PublicAPI } from "./public-provider.ts";
import { addressFromPaymentStake } from "./scripts.ts";
import { tokenRiotPayToAddress, tokenRiotPayToData } from "./tokenriot-market.ts";
import { tokenRiotCommercialPrice, parseTokenRiotValueOrder } from "./tokenriot-complete-value.ts";
import { legacyFeePolicy } from "./legacy-fee-policy.ts";
import { databaseBackedIntegrationEnabled } from "./integration-prerequisites.ts";
const exec=promisify(execFile),seed="11".repeat(32),walletKey=KeyHash.toHex(KeyHash.fromPrivateKey(PrivateKey.fromHex(seed))),wallet=addressFromPaymentStake(walletKey,"22".repeat(28),"mainnet"),authority=KeyHash.toHex(KeyHash.fromPrivateKey(PrivateKey.fromHex("79".repeat(32)))),native="cd".repeat(28)+"41",second="ef".repeat(28),unused="ee".repeat(28)+"01",hasDB=databaseBackedIntegrationEnabled();
const c=(i:number,fields:Data.Data[])=>new Data.Constr({index:BigInt(i),fields});
function rewrite(row:PublicUTxO,index:number,value:Data.Data):PublicUTxO{const d=Data.fromCBORHex(String(row.datum));if(!(d instanceof Data.Constr))throw new Error("fixture datum missing");const raw=Data.toCBORHex(c(Number(d.index),d.fields.map((x,i)=>i===index?value:x)));return {...row,datum:raw,datumHash:bytesToHex(blake2b(hexToBytes(raw),{dkLen:32}))};}
let release:ContractRelease,directory:string,compile:Promise<void>|undefined,next=0;const previous=approvedReleases.mainnet;
beforeAll(()=>{release=compileRelease("mainnet","01".repeat(32)+"#0","tokenriot-complete-value",authority);approvedReleases.mainnet=release;directory=mkdtempSync(path.join(tmpdir(),"tokenriot-complete-"));});
afterAll(()=>{approvedReleases.mainnet=previous;if(directory)rmSync(directory,{recursive:true,force:true});});
async function run(input:object,test:string){const backend=path.resolve(import.meta.dirname,"../../../backend"),binary=path.join(directory,"transactions.test");compile??=exec(process.env.GO_TEST_BINARY??"go",["test","-c","-p=2","-o",binary,"./internal/transactions"],{cwd:backend,env:{...process.env,GOMAXPROCS:"2"},timeout:90000,maxBuffer:8*1024*1024}).then(()=>undefined);await compile;const file=path.join(directory,`fixture-${next++}.json`);writeFileSync(file,JSON.stringify(input));try{return(await exec(binary,["-test.run",`^${test}$`,"-test.v","-test.count=1"],{cwd:backend,env:{...process.env,GOMAXPROCS:"2",NFT_MARKET_PRIVATE_BROWSER_FIXTURE:file},timeout:90000,maxBuffer:8*1024*1024})).stdout;}catch(cause){const e=cause as {stdout?:string;stderr?:string};throw new Error(`Token Riot actual private fixture: ${e.stdout??String(cause)}\n${e.stderr??""}`);}finally{rmSync(file,{force:true});}}
function marker<T>(output:string,key:string):T{const line=output.split("\n").find(l=>l.startsWith(key));if(!line)throw new Error(output);return JSON.parse(line.slice(key.length)) as T;}
type Scenario="raw"|"signed-flag"|"unused-fields";
function environment(scenario:Scenario="raw"){
 const original=evidence.witnesses[1]!.input;
 let source:PublicUTxO={txHash:original.txHash,index:original.index,address:original.address,lovelace:"60000000",assets:[],datumType:"inline",datum:original.datumCbor,datumHash:original.datumHash};
 source=rewrite(source,0,tokenRiotPayToData({payment:walletKey,stake:"66".repeat(28)}));
 if(scenario==="unused-fields"){source=rewrite(source,1,c(0,[hexToBytes("aa"),hexToBytes("bb".repeat(40)),-1n,-2n]));source=rewrite(source,3,c(0,[[c(0,[hexToBytes("cc"),hexToBytes("dd")])],[-1n,1n<<100n]]));}
 const input={...source,datumType:"inline",datumCbor:String(source.datum)},peer=parseTokenRiotValueOrder(input);
 const owner={payment:"77".repeat(28),stake:"88".repeat(28)};
 const raw=Data.toCBORHex(c(2,[tokenRiotPayToData(owner),c(0,[hexToBytes(source.txHash),BigInt(source.index)]),c(0,[scenario==="signed-flag"?-1n:1n]),scenario==="unused-fields"?c(0,[hexToBytes("aa"),hexToBytes("bb".repeat(40)),-3n,-4n]):c(0,[new Uint8Array(),new Uint8Array(),0n,0n])]));
 const offered:PublicUTxO={txHash:"a0".repeat(32),index:1,address:source.address,lovelace:"4000000",assets:[{unit:native,quantity:"17"},{unit:second,quantity:"18446744073709551615"}],datumType:"inline",datum:raw,datumHash:bytesToHex(blake2b(hexToBytes(raw),{dkLen:32}))};
 const order=parseTokenRiotValueOrder({...offered,datumType:"inline",datumCbor:raw},input);
 const offer:Offer={id:"tokenriot-offer:"+offered.txHash+"#1",venue:"tokenriot",chain:"cardano",utxo:{txHash:offered.txHash,index:1},marketProfile:"tokenriot-market",marketAddress:offered.address,marketOrder:order.manifest,targetSourceOrder:peer.manifest,kind:"asset",policyId:native.slice(0,56),assetName:native.slice(56),amountLovelace:offered.lovelace,amountAssets:offered.assets,offeror:tokenRiotPayToAddress(owner),targetListing:{txHash:source.txHash,index:source.index}};
 const intent:TxIntent={kind:"accept-offer",venue:"tokenriot",chain:"cardano",description:"Exchange original native Offering and ADA-only protocol peer",aggroService:false,payouts:[],notes:[],build:{action:"accept-offer",offer,sourceOrder:peer.manifest}};
 const configuration:PublicUTxO={...evidence.configuration,datum:evidence.configuration.datumCbor,datumType:"inline"};
 const rows:PublicUTxO[]=[source,offered,configuration,{txHash:"b1".repeat(32),index:0,address:wallet,lovelace:"900000000",assets:[{unit:unused,quantity:"7"}]},{txHash:"b2".repeat(32),index:0,address:wallet,lovelace:"50000000",assets:[]}];
 const walletContext:BuildWallet={changeAddress:wallet,addresses:[wallet]};return {scenario,source,offered,configuration,rows,intent,walletContext,unit:native,action:"accept-offer" as const};
}
type Env=ReturnType<typeof environment>;
function fixture(e:Env,built?:{cbor:string;hash:string}){return {release,protocol,rows:e.rows,tip:Number(Time.unixTimeToSlot(BigInt(Date.now()),mainnet.slotConfig)),seed:Buffer.from(seed,"hex").toString("base64"),request:{cbor:built?.cbor??"",bodyHash:built?.hash??"",intent:e.intent,wallet:e.walletContext}};}
function clientFor(e:Env,mutate?:(refs:readonly{txHash:string;index:number}[],rows:PublicUTxO[])=>PublicUTxO[],afterEvaluation?:()=>void){const evaluated:string[]=[];const api={protocol:async()=>protocol,chainContext:async()=>{const slot=Time.unixTimeToSlot(BigInt(Date.now()),mainnet.slotConfig).toString();return {network:"mainnet",slot,blockSlot:slot,unixTimeMs:Date.now().toString()};},utxos:async({body}:{body:{refs?:{txHash:string;index:number}[];addresses?:string[];address?:string;unit?:string}})=>{const rows=e.rows.filter(r=>body.refs?body.refs.some(x=>x.txHash===r.txHash&&x.index===r.index):body.addresses?body.addresses.includes(r.address):body.address?r.address===body.address:r.assets.some(a=>a.unit===body.unit));return mutate&&body.refs?mutate(body.refs,rows):rows;},script:async({path}:{path:{hash:string}})=>{const p=Object.values(evidence.programs).find(p=>p.hash===path.hash);if(!p)throw new Error("unknown script");return {language:"PlutusV2" as const,cbor:p.cbor};},evaluate:async({body}:{body:{cbor:string}})=>{const out=await run({cbor:body.cbor,rows:e.rows,protocol},"TestBrowserScriptEvaluationFixture");evaluated.push(body.cbor);afterEvaluation?.();return marker<Array<{tag:"spend";index:number;memory:string;cpu:string}>>(out,"SCRIPT_EVALUATION:");}};return {client:makePublicChainClient(api as unknown as PublicAPI,"mainnet"),evaluated};}
async function build(e:Env,mutate?:Parameters<typeof clientFor>[1],afterEvaluation?:()=>void){e.intent=marker<TxIntent>(await run(fixture(e),"TestBrowserForeignPreparedFixture"),"PREPARED_INTENT:");const api=clientFor(e,mutate,afterEvaluation),built=await buildUnsignedTx({client:api.client,intent:e.intent,wallet:e.walletContext,network:"mainnet"});return {built,tx:Transaction.fromCBORHex(built.cbor),evaluated:api.evaluated};}
describe("Token Riot native Offering and ADA-only raw peer",()=>{
 for(const scenario of ["raw","signed-flag","unused-fields"] as const)it(`balances original C7/C4 ${scenario} and independently validates the body`,async()=>{
  const e=environment(scenario),{built,tx,evaluated}=await build(e);
  expect(evaluated.at(-1)).toBe(built.cbor);expect(e.intent.build?.action==="accept-offer"&&e.intent.build.listing).toBeUndefined();
  const peerOwner=tokenRiotPayToAddress(parseTokenRiotValueOrder({...e.source,datumType:"inline",datumCbor:String(e.source.datum)}).datum.owner),maker=e.intent.build?.action==="accept-offer"?e.intent.build.offer.offeror:"";
  expect(tx.body.outputs.some(o=>Address.toBech32(o.address)===peerOwner&&Assets.getByUnit(o.assets,native)===17n&&Assets.getByUnit(o.assets,second)===0xffffffffffffffffn)).toBe(true);
  expect(tx.body.outputs.some(o=>Address.toBech32(o.address)===maker&&Assets.lovelaceOf(o.assets)===60000000n&&Assets.getUnits(o.assets).every(u=>u==="lovelace"))).toBe(true);
  expect(e.intent.payouts.some(p=>/NFT/.test(p.label??""))).toBe(false);
  expect(e.intent.build?.action==="accept-offer"&&e.intent.build.offer.marketTerms?.nftDepositLovelace).toBe("0");
  expect(await run({...fixture(e,built),validateOnly:true},"TestBrowserProducedTransactionFixture")).toContain("PRIVATE_VALIDATION:");
 },180000);
 it("rejects zero-flag continuation, missing peer and false source terms before construction",async()=>{
  for(const mutation of ["flag-zero","missing-peer","peer-value","peer-address"]){const e=environment();if(e.intent.build?.action!=="accept-offer")throw new Error("fixture");if(mutation==="flag-zero"){e.offered=rewrite(e.offered,2,c(0,[0n]));e.rows[1]=e.offered;}else if(mutation==="missing-peer")e.intent.build.offer.targetSourceOrder=undefined;else if(mutation==="peer-value")e.intent.build.sourceOrder!.source.value.lovelace="60000001";else e.intent.build.sourceOrder!.source.address=wallet;await expect(run(fixture(e),"TestBrowserForeignPreparedFixture")).rejects.toThrow();}
 },180000);
 it("browser rejects a stale full peer and a changed review during exact program evaluation",async()=>{
  const stale=environment();let reads=0;await expect(build(stale,(refs,rows)=>{if(refs.some(r=>r.txHash===stale.source.txHash&&r.index===stale.source.index)&&++reads>1)return rows.map(row=>row.txHash===stale.source.txHash?{...row,lovelace:"59999999"}:row);return rows;})).rejects.toThrow(/original full Value or datum changed/);
  const changed=environment();await expect(build(changed,undefined,()=>{changed.intent.description="changed";})).rejects.toThrow(/reviewed source changed/);
 },180000);
 it("private rejects native diversion, peer ADA shortfall and changed original peer confirmation",async()=>{
  const e=environment(),{built,tx}=await build(e),maker=e.intent.build?.action==="accept-offer"?e.intent.build.offer.offeror:"";
  for(const kind of ["native","ada"]){const index=tx.body.outputs.findIndex(o=>kind==="native"?Assets.getByUnit(o.assets,native)>0n:Address.toBech32(o.address)===maker),change=tx.body.outputs.findIndex((o,i)=>i!==index&&Address.toBech32(o.address)===wallet&&Assets.getByUnit(o.assets,native)===0n&&!o.datumOption);if(index<0||change<0)throw new Error("missing fixture outputs");const delta=kind==="native"?Assets.fromHexStrings(native.slice(0,56),native.slice(56),1n):Assets.fromLovelace(1n),outputs=tx.body.outputs.map((o,i)=>i===index?new TxOut.TransactionOutput({...o,assets:Assets.subtract(o.assets,delta)}):i===change?new TxOut.TransactionOutput({...o,assets:Assets.merge(o.assets,delta)}):o),body=new TransactionBody.TransactionBody({...tx.body,outputs}),altered=new Transaction.Transaction({...tx,body}),changed={cbor:Transaction.toCBORHex(altered),hash:TransactionHash.toHex(TransactionBody.toHash(body))};await expect(run({...fixture(e,changed),validateOnly:true},"TestBrowserProducedTransactionFixture")).rejects.toThrow();}
  if(e.intent.build?.action!=="accept-offer")throw new Error("fixture");e.intent.build.sourceOrder!.source.value.lovelace="60000001";await expect(run({...fixture(e,built),validateOnly:true},"TestBrowserProducedTransactionFixture")).rejects.toThrow();
 },180000);
});
