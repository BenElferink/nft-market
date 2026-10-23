// @vitest-environment node
import { Address, Assets, Data, KeyHash, PrivateKey, ScriptHash, Time, Transaction, TransactionBody, TransactionHash, TxOut, mainnet } from "@evolution-sdk/evolution";
import type { ContractRelease, PublicUTxO } from "@aggro/api";
import type { Offer } from "@aggro/types";
import { afterAll, beforeAll, describe, expect, it } from "vitest";
import { blake2b } from "@noble/hashes/blake2.js";
import deployment from "../test-fixtures/jpg-deployments.json";
import protocol from "../test-fixtures/mainnet-protocol-2026-10-14.json";
import { createForeignGoHarness } from "../test-fixtures/foreign-browser-harness.ts";
import { approvedReleases } from "./approved-release.ts";
import { buildUnsignedTx, type BuildWallet } from "./build-tx.ts";
import { authenticateDatum, decodeDatumTransaction, serializeDatumTransaction, withDatumWitnesses } from "./datum-witness.ts";
import { compileRelease } from "./release-cli.ts";
import { decodeUTxO, makePublicChainClient, type PublicAPI } from "./public-provider.ts";
import { bytesToHex, hexToBytes } from "./hex.ts";
import { JPG_V2_HASH, plutusAddress } from "./jpg-market.ts";
import { addressFromPaymentStake, scriptAddressFromHash } from "./scripts.ts";
import { jpgValueSourceFromUtxo } from "./jpg-value-ask.ts";
import { planJpgGeneralBatch } from "./jpg-general-batch.ts";
import { parseJpgValueOffer } from "./jpg-value-offer.ts";
import { jpgOwnerCancelBatchIntent } from "./jpg-owner-cancel-batch.ts";

