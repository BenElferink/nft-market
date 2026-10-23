// @vitest-environment node
import { Address, Assets, Data, DatumHash, KeyHash, PrivateKey, ScriptHash, Time, Transaction, TransactionBody, TxOut, mainnet } from "@evolution-sdk/evolution";
import type { ContractRelease, PublicUTxO } from "@aggro/api";
import type { Listing, TxIntent } from "@aggro/types";
import { afterAll, beforeAll, describe, expect, it } from "vitest";
import programs from "../test-fixtures/jpg-deployments.json";
import protocol from "../test-fixtures/mainnet-protocol-2026-10-14.json";
import { createForeignGoHarness } from "../test-fixtures/foreign-browser-harness.ts";
import { approvedReleases } from "./approved-release.ts";
import { compileRelease } from "./release-cli.ts";
import { buildUnsignedTx, type BuildWallet } from "./build-tx.ts";
import { makePublicChainClient, decodeUTxO, type PublicAPI } from "./public-provider.ts";
import { parseJpgGeneralValue } from "./jpg-general-value.ts";
import { jpgValueSourceFromUtxo } from "./jpg-value-ask.ts";
import { authenticateDatum, decodeDatumTransaction, serializeDatumTransaction } from "./datum-witness.ts";
import { addressFromPaymentStake, scriptAddressFromHash } from "./scripts.ts";
import { bytesToHex, hexToBytes } from "./hex.ts";
import { plutusAddress, JPG_V2_HASH } from "./jpg-market.ts";
import { parseAskDatum, registryDatum } from "./plutus-data.ts";
import { aggroServiceFee } from "./fees.ts";
import { blake2b } from "@noble/hashes/blake2.js";
import { transactionBodyBytes } from "./cbor-slices.ts";
import { databaseBackedIntegrationEnabled } from "./integration-prerequisites.ts";

