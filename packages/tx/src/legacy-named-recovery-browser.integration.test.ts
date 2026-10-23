// @vitest-environment node
import { Address, Assets, Data, KeyHash, Time, Transaction, TransactionBody, TransactionHash, TxOut, mainnet } from "@evolution-sdk/evolution";
import type { ContractRelease, PublicUTxO } from "@aggro/api";
import type { Listing, TxIntent, Venue } from "@aggro/types";
import { blake2b } from "@noble/hashes/blake2.js";
import { afterAll, beforeAll, describe, expect, it, vi } from "vitest";
import deployments from "../test-fixtures/legacy-deployments.json";
import historical from "../test-fixtures/legacy-mainnet-witnesses.json";
import genesisDeployments from "../test-fixtures/genesis-remaining-deployments.json";
import genesisHistorical from "../test-fixtures/genesis-remaining-mainnet.json";
import protocol from "../test-fixtures/mainnet-protocol-2026-10-14.json";
import releases from "../test-fixtures/releases.json";
import { createForeignGoHarness } from "../test-fixtures/foreign-browser-harness.ts";
import { approvedReleases } from "./approved-release.ts";
import { buildUnsignedTx } from "./build-tx.ts";
import { datumWitnessPreimages } from "./datum-witness.ts";
import { bytesToHex, hexToBytes } from "./hex.ts";
import { decodeLegacyMarketDatum, type LegacyMarketProfile } from "./legacy-market.ts";
import { legacyNamedOrder } from "./legacy-named-value.ts";
import { decodeUTxO, makePublicChainClient, type PublicAPI } from "./public-provider.ts";
import { addressFromPaymentStake, paymentKeyHashHex } from "./scripts.ts";

