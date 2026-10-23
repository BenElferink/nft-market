// @vitest-environment node
import { Address, Assets, Data, KeyHash, PrivateKey, Redeemer, Redeemers, ScriptHash, Time, Transaction, TransactionBody, TransactionHash, TransactionWitnessSet, TxOut, mainnet } from "@evolution-sdk/evolution";
import type { ContractRelease, PublicUTxO } from "@aggro/api";
import type { Listing, MarketPaymentSelection, TxIntent } from "@aggro/types";
import { afterAll, beforeAll, describe, expect, it } from "vitest";
import { blake2b } from "@noble/hashes/blake2.js";
import deployment from "../test-fixtures/jpg-deployments.json";
import protocol from "../test-fixtures/mainnet-protocol-2026-10-14.json";
import { createForeignGoHarness } from "../test-fixtures/foreign-browser-harness.ts";
import { approvedReleases } from "./approved-release.ts";
import { buildUnsignedTx, type BuildWallet } from "./build-tx.ts";
import { authenticateDatum, decodeDatumTransaction, serializeDatumTransaction, transactionRedeemers, withDatumWitnesses } from "./datum-witness.ts";
import { compileRelease } from "./release-cli.ts";
import { decodeUTxO, makePublicChainClient, type PublicAPI } from "./public-provider.ts";
import { bytesToHex, hexToBytes } from "./hex.ts";
import { JPG_V2_HASH, plutusAddress } from "./jpg-market.ts";
import { addressFromPaymentStake, scriptAddressFromHash } from "./scripts.ts";
import { jpgValueSourceFromUtxo } from "./jpg-value-ask.ts";
import { planJpgGeneralBatch, jpgGeneralBatchPaymentSelections } from "./jpg-general-batch.ts";
import { assertFinalJpgGeneralBatchOperation, type JpgGeneralBatchOperation } from "./jpg-general-batch-browser-flow.ts";
import { databaseBackedIntegrationEnabled } from "./integration-prerequisites.ts";