const actor=KeyHash.toHex(KeyHash.fromPrivateKey(PrivateKey.fromHex("11".repeat(32)))), authority=KeyHash.toHex(KeyHash.fromPrivateKey(PrivateKey.fromHex("79".repeat(32)))), walletAddress=addressFromPaymentStake(actor,"22".repeat(28),"mainnet"), policy="ab".repeat(28), units=[policy+"41",policy+"42"], incidental="ee".repeat(28), reference="ff".repeat(28)+"000643b042", hasDB=databaseBackedIntegrationEnabled();
const c=(...fields:Data.Data[])=>new Data.Constr({index:0n,fields});
let release:ContractRelease,harness:ReturnType<typeof createForeignGoHarness>;const original=approvedReleases.mainnet;
beforeAll(()=>{release=compileRelease("mainnet","01".repeat(32)+"#0","explicit-migration-candidate",authority);approvedReleases.mainnet=release;harness=createForeignGoHarness({});});
afterAll(()=>{approvedReleases.mainnet=original;harness?.cleanup();});
function environment(){
 const value=new Map<Data.Data,Data.Data>([[new Uint8Array(),c(0n,new Map([[new Uint8Array(),12000000n]]))]]),raw=Data.toCBORHex(c(hexToBytes(actor),[c(plutusAddress(walletAddress),value)])),hash=DatumHash.toHex(Data.toDatumHash(c(hexToBytes(actor),[c(plutusAddress(walletAddress),value)])));
 const source:PublicUTxO={txHash:"cc".repeat(32),index:0,address:scriptAddressFromHash(ScriptHash.fromHex(JPG_V2_HASH),"mainnet"),lovelace:"3000000",assets:[...units.map(unit=>({unit,quantity:"1"})),{unit:incidental,quantity:"18446744073709551615"},{unit:reference,quantity:"1"}],datumType:"hash",datumHash:hash,datum:raw};
 const manifest=parseJpgGeneralValue(jpgValueSourceFromUtxo(decodeUTxO(source),authenticateDatum(raw,hash))).manifest;
 const listing:Listing={id:"jpg-v2:"+source.txHash+"#0",venue:"jpg-v2",chain:"cardano",marketProfile:"jpg-v2-swap",marketAddress:source.address,marketOwnerKey:actor,seller:walletAddress,utxo:{txHash:source.txHash,index:0},asset:{policyId:policy,assetName:"41",unit:units[0]!,quantity:"1"},collectionPolicyId:policy,name:"Complete owner source",image:"",priceLovelace:"12000000",marketOrder:manifest};
 let intent:TxIntent={kind:"migrate",venue:"jpg-v2",chain:"cardano",description:"Explicit two-NFT Aggro migration",aggroService:true,payouts:[],notes:[],build:{action:"migrate",listing,items:units.map((unit,i)=>({unit,quantity:"1",priceLovelace:i===0?"17000000":"29000000"}))}};
 const rows:PublicUTxO[]=[source,...["aa","bb","dd"].map(tx=>({txHash:tx.repeat(32),index:0,address:walletAddress,lovelace:"100000000",assets:[]})),{txHash:"ef".repeat(32),index:0,address:release.scripts.registry.address,lovelace:"3000000",assets:[{unit:release.scripts.registry.hash+policy,quantity:"1"}],datumType:"inline",datum:Data.toCBORHex(registryDatum({policyId:policy,ownerVkh:actor,ownerStake:null,royaltyBps:0n,metadataHash:"99".repeat(32)}))}];
 // The fixture provider follows the same fresh clock as chainContext and the quote.
 const fixture=(built?:{cbor:string;hash:string})=>({release,protocol,rows,tip:Number(Time.unixTimeToSlot(BigInt(Date.now()),mainnet.slotConfig)),loyalty:true,validateOnly:true,request:{cbor:built?.cbor??"",bodyHash:built?.hash??"",intent,wallet:{changeAddress:walletAddress,addresses:[walletAddress]}}});
 const api={protocol:async()=>protocol,chainContext:async()=>{const now=BigInt(Date.now()), current=Time.unixTimeToSlot(now,mainnet.slotConfig);return{network:"mainnet",slot:current.toString(),blockSlot:current.toString(),unixTimeMs:now.toString()}},utxos:async({body}:{body:{unit?:string;refs?:Array<{txHash:string;index:number}>;address?:string;addresses?:string[]}})=>rows.filter(r=>body.unit?r.assets.some(a=>a.unit===body.unit):body.refs?body.refs.some(ref=>ref.txHash===r.txHash&&ref.index===r.index):body.address?r.address===body.address:body.addresses?.includes(r.address)),datum:async()=>({cbor:raw}),script:async()=>({language:"PlutusV2",cbor:programs.profiles.find(p=>p.id==="jpg-v2-swap")!.cbor}),evaluate:async({body}:{body:{cbor:string}})=>{const out=await harness.run({cbor:body.cbor,rows,protocol},"TestBrowserScriptEvaluationFixture"),line=out.split("\n").find(l=>l.startsWith("SCRIPT_EVALUATION:"));if(!line)throw new Error(out);return JSON.parse(line.slice("SCRIPT_EVALUATION:".length));}};
 return{rows,source,listing,fixture,client:makePublicChainClient(api as unknown as PublicAPI,"mainnet"),get intent(){return intent;},set intent(value:TxIntent){intent=value;},wallet:{changeAddress:walletAddress,addresses:[walletAddress]}};
}
type Environment=ReturnType<typeof environment>;
async function prepare(e:Environment){const out=await harness.run(e.fixture(),"TestBrowserForeignPreparedFixture"),line=out.split("\n").find(l=>l.startsWith("PREPARED_INTENT:"));if(!line)throw new Error(out);e.intent=JSON.parse(line.slice("PREPARED_INTENT:".length)) as TxIntent;return e;}
async function build(e:Environment){const feeQuote:NonNullable<BuildWallet["feeQuote"]>={id:"local-migration-quote",programId:"migration",network:"mainnet",releaseId:release.id,changeAddress:walletAddress,action:"migrate",assetCount:2,confirmedCount:0,tier:0,serviceLovelace:aggroServiceFee(2).toString(),identityVerified:false,feeAuthorizationKeyHash:authority,expiresAt:new Date(Date.now()+300000).toISOString(),expiresAtSlot:(Time.unixTimeToSlot(BigInt(Date.now()),mainnet.slotConfig)+300n).toString()};return buildUnsignedTx({intent:{...e.intent,feeQuote},wallet:e.wallet,network:"mainnet",client:e.client});}