const incidental="00".repeat(28), previous=approvedReleases.mainnet;
let harness:ReturnType<typeof createForeignGoHarness>;
beforeAll(()=>{approvedReleases.mainnet=releases.mainnet as ContractRelease;harness=createForeignGoHarness({});});
afterAll(()=>{harness?.cleanup();approvedReleases.mainnet=previous;vi.useRealTimers();});
function marker<T>(output:string,prefix:string):T{const row=output.split("\n").find(row=>row.startsWith(prefix));if(!row)throw new Error(output);return JSON.parse(row.slice(prefix.length)) as T;}
function source(profile:LegacyMarketProfile,invalid:boolean,incidentalAssets=true):PublicUTxO{
 const original=[...historical.witnesses,...genesisHistorical.transactions].find(r=>r.profile===profile)!;
 const datum=Data.fromCBORHex(original.datumCbor) as Data.Constr,fields=[...datum.fields];
 if(invalid){if(profile==="jpg-legacy-buysell"){fields[1]=0xffffffffffffffffn;fields[5]=1000n;}else{fields[2]=0xffffffffffffffffn;fields[4]=1n;}}
 const raw=Data.toCBORHex(new Data.Constr({index:datum.index,fields}));
 return{...original.source,txHash:"cc".repeat(32),assets:[...original.source.assets,...(incidentalAssets?[{unit:incidental,quantity:"18446744073709551615"}]:[])],datumType:"hash",datum:raw,datumHash:bytesToHex(blake2b(hexToBytes(raw),{dkLen:32}))};
}
describe("named legacy owner recovery is independent of buy arithmetic",()=>{
 it.each(["jpg-legacy-buysell","genesis-v1","genesis-v2","genesis-v3","genesis-v4"] as const)("recovers %s complete incidental source through exact program and private Validate-only",async profile=>{
  vi.useFakeTimers({toFake:["Date"]});vi.setSystemTime(new Date("2026-10-21T00:00:00Z"));
  const row=source(profile,true),datum=decodeLegacyMarketDatum(row.datum!,profile)!,parsed=legacyNamedOrder(decodeUTxO(row),row.datum!,datum);
  expect(parsed.recoveryOnly).toBe(true);expect(parsed.manifest.offered).toEqual([]);expect(parsed.manifest.obligations).toEqual([]);
  const ownerAddress=addressFromPaymentStake(datum.owner,"77".repeat(28),"mainnet"),wallet={changeAddress:ownerAddress,addresses:[ownerAddress]},slot=Time.unixTimeToSlot(BigInt(Date.now()),mainnet.slotConfig);
  const rows:PublicUTxO[]=[row,{txHash:"aa".repeat(32),index:0,address:ownerAddress,lovelace:"500000000",assets:[]},{txHash:"bb".repeat(32),index:0,address:ownerAddress,lovelace:"50000000",assets:[]}];
  const asset=row.assets[0]!,venue:Venue=profile.startsWith("genesis-")?"genesishouse":"jpg-v2";
  const listing:Listing={id:parsed.manifest.orderId,chain:"cardano",venue,marketProfile:profile,marketAddress:row.address,marketOwnerKey:datum.owner,marketOrder:parsed.manifest,recoveryOnly:true,utxo:{txHash:row.txHash,index:row.index},seller:addressFromPaymentStake(datum.owner,null,"mainnet"),priceLovelace:"0",name:"Existing source recovery",image:"",asset:{unit:asset.unit,policyId:asset.unit.slice(0,56),assetName:asset.unit.slice(56),quantity:"1"},collectionPolicyId:asset.unit.slice(0,56)};
  const intent:TxIntent={kind:"unlist",chain:"cardano",venue,aggroService:false,description:"Recover existing complete source",notes:[],payouts:[],build:{action:"unlist",listings:[listing]}};
  const fixture=(intent:TxIntent,built?:{cbor:string;hash:string})=>({release:releases.mainnet,request:{intent,wallet,cbor:built?.cbor??"",bodyHash:built?.hash??""},rows,protocol,tip:Number(slot),validateOnly:true});
  const prepared=marker<TxIntent>(await harness.run(fixture(intent),"TestBrowserForeignPreparedFixture"),"PREPARED_INTENT:");
  if(prepared.build?.action!=="unlist")throw new Error("Expected recovery.");
  expect(prepared.build.listings[0]!.marketOrder?.source.value.assets).toEqual(parsed.manifest.source.value.assets);expect(prepared.build.listings[0]!.recoveryOnly).toBe(true);
  const evaluations:string[]=[];
  const api={protocol:async()=>protocol,chainContext:async()=>({network:"mainnet",unixTimeMs:Date.now().toString(),slot:slot.toString(),blockSlot:slot.toString()}),script:async()=>({cbor:[...deployments.profiles,...genesisDeployments.profiles].find(d=>d.id===profile)!.cbor,language:"PlutusV1"}),datum:async()=>({cbor:row.datum!}),utxos:async({body}:{body:{refs?:Array<{txHash:string;index:number}>;address?:string;addresses?:string[]}})=>rows.filter(r=>body.refs?body.refs.some(ref=>ref.txHash===r.txHash&&ref.index===r.index):body.address?r.address===body.address:body.addresses?body.addresses.includes(r.address):true),evaluate:async({body}:{body:{cbor:string}})=>{evaluations.push(body.cbor);return marker<Array<{tag:"spend";index:number;memory:string;cpu:string}>>(await harness.run({cbor:body.cbor,rows,protocol},"TestBrowserScriptEvaluationFixture"),"SCRIPT_EVALUATION:");}};
  const client=makePublicChainClient(api as unknown as PublicAPI,"mainnet"),built=await buildUnsignedTx({intent:prepared,wallet,client,network:"mainnet"}),tx=Transaction.fromCBORHex(built.cbor);
  expect(evaluations.at(-1)).toBe(built.cbor);expect(datumWitnessPreimages(built.cbor)).toEqual([row.datum]);expect(tx.body.mint).toBeUndefined();expect(tx.body.requiredSigners?.map(key=>KeyHash.toHex(key))).toEqual([datum.owner]);
  const refund=tx.body.outputs[0]!;expect(Address.toBech32(refund.address)).toBe(ownerAddress);expect(Assets.lovelaceOf(refund.assets)).toBeGreaterThanOrEqual(BigInt(row.lovelace));
  for(const a of row.assets)expect(Assets.getByUnit(refund.assets,a.unit)).toBe(BigInt(a.quantity));
  expect(await harness.run(fixture(prepared,built),"TestBrowserProducedTransactionFixture")).toContain("PRIVATE_VALIDATION:");
  const wrong=addressFromPaymentStake("99".repeat(28),null,"mainnet"),body=new TransactionBody.TransactionBody({...tx.body,outputs:tx.body.outputs.map((o,i)=>i===0?new TxOut.TransactionOutput({...o,address:Address.fromBech32(wrong)}):o)}),changed=new Transaction.Transaction({...tx,body});
  await expect(harness.run(fixture(prepared,{cbor:Transaction.toCBORHex(changed),hash:TransactionHash.toHex(TransactionBody.toHash(body))}),"TestBrowserProducedTransactionFixture")).rejects.toThrow(/settlement|recipient|recovery|foreign/i);
  const buy:TxIntent={...prepared,kind:"buy",aggroService:true,build:{action:"buy",listings:prepared.build.listings}};
  await expect(harness.run(fixture(buy),"TestBrowserForeignPreparedFixture")).rejects.toThrow(/recovery/i);
  expect(paymentKeyHashHex(Address.toBech32(refund.address))).toBe(datum.owner);
 },180000);
 it.each(["jpg-legacy-buysell","genesis-v1","genesis-v2","genesis-v3","genesis-v4"] as const)("retains %s valid named sale obligations and existing pure-NFT behavior",profile=>{
  const row=source(profile,false),d=decodeLegacyMarketDatum(row.datum!,profile)!,order=legacyNamedOrder(decodeUTxO(row),row.datum!,d);
  expect(order.recoveryOnly).toBe(false);expect(order.manifest.offered).toEqual([row.assets[0]]);expect(order.manifest.obligations.length).toBeGreaterThan(0);
  const pure=source(profile,false,false);expect(legacyNamedOrder(decodeUTxO(pure),pure.datum!,decodeLegacyMarketDatum(pure.datum!,profile)!).recoveryOnly).toBe(false);
  const invalidPure=source(profile,true,false);expect(()=>legacyNamedOrder(decodeUTxO(invalidPure),invalidPure.datum!,decodeLegacyMarketDatum(invalidPure.datum!,profile)!)).toThrow();
 });
});