const seed="11".repeat(32),buyerKey=KeyHash.toHex(KeyHash.fromPrivateKey(PrivateKey.fromHex(seed))),buyer=addressFromPaymentStake(buyerKey,"77".repeat(28),"mainnet"),authority=KeyHash.toHex(KeyHash.fromPrivateKey(PrivateKey.fromHex("79".repeat(32)))),payment="aa".repeat(28),shared="ee".repeat(28),maximum=0xffffffffffffffffn;
const sourceAddress=scriptAddressFromHash(ScriptHash.fromHex(JPG_V2_HASH),"mainnet"),recipient=addressFromPaymentStake("44".repeat(28),null,"mainnet"),hasDB=databaseBackedIntegrationEnabled(),c=(...fields:Data.Data[])=>new Data.Constr({index:0n,fields});
let release:ContractRelease,harness:ReturnType<typeof createForeignGoHarness>;const previous=approvedReleases.mainnet;
beforeAll(()=>{release=compileRelease("mainnet","01".repeat(32)+"#0","jpg-two-source-value",authority);approvedReleases.mainnet=release;harness=createForeignGoHarness({});},60000);
afterAll(()=>{harness?.cleanup();approvedReleases.mainnet=previous;});
function marker<T>(output:string,prefix:string):T{const line=output.split("\n").find(l=>l.startsWith(prefix));if(!line)throw new Error(output);return JSON.parse(line.slice(prefix.length))as T;}
type Options={native?:boolean;wildcard?:boolean;mixed?:boolean;maxPayment?:boolean;inline?:boolean;cancel?:boolean;sharedRecipient?:boolean;reverse?:boolean};
async function environment(options:Options={}){
 const owners=options.cancel?[buyerKey,buyerKey]:["22".repeat(28),"33".repeat(28)],quantities=[options.maxPayment?maximum:2n,3n],wilds=[options.wildcard?1n:0n,options.wildcard?2n:0n];
 const raw:string[]=[],sources:PublicUTxO[]=[],choices:MarketPaymentSelection[]=[];
 for(let index=0;index<2;index++){
  const owner=owners[index]!,seller=options.sharedRecipient?recipient:addressFromPaymentStake(owner,"66".repeat(28),"mainnet"),expected=new Map<Data.Data,Data.Data>();
  if(options.native)expected.set(hexToBytes(payment),c(wilds[index]!,new Map([[new Uint8Array(),quantities[index]!]])));
  if(!options.native||options.mixed)expected.set(new Uint8Array(),c(0n,new Map([[new Uint8Array(),BigInt(7000000+index*1000000)]])));
  const extra=options.native?new Map<Data.Data,Data.Data>([[hexToBytes(payment),c(0n,new Map([[new Uint8Array(),7n]]))]]):new Map<Data.Data,Data.Data>([[new Uint8Array(),c(0n,new Map([[new Uint8Array(),1000000n]]))]]);
  const datum=Data.toCBORHex(c(hexToBytes(owner),[c(plutusAddress(seller),expected),c(plutusAddress(recipient),extra)]));raw.push(datum);
  const assets=[{unit:(index?"55":"33").repeat(28)+"44",quantity:"1"},{unit:shared,quantity:maximum.toString()}].sort((a,b)=>a.unit.localeCompare(b.unit));
  sources.push({txHash:(index?"87":"88").repeat(32),index:1,address:sourceAddress,lovelace:String(2000000+index*1000000),assets,datumType:options.inline&&index===1?"inline":"hash",datum:datum,datumHash:bytesToHex(blake2b(hexToBytes(datum),{dkLen:32}))});
  if(options.wildcard)choices.push({payoutIndex:index*2,policyId:payment,assets:[{unit:payment,quantity:wilds[index]!.toString()}]});
 }
 if(options.reverse){sources.reverse();raw.reverse();if(choices.length){choices[0]!.assets[0]!.quantity="2";choices[1]!.assets[0]!.quantity="1";}}
 const rows:PublicUTxO[]=[...sources,{txHash:"a1".repeat(32),index:0,address:buyer,lovelace:"1000000000",assets:options.native?[{unit:payment,quantity:maximum.toString()}]:[]},{txHash:"a2".repeat(32),index:0,address:buyer,lovelace:"70000000",assets:options.native?[{unit:payment,quantity:"100"}]:[]},{txHash:"b1".repeat(32),index:0,address:buyer,lovelace:"60000000",assets:[]},{txHash:"b2".repeat(32),index:0,address:buyer,lovelace:"60000000",assets:[]}];
 const evaluated:string[]=[],api={protocol:async()=>protocol,chainContext:async()=>{const slot=Time.unixTimeToSlot(BigInt(Date.now()),mainnet.slotConfig).toString();return{network:"mainnet",slot,blockSlot:slot,unixTimeMs:Date.now().toString()};},script:async()=>({language:"PlutusV2"as const,cbor:deployment.profiles.find(p=>p.id==="jpg-v2-swap")!.cbor}),datum:async({path}:{path:{hash:string}})=>({cbor:sources.find(s=>s.datumHash===path.hash)?.datum as string}),utxos:async({body}:{body:{refs?:Array<{txHash:string;index:number}>;addresses?:string[];address?:string;unit?:string}})=>rows.filter(r=>body.refs?body.refs.some(ref=>ref.txHash===r.txHash&&ref.index===r.index):body.addresses?body.addresses.includes(r.address):body.address?r.address===body.address:r.assets.some(a=>a.unit===body.unit)),evaluate:async({body}:{body:{cbor:string}})=>{const out=await harness.run({cbor:body.cbor,rows,protocol},"TestBrowserScriptEvaluationFixture");evaluated.push(body.cbor);return marker(out,"SCRIPT_EVALUATION:");}};
 const client=makePublicChainClient(api as unknown as PublicAPI,"mainnet"),utxos=sources.map(decodeUTxO),witnesses=sources.map((s,i)=>s.datumType==="hash"?authenticateDatum(raw[i]!,s.datumHash!):undefined),data=utxos.map((u,i)=>jpgValueSourceFromUtxo(u,witnesses[i])),plan=planJpgGeneralBatch(data,buyer,await client.getProtocolParameters(),options.cancel?"unlist":"buy",choices,[buyer]);
 const listings:Listing[]=plan.items.map((p,i)=>{const focused=p.order.manifest.offered[0]!,s=sources[i]!;return{id:`batch-source-${i}`,chain:"cardano",venue:"jpg-v2",marketProfile:"jpg-v2-swap",marketAddress:sourceAddress,marketOwnerKey:p.order.manifest.makerAuthority,utxo:{txHash:s.txHash,index:s.index},asset:{...focused,policyId:focused.unit.slice(0,56),assetName:focused.unit.slice(56)},collectionPolicyId:focused.unit.slice(0,56),seller:p.order.manifest.refundAddress,priceLovelace:p.order.price.toString(),...(p.priceAssets.length?{priceAssets:p.priceAssets}:{}),marketOrder:p.order.manifest,name:`JPG complete source ${i+1}`,image:""};});
 const service=options.cancel?0n:25000000n,action=options.cancel?"unlist":"buy",intent:TxIntent={kind:action,chain:"cardano",venue:"jpg-v2",aggroService:!options.cancel,description:"Review two complete JPG source Values",notes:[],payouts:[...plan.presentation,...(!options.cancel?[{address:release.serviceAddress,lovelace:service.toString(),label:"Aggro service fee",side:"debit"as const}]:[])],build:action==="buy"?{action,listings,selectedPayments:choices}:{action,listings}};
 const slot=Time.unixTimeToSlot(BigInt(Date.now()),mainnet.slotConfig),wallet:BuildWallet={changeAddress:buyer,addresses:[buyer],operationWalletSpends:new Map(),operationServiceRequired:!options.cancel,expectedServiceAddress:release.serviceAddress,expectedServiceLovelace:service,...(!options.cancel?{feeQuote:{id:"jpg-batch-display",programId:"jpg-batch",network:"mainnet",releaseId:release.id,changeAddress:buyer,action:"buy",assetCount:2,confirmedCount:0,tier:0,serviceLovelace:service.toString(),identityVerified:false,feeAuthorizationKeyHash:authority,expiresAt:new Date(Date.now()+300000).toISOString(),expiresAtSlot:(slot+300n).toString()}}:{})};
 return{options,client,rows,sources,utxos,witnesses,plan,listings,intent,wallet,evaluated,choices};
}
type Environment=Awaited<ReturnType<typeof environment>>;
const fixture=(e:Environment,built?:{cbor:string;hash:string})=>({release,protocol,rows:e.rows,tip:Number(Time.unixTimeToSlot(BigInt(Date.now()),mainnet.slotConfig)),request:{cbor:built?.cbor??"",bodyHash:built?.hash??"",intent:e.intent,wallet:{changeAddress:buyer,addresses:[buyer]}},seed:Buffer.from(seed,"hex").toString("base64")});
async function prepare(e:Environment){e.intent=marker(await harness.run(fixture(e),"TestBrowserForeignPreparedFixture"),"PREPARED_INTENT:");return e;}
async function build(e:Environment){return buildUnsignedTx({client:e.client,network:"mainnet",wallet:e.wallet,intent:{...e.intent,...(e.wallet.feeQuote?{feeQuote:e.wallet.feeQuote}:{})}});}
function operation(e:Environment,built:{cbor:string}):JpgGeneralBatchOperation{const tx=decodeDatumTransaction(built.cbor),w=e.wallet;return{sources:e.utxos,selections:e.choices,plan:e.plan,witnesses:e.witnesses.filter((x):x is NonNullable<typeof x>=>!!x),serviceAddress:release.serviceAddress,service:w.expectedServiceLovelace!,session:JSON.stringify({changeAddress:w.changeAddress,addresses:w.addresses??[],quote:w.feeQuote,serviceAddress:w.expectedServiceAddress,service:w.expectedServiceLovelace?.toString(),required:w.operationServiceRequired}),validity:{from:Time.slotToUnixTime(tx.body.validityIntervalStart!,mainnet.slotConfig),until:Time.slotToUnixTime(tx.body.ttl!,mainnet.slotConfig)}};}
describe("two-source complete JPG V2 grouped actions",()=>{
 const buys:Options[]=[{}, {native:true,wildcard:true,mixed:true,sharedRecipient:true},{native:true,wildcard:true,maxPayment:true,inline:true,reverse:true}];
 it.each(buys)("balances both complete sources with original grouped program $native $maxPayment",async options=>{
  const e=await prepare(await environment(options)),built=await build(e),tx=decodeDatumTransaction(built.cbor);expect(e.evaluated.at(-1)).toBe(built.cbor);expect(tx.body.inputs.filter(r=>e.sources.some(s=>s.txHash===TransactionHash.toHex(r.transactionId)))).toHaveLength(2);expect(tx.body.mint).toBeUndefined();
  expect(tx.body.outputs.filter(o=>Address.toBech32(o.address)===buyer&&Assets.getByUnit(o.assets,shared)===maximum)).toHaveLength(2);expect(e.intent.build?.action==="buy"&&e.intent.build.listings.map(l=>l.marketOrder?.sourceAllocations?.length)).toEqual([2,2]);
 },180000);
 it.skipIf(!hasDB).each(buys)("actual quote count2 and mandatory private exact-body authorization $native $maxPayment",async options=>{const e=await prepare(await environment(options)),built=await build(e);expect(await harness.run(fixture(e,built),"TestBrowserJPGGeneralBatchAuthorizationFixture")).toContain("JPG_BATCH_AUTHORIZATION:");},180000);
 it.each([{cancel:true},{cancel:true,native:true,wildcard:false,inline:true}]as Options[])("returns each original full Value without service or mint $native",async options=>{const e=await prepare(await environment(options)),built=await build(e);expect(e.intent.aggroService).toBe(false);expect(e.intent.payouts.some(p=>p.label==="Aggro service fee")).toBe(false);expect(decodeDatumTransaction(built.cbor).body.mint).toBeUndefined();expect(await harness.run(fixture(e,built),"TestBrowserProducedTransactionFixture")).toContain("PASS");},180000);
 it("rejects reused payment choices, ambiguous or repeated source identities and missing native wallet funding",async()=>{
  const e=await environment({native:true,wildcard:true});expect(()=>jpgGeneralBatchPaymentSelections(e.plan.items.map(p=>p.order.manifest),e.choices.slice(0,1))).toThrow();
  expect(()=>jpgGeneralBatchPaymentSelections(e.plan.items.map(p=>p.order.manifest),[e.choices[0]!,e.choices[0]!])).toThrow();
  if(e.intent.build?.action!=="buy")throw new Error();e.intent.build.listings.reverse();await expect(prepare(e)).rejects.toThrow();
  const repeated=await environment();if(repeated.intent.build?.action!=="buy")throw new Error();repeated.intent.build.listings[1]=repeated.intent.build.listings[0]!;await expect(prepare(repeated)).rejects.toThrow();
  const missing=await prepare(await environment({native:true,wildcard:true}));for(const row of missing.rows.filter(r=>r.address===buyer))row.assets=[];await expect(build(missing)).rejects.toThrow(/consideration/);
  const changed=await prepare(await environment());if(changed.intent.build?.action!=="buy")throw new Error();changed.intent.build.listings[1]!.marketOrder!.source.value.assets![0]!.quantity="2";await expect(build(changed)).rejects.toThrow(/source|allocation/);
 },180000);
 it.skipIf(!hasDB)("rejects final refund/payout reuse, recipient diversion and altered grouped redeemers independently",async()=>{
  const e=await prepare(await environment({native:true,wildcard:true,mixed:true,sharedRecipient:true})),built=await build(e),tx=decodeDatumTransaction(built.cbor),parameters=await e.client.getProtocolParameters(),op=operation(e,built);
  const firstRefund=e.plan.items[0]!.outputs.length-2,secondRefund=e.plan.items[0]!.outputs.length+e.plan.items[1]!.outputs.length-2;
  const bodies=[new TransactionBody.TransactionBody({...tx.body,outputs:tx.body.outputs.map((o,i)=>i===0?new TxOut.TransactionOutput({...o,address:Address.fromBech32(buyer)}):o)}),new TransactionBody.TransactionBody({...tx.body,outputs:tx.body.outputs.map((o,i)=>i===firstRefund?new TxOut.TransactionOutput({...o,assets:Assets.merge(o.assets,Assets.fromLovelace(-1n))}):i===secondRefund?new TxOut.TransactionOutput({...o,assets:Assets.merge(o.assets,Assets.fromLovelace(1n))}):o)}),new TransactionBody.TransactionBody({...tx.body,requiredSigners:[KeyHash.fromHex(buyerKey)]})];
  const redeemers=transactionRedeemers(tx),changedRedeemer=new Transaction.Transaction({...tx,witnessSet:new TransactionWitnessSet.TransactionWitnessSet({...tx.witnessSet,redeemers:Redeemers.makeRedeemerMap(redeemers.map((r,i)=>new Redeemer.Redeemer({...r,...(i===0?{data:new Data.Constr({index:0n,fields:[]})}:{})})))})});
  const changedDatums=new Transaction.Transaction({...tx,witnessSet:new TransactionWitnessSet.TransactionWitnessSet({...tx.witnessSet,plutusData:[]})});
  for(const candidate of [...bodies.map(body=>new Transaction.Transaction({...tx,body})),changedRedeemer]){const altered=withDatumWitnesses(candidate,op.witnesses,parameters),b={cbor:serializeDatumTransaction(altered),hash:TransactionHash.toHex(TransactionBody.toHash(altered.body))};await expect(assertFinalJpgGeneralBatchOperation(e.client,altered,e.wallet,op)).rejects.toThrow();await expect(harness.run(fixture(e,b),"TestBrowserJPGGeneralBatchAuthorizationFixture")).rejects.toThrow();}
  await expect(assertFinalJpgGeneralBatchOperation(e.client,changedDatums,e.wallet,op)).rejects.toThrow();
  const noDatums={cbor:serializeDatumTransaction(changedDatums),hash:TransactionHash.toHex(TransactionBody.toHash(changedDatums.body))};await expect(harness.run(fixture(e,noDatums),"TestBrowserJPGGeneralBatchAuthorizationFixture")).rejects.toThrow();
 },180000);
});
