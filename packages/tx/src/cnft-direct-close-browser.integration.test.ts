// @vitest-environment node
import { Address, Assets, CBOR, Data, KeyHash, Mint, ScriptHash, Time, Transaction, TransactionBody, TransactionHash, TxOut, mainnet } from "@evolution-sdk/evolution";
import type { ContractRelease, PublicUTxO } from "@aggro/api";
import type { Listing, Offer, TxIntent } from "@aggro/types";
import type { ProtocolParameters } from "@evolution-sdk/evolution/sdk/provider/Provider";
import { afterAll, beforeAll, describe, expect, it, vi } from "vitest";
import { blake2b } from "@noble/hashes/blake2.js";
import programs from "../test-fixtures/cnft-protocol-programs.json";
import protocol from "../test-fixtures/mainnet-protocol-2026-10-14.json";
import releases from "../test-fixtures/releases.json";
import { createForeignGoHarness } from "../test-fixtures/foreign-browser-harness.ts";
import { createCnftBrowserHarness } from "../test-fixtures/cnft-browser-harness.ts";
import { approvedReleases } from "./approved-release.ts";
import { buildUnsignedTx } from "./build-tx.ts";
import { cnftDirectCloseState } from "./cnft-direct-close.ts";
import { cnftValueManifest } from "./cnft-value-order.ts";
import { CNFT_ACTIVITY_NAME, CNFT_ACTIVITY_POLICY, CNFT_INCOMPATIBLE_ACTIVITY_POLICY, CNFT_HASHES, cnftValueData, decodeCnftOrder, type CnftSource } from "./cnft-protocol.ts";
import { authenticateDatum, datumWitnessPreimages, serializeDatumTransaction, withDatumWitnesses } from "./datum-witness.ts";
import { bytesToHex, hexToBytes } from "./hex.ts";
import { makePublicChainClient, type PublicAPI } from "./public-provider.ts";
import { addressFromPaymentStake, scriptAddressFromHash } from "./scripts.ts";