const seed="11".repeat(32),owner=KeyHash.toHex(KeyHash.fromPrivateKey(PrivateKey.fromHex(seed))),walletAddress=addressFromPaymentStake(owner,"77".repeat(28),"mainnet"),authority=KeyHash.toHex(KeyHash.fromPrivateKey(PrivateKey.fromHex("79".repeat(32)))),policy="aa".repeat(28),maximum=0xffffffffffffffffn,c=(...fields:Data.Data[])=>new Data.Constr({index:0n,fields});
const sourceAddress=scriptAddressFromHash(ScriptHash.fromHex(JPG_V2_HASH),"mainnet");let release:ContractRelease,harness:ReturnType<typeof createForeignGoHarness>;const previous=approvedReleases.mainnet;
beforeAll(()=>{release=compileRelease("mainnet","01".repeat(32)+"#0","jpg-c0-existing-offer-group",authority);approvedReleases.mainnet=release;harness=createForeignGoHarness({});},60000);
afterAll(()=>{harness?.cleanup();approvedReleases.mainnet=previous;});
function marker<T>(output:string,prefix:string):T{const line=output.split("\n").find(l=>l.startsWith(prefix));if(!line)throw new Error(output);return JSON.parse(line.slice(prefix.length))as T;}
type Options={mixed?:boolean;inline?:boolean;unpriced?:boolean;reverse?:boolean};
async function environment(options:Options={}){
 const raw:string[]=[],sources:PublicUTxO[]=[];
 for(let i=0;i<2;i++){
  const datum=Data.toCBORHex(c(hexToBytes(owner),options.unpriced&&options.mixed&&i===1?[]:[c(plutusAddress(walletAddress),new Map<Data.Data,Data.Data>([[hexToBytes(policy),c(BigInt(i+1),new Map([[new Uint8Array(),BigInt(i+7)]]))],[new Uint8Array(),c(0n,new Map([[new Uint8Array(),9000000n]]))]]))]));raw.push(datum);
  sources.push({txHash:(i===0&&options.reverse?"87":i===1&&options.reverse?"88":i===0?"88":"87").repeat(32),index:1,address:sourceAddress,lovelace:options.mixed&&i===1?"4000000":String(100000000+i*20000000),assets:options.mixed&&i===1?[{unit:"33".repeat(28)+"44",quantity:"7"},{unit:"ee".repeat(28),quantity:maximum.toString()}]:[],datumType:options.inline&&i===1?"inline":"hash",datum,datumHash:bytesToHex(blake2b(hexToBytes(datum),{dkLen:32}))});
 }
 const rows:PublicUTxO[]=[...sources,{txHash:"a1".repeat(32),index:0,address:walletAddress,lovelace:"100000000",assets:[]},{txHash:"b1".repeat(32),index:0,address:walletAddress,lovelace:"60000000",assets:[]}],evaluated:string[]=[];
 const api={protocol:async()=>protocol,chainContext:async()=>{const slot=Time.unixTimeToSlot(BigInt(Date.now()),mainnet.slotConfig).toString();return{network:"mainnet",slot,blockSlot:slot,unixTimeMs:Date.now().toString()};},script:async()=>({language:"PlutusV2"as const,cbor:deployment.profiles.find(p=>p.id==="jpg-v2-swap")!.cbor}),datum:async({path}:{path:{hash:string}})=>({cbor:sources.find(s=>s.datumHash===path.hash)?.datum as string}),utxos:async({body}:{body:{refs?:Array<{txHash:string;index:number}>;addresses?:string[];address?:string;unit?:string}})=>rows.filter(r=>body.refs?body.refs.some(ref=>ref.txHash===r.txHash&&ref.index===r.index):body.addresses?body.addresses.includes(r.address):body.address?r.address===body.address:r.assets.some(a=>a.unit===body.unit)),evaluate:async({body}:{body:{cbor:string}})=>{const out=await harness.run({cbor:body.cbor,rows,protocol},"TestBrowserScriptEvaluationFixture");evaluated.push(body.cbor);return marker(out,"SCRIPT_EVALUATION:");}};
 const client=makePublicChainClient(api as unknown as PublicAPI,"mainnet"),utxos=sources.map(decodeUTxO),witnesses=sources.map((s,i)=>s.datumType==="hash"?authenticateDatum(raw[i]!,s.datumHash!):undefined),data=utxos.map((u,i)=>jpgValueSourceFromUtxo(u,witnesses[i])),plan=planJpgGeneralBatch(data,walletAddress,await client.getProtocolParameters(),"unlist",[],[walletAddress]);
 const offers:Offer[]=data.slice(0,options.mixed?1:2).map(source=>{const o=parseJpgValueOffer(source);return{id:o.manifest.orderId,utxo:source.sourceRef,chain:"cardano",venue:"jpg-v2",marketProfile:"jpg-v2-swap",marketAddress:sourceAddress,marketOrder:o.manifest,offeror:o.manifest.refundAddress,kind:o.kind,policyId:o.policyId,assetName:o.assetName,amountLovelace:o.price.toString()};});
 let intent=jpgOwnerCancelBatchIntent(offers,options.mixed?plan.items[1]!.order.manifest:undefined);intent={...intent,payouts:plan.presentation.filter(p=>p.label!=="Ask")};
 const wallet:BuildWallet={changeAddress:walletAddress,addresses:[walletAddress]};return{options,client,rows,sources,utxos,witnesses,plan,offers,intent,wallet,evaluated};
}
type Environment=Awaited<ReturnType<typeof environment>>;
const fixture=(e:Environment,built?:{cbor:string;hash:string})=>({release,protocol,rows:e.rows,tip:Number(Time.unixTimeToSlot(BigInt(Date.now()),mainnet.slotConfig)),request:{cbor:built?.cbor??"",bodyHash:built?.hash??"",intent:e.intent,wallet:{changeAddress:walletAddress,addresses:[walletAddress]}},seed:Buffer.from(seed,"hex").toString("base64")});
async function prepare(e:Environment){e.intent=marker(await harness.run(fixture(e),"TestBrowserForeignPreparedFixture"),"PREPARED_INTENT:");return e;}
async function build(e:Environment){return buildUnsignedTx({client:e.client,network:"mainnet",wallet:e.wallet,intent:e.intent});}
describe("existing JPG C0 ADA-offer groups",()=>{
 it.each([{}, {inline:true,reverse:true}, {mixed:true,inline:true}, {mixed:true,unpriced:true,reverse:true}]as Options[])("executes original grouped program and normal private Submit $mixed $unpriced $reverse",async options=>{
  const e=await prepare(await environment(options)),built=await build(e),tx=decodeDatumTransaction(built.cbor);expect(e.evaluated.at(-1)).toBe(built.cbor);expect(tx.body.mint).toBeUndefined();expect(tx.body.requiredSigners?.map(k=>KeyHash.toHex(k))).toEqual([owner]);expect(e.intent.aggroService).toBe(false);expect(e.intent.feeQuote).toBeUndefined();expect(e.intent.payouts.filter(p=>p.label==="Returned to you")).toHaveLength(2);expect(e.intent.payouts.some(p=>p.label==="Ask"||p.label==="Aggro service fee")).toBe(false);
  if(options.mixed)expect(tx.body.outputs.filter(o=>Assets.getByUnit(o.assets,"ee".repeat(28))===maximum)).toHaveLength(1);else expect(tx.body.outputs.every(o=>Assets.getUnits(o.assets).every(unit=>unit==="lovelace"))).toBe(true);
  const result=await harness.run(fixture(e,built),"TestBrowserProducedTransactionFixture");expect(result).toContain("PASS");expect(result).not.toContain("PRIVATE_VALIDATION:");
 },180000);
 it("rejects duplicate/missing/wrong-owner sources and foreign operands before body construction",async()=>{
  const duplicate=await environment();if(duplicate.intent.build?.action!=="cancel-offer")throw new Error();duplicate.intent.build.offers![1]=duplicate.intent.build.offers![0]!;await expect(prepare(duplicate)).rejects.toThrow();
  const wrong=await environment({mixed:true});if(wrong.intent.build?.action!=="cancel-offer")throw new Error();wrong.intent.build.jpgCancelSource!.makerAuthority="33".repeat(28);await expect(prepare(wrong)).rejects.toThrow();
  const missing=await prepare(await environment({mixed:true}));missing.rows.splice(1,1);await expect(build(missing)).rejects.toThrow(/missing|spent/);
  const unrelated=await environment({mixed:true});if(unrelated.intent.build?.action!=="cancel-offer")throw new Error();unrelated.intent.build.offers=[unrelated.intent.build.offer,unrelated.intent.build.offer];await expect(prepare(unrelated)).rejects.toThrow();
 },180000);
 it("rejects balanced per-source refund reuse, source native diversion and altered owner signer in the private body",async()=>{
  const e=await prepare(await environment({mixed:true})),built=await build(e),tx=decodeDatumTransaction(built.cbor),parameters=await e.client.getProtocolParameters(),w=e.witnesses.filter((x):x is NonNullable<typeof x>=>!!x),stranger=addressFromPaymentStake("44".repeat(28),null,"mainnet");
  const bodies=[new TransactionBody.TransactionBody({...tx.body,outputs:tx.body.outputs.map((o,i)=>i===0?new TxOut.TransactionOutput({...o,assets:Assets.merge(o.assets,Assets.fromLovelace(-1n))}):i===1?new TxOut.TransactionOutput({...o,assets:Assets.merge(o.assets,Assets.fromLovelace(1n))}):o)}),new TransactionBody.TransactionBody({...tx.body,outputs:tx.body.outputs.map((o,i)=>i===1?new TxOut.TransactionOutput({...o,address:Address.fromBech32(stranger)}):o)}),new TransactionBody.TransactionBody({...tx.body,requiredSigners:[KeyHash.fromHex("44".repeat(28))]})];
  for(const body of bodies){const changed=withDatumWitnesses(new Transaction.Transaction({...tx,body}),w,parameters),b={cbor:serializeDatumTransaction(changed),hash:TransactionHash.toHex(TransactionBody.toHash(changed.body))};await expect(harness.run(fixture(e,b),"TestBrowserProducedTransactionFixture")).rejects.toThrow();}
 },180000);
});