describe("explicit source basket to separately priced Aggro listings",()=>{
 it("builds two chosen-price asks and returns all incidental/ref assets and source ADA",async()=>{const e=await prepare(environment()),built=await build(e),tx=decodeDatumTransaction(built.cbor),asks=tx.body.outputs.filter(o=>Address.toBech32(o.address)===release.scripts.ask.address);expect(asks).toHaveLength(2);expect(asks.map(o=>o.datumOption?._tag==="InlineDatum"?parseAskDatum(o.datumOption.data)?.price.toString():null)).toEqual(["17000000","29000000"]);const refund=tx.body.outputs.find(o=>Address.toBech32(o.address)===walletAddress&&Assets.getByUnit(o.assets,incidental)===0xffffffffffffffffn)!;expect(Assets.lovelaceOf(refund.assets)).toBeGreaterThanOrEqual(3000000n);expect(Assets.getByUnit(refund.assets,reference)).toBe(1n);expect(tx.body.mint).toBeUndefined();expect(e.intent.build?.action==="migrate"&&e.intent.build.items?.map(i=>i.maxRoyaltyBps)).toEqual(["0","0"]);},180000);
 it.skipIf(!hasDB)("validates the final body with a normal two-creation fee quote",async()=>{const e=await prepare(environment()),built=await build(e);expect(await harness.run(e.fixture(built),"TestBrowserProducedTransactionFixture")).toContain("PRIVATE_VALIDATION:");},180000);
 it.each(["fungible","reference","duplicate","missing-price","ambiguous-live-unit"])("rejects %s target before building",async scenario=>{const e=environment();if(e.intent.build?.action!=="migrate")throw new Error("fixture");const items=e.intent.build.items!;if(scenario==="fungible")items[0]!.unit=incidental;if(scenario==="reference")items[0]!.unit=reference;if(scenario==="duplicate")items[1]!.unit=items[0]!.unit;if(scenario==="missing-price")items[0]!.priceLovelace="0";if(scenario==="ambiguous-live-unit")e.rows.push({txHash:"fa".repeat(32),index:0,address:walletAddress,lovelace:"2000000",assets:[{unit:units[0]!,quantity:"1"}]});await expect(prepare(e)).rejects.toThrow();},180000);
 it("rejects changed royalty ceilings or source allocation after preparation",async()=>{const e=await prepare(environment());if(e.intent.build?.action!=="migrate")throw new Error("fixture");e.intent.build.items![0]!.maxRoyaltyBps="500";await expect(build(e)).rejects.toThrow(/royalty/);e.intent.build.items![0]!.maxRoyaltyBps="0";e.intent.build.migrationOrder!.sourceAllocations![2]!.value.assets![0]!.quantity="1";await expect(build(e)).rejects.toThrow(/allocation/);},180000);
 it.skipIf(!hasDB)("privately rejects conserving native refund redirection",async()=>{const e=await prepare(environment()),built=await build(e),tx=decodeDatumTransaction(built.cbor),outputs=tx.body.outputs.map(o=>Assets.getByUnit(o.assets,incidental)>0n?new TxOut.TransactionOutput({...o,address:Address.fromBech32(addressFromPaymentStake("55".repeat(28),null,"mainnet"))}):o),changed=new Transaction.Transaction({...tx,body:new TransactionBody.TransactionBody({...tx.body,outputs})});const cbor=serializeDatumTransaction(changed),hash=bytesToHex(blake2b(transactionBodyBytes(cbor),{dkLen:32}));await expect(harness.run(e.fixture({cbor,hash}),"TestBrowserProducedTransactionFixture")).rejects.toThrow();},180000);
});