const owner="11".repeat(28),actor="22".repeat(28),emergency="33".repeat(28),nft="aa".repeat(28)+"41",incidental="bb".repeat(28)+"42",boostPolicy="55".repeat(28),boost=boostPolicy+"434e4654",now=1792540800000n;
const c=(i:number,fields:Data.Data[]=[])=>new Data.Constr({index:BigInt(i),fields}),b=hexToBytes;
let privateHarness:ReturnType<typeof createForeignGoHarness>,programHarness:ReturnType<typeof createCnftBrowserHarness>;const previous=approvedReleases.mainnet;
beforeAll(()=>{approvedReleases.mainnet=releases.mainnet as ContractRelease;privateHarness=createForeignGoHarness({});programHarness=createCnftBrowserHarness();},60000);
afterAll(()=>{privateHarness?.cleanup();programHarness?.cleanup();approvedReleases.mainnet=previous;vi.useRealTimers();});
function marker<T>(output:string,prefix:string):T{const row=output.split("\n").find(r=>r.startsWith(prefix));if(!row)throw new Error(output);return JSON.parse(row.slice(prefix.length)) as T;}
type Options={offer?:boolean;action?:"close"|"emergency-close";hd?:boolean;policy?:string;timeout?:bigint|null;excess?:boolean};
function fixture(options:Options={}){
 vi.useFakeTimers({toFake:["Date"]});vi.setSystemTime(new Date(Number(now)));
 const offer=!!options.offer,action=options.action??"close",deadline=options.timeout===undefined?now-1000n:options.timeout;
 const originalValue={lovelace:offer?100000000n:3000000n,assets:[...(offer?[]:[{unit:nft,quantity:"1"}]),{unit:incidental,quantity:"3"},{unit:boost,quantity:"5"}]};
 const closeValue={lovelace:1000000n,assets:[{unit:incidental,quantity:options.excess?"4":"2"},{unit:boost,quantity:"1"}]};
 const payouts=offer?[c(0,[b(owner),cnftValueData({lovelace:0n,assets:[{unit:nft,quantity:"1"}]})])]:[c(0,[b(owner),cnftValueData({lovelace:100000000n,assets:[]})])];
 const raw=Data.toCBORHex(c(0,[b(owner),payouts,c(0,[c(0,[deadline===null?c(1):c(0,[deadline]),c(0,[b(emergency)]),cnftValueData(closeValue)])]),b(CNFT_ACTIVITY_NAME),b(options.policy??CNFT_ACTIVITY_POLICY),b("434e4654"),b(boostPolicy),b("44".repeat(28))]));
 const source:PublicUTxO={txHash:"cc".repeat(32),index:0,address:scriptAddressFromHash(ScriptHash.fromHex(CNFT_HASHES["cnft-v3-direct"]),"mainnet"),lovelace:originalValue.lovelace.toString(),assets:originalValue.assets,datumType:"hash",datum:raw,datumHash:bytesToHex(blake2b(b(raw),{dkLen:32}))};
 const input:CnftSource={profile:"cnft-v3-direct",sourceAddress:source.address,datumType:"hash",datumCbor:raw,datumHash:source.datumHash!,inputLovelace:originalValue.lovelace,inputAssets:source.assets,network:"mainnet"},decoded=decodeCnftOrder(input),manifest=cnftValueManifest(input,source)!;
 const acting=action==="emergency-close"?emergency:actor,change=addressFromPaymentStake(options.hd?actor:acting,"77".repeat(28),"mainnet"),authorized=addressFromPaymentStake(acting,"88".repeat(28),"mainnet"),wallet={changeAddress:change,addresses:[change,...(options.hd?[authorized]:[])]};
 const rows:PublicUTxO[]=[source,{txHash:"aa".repeat(32),index:0,address:change,lovelace:"500000000",assets:[]},{txHash:"ab".repeat(32),index:0,address:change,lovelace:"50000000",assets:[]}];
 const common={id:manifest.orderId,chain:"cardano" as const,venue:"cnftio" as const,marketProfile:"cnft-v3-direct",marketAddress:source.address,utxo:{txHash:source.txHash,index:source.index},marketOrder:manifest,cnftClose:cnftDirectCloseState(input),...(decoded.recoveryOnly?{recoveryOnly:true}:{})};
 const listing:Listing={...common,seller:addressFromPaymentStake(owner,null,"mainnet"),marketOwnerKey:owner,priceLovelace:decoded.price.toString(),...(decoded.priceAssets?.length?{priceAssets:decoded.priceAssets}:{}),name:"Existing configured source",image:"",asset:{unit:decoded.unit,policyId:decoded.unit.slice(0,56),assetName:decoded.unit.slice(56),quantity:source.assets.find(a=>a.unit===decoded.unit)?.quantity??"1"},collectionPolicyId:decoded.unit.slice(0,56)};
 const offered:Offer={...common,offeror:addressFromPaymentStake(owner,null,"mainnet"),kind:"asset",policyId:decoded.unit.slice(0,56),assetName:decoded.unit.slice(56),amountLovelace:decoded.price.toString(),...(decoded.priceAssets?.length?{amountAssets:decoded.priceAssets}:{})};
 const build=offer?{action:"cancel-offer" as const,offer:offered,cnftAction:action}:{action:"unlist" as const,listings:[listing],cnftAction:action};
 const intent:TxIntent={kind:build.action,chain:"cardano",venue:"cnftio",aggroService:false,description:"Configured source recovery",notes:[],payouts:[],build},slot=Time.unixTimeToSlot(now,mainnet.slotConfig);
 const privateFixture=(intent:TxIntent,built?:{cbor:string;hash:string})=>({release:releases.mainnet,request:{intent,wallet,cbor:built?.cbor??"",bodyHash:built?.hash??""},rows,protocol,tip:Number(slot),validateOnly:true});
 return{source,input,decoded,manifest,intent,wallet,rows,slot,acting,privateFixture};
}
async function build(options:Options={}){
 const env=fixture(options),prepared=marker<TxIntent>(await privateHarness.run(env.privateFixture(env.intent),"TestBrowserForeignPreparedFixture"),"PREPARED_INTENT:");
 const evaluations:string[]=[];const api={protocol:async()=>protocol,chainContext:async()=>({network:"mainnet",unixTimeMs:now.toString(),slot:env.slot.toString(),blockSlot:env.slot.toString()}),script:async()=>({cbor:Object.values(programs.programs).find(p=>p.hash===CNFT_HASHES["cnft-v3-direct"])!.cbor,language:"PlutusV1"}),datum:async()=>({cbor:env.source.datum!}),utxos:async({body}:{body:{refs?:Array<{txHash:string;index:number}>;address?:string;addresses?:string[]}})=>env.rows.filter(r=>body.refs?body.refs.some(ref=>ref.txHash===r.txHash&&ref.index===r.index):body.address?r.address===body.address:body.addresses?body.addresses.includes(r.address):true),evaluate:async({body}:{body:{cbor:string}})=>{evaluations.push(body.cbor);return programHarness.evaluate({cbor:body.cbor,rows:env.rows});}};
 const client=makePublicChainClient(api as unknown as PublicAPI,"mainnet"),built=await buildUnsignedTx({intent:prepared,wallet:env.wallet,client,network:"mainnet"}),tx=Transaction.fromCBORHex(built.cbor);
 expect(evaluations.at(-1)).toBe(built.cbor);expect(await programHarness.evaluate({cbor:built.cbor,rows:env.rows})).toHaveLength(1);expect(tx.body.mint).toBeUndefined();expect(tx.body.requiredSigners?.map(k=>KeyHash.toHex(k))).toEqual([env.acting]);expect(datumWitnessPreimages(built.cbor)).toEqual([env.source.datum]);
 const ownerAddress=addressFromPaymentStake(owner,null,"mainnet"),refund=tx.body.outputs[0]!;expect(Address.toBech32(refund.address)).toBe(ownerAddress);expect(Assets.lovelaceOf(refund.assets)).toBeGreaterThanOrEqual(BigInt(env.source.lovelace));for(const a of env.source.assets)expect(Assets.getByUnit(refund.assets,a.unit)).toBe(BigInt(a.quantity));
 expect(await privateHarness.run(env.privateFixture(prepared,built),"TestBrowserProducedTransactionFixture")).toContain("PRIVATE_VALIDATION:");
 return{...env,prepared,built,tx,client};
}
describe("CNFT configured DirectSale exits",()=>{
 it.each([{action:"close"},{action:"close",offer:true},{action:"emergency-close",timeout:now+86400000n},{action:"emergency-close",offer:true,timeout:null},{action:"emergency-close",hd:true},{action:"close",policy:CNFT_INCOMPATIBLE_ACTIVITY_POLICY}] satisfies Options[])("returns the complete source in case %# with pinned program and independent private validation",async options=>{const r=await build(options);const b=r.prepared.build;if(b?.action!=="unlist"&&b?.action!=="cancel-offer")throw new Error();const m=b.action==="unlist"?b.listings[0]!.marketOrder!:b.offer.marketOrder!;expect(m.offered).toEqual([]);expect(m.refundAddress).toBe(addressFromPaymentStake(owner,null,"mainnet"));expect(m.sourceAllocations?.every(a=>a.role==="maker")).toBe(true);},180000);
 it("rejects early expiry, excess configured Value and unowned emergency authority",async()=>{
  for(const options of [{timeout:now},{timeout:null},{excess:true}] satisfies Options[]){const e=fixture(options);await expect(privateHarness.run(e.privateFixture(e.intent),"TestBrowserForeignPreparedFixture")).rejects.toThrow(/timeout|expired|underflow|source|Value|subtract/i);}
  const e=fixture({action:"emergency-close"});e.wallet.changeAddress=addressFromPaymentStake(actor,"77".repeat(28),"mainnet");e.wallet.addresses=[e.wallet.changeAddress];await expect(privateHarness.run(e.privateFixture(e.intent),"TestBrowserForeignPreparedFixture")).rejects.toThrow(/emergency key/i);
 },180000);
 it("rejects changed configured authority, selected partition, body refund and mint",async()=>{
  const result=await build();const altered=structuredClone(result.prepared);if(altered.build?.action!=="unlist")throw new Error();altered.build.listings[0]!.cnftClose!.emergencyKey=actor;
  await expect(buildUnsignedTx({intent:altered,wallet:result.wallet,client:result.client,network:"mainnet"})).rejects.toThrow(/close terms/);await expect(privateHarness.run(result.privateFixture(altered,result.built),"TestBrowserProducedTransactionFixture")).rejects.toThrow(/close terms/);
  const partition=structuredClone(result.prepared);if(partition.build?.action!=="unlist")throw new Error();partition.build.listings[0]!.marketOrder!.sourceAllocations![0]!.address=result.wallet.changeAddress;
  await expect(buildUnsignedTx({intent:partition,wallet:result.wallet,client:result.client,network:"mainnet"})).rejects.toThrow(/CNFT|manifest/);await expect(privateHarness.run(result.privateFixture(partition,result.built),"TestBrowserProducedTransactionFixture")).rejects.toThrow(/CNFT/);
  const p={...protocol,keyDeposit:0n,poolDeposit:0n,drepDeposit:0n,govActionDeposit:0n,maxTxExMem:BigInt(protocol.maxTxExMem),maxTxExSteps:BigInt(protocol.maxTxExSteps),coinsPerUtxoByte:BigInt(protocol.coinsPerUtxoByte)} satisfies ProtocolParameters;
  const mint=Mint.fromCBORHex(CBOR.toCBORHex(new Map([[b("99".repeat(28)),new Map([[b("41"),1n]])]])));
  const patches:Partial<TransactionBody.TransactionBody>[]=[{outputs:result.tx.body.outputs.map((o,i)=>i===0?new TxOut.TransactionOutput({...o,address:Address.fromBech32(result.wallet.changeAddress)}):o)},{requiredSigners:[KeyHash.fromHex(owner)]},{mint}];
  for(const patch of patches){
   const body=new TransactionBody.TransactionBody({...result.tx.body,...patch}),tx=withDatumWitnesses(new Transaction.Transaction({...result.tx,body}),[authenticateDatum(result.source.datum!,result.source.datumHash!)],p),built={cbor:serializeDatumTransaction(tx),hash:TransactionHash.toHex(TransactionBody.toHash(body))};
   await expect(privateHarness.run(result.privateFixture(result.prepared,built),"TestBrowserProducedTransactionFixture")).rejects.toThrow(/CNFT|mint|signer|owner recovery/i);
  }
 },180000);
});
