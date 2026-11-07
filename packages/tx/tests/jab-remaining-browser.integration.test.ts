// @vitest-environment node
import {breakdownLines} from "../../../apps/web/src/components/fee-breakdown";
import {execFile} from "node:child_process";
import {mkdtempSync,rmSync,writeFileSync} from "node:fs";
import {tmpdir} from "node:os";
import path from "node:path";
import {promisify} from "node:util";
import {Address,Assets,Data,KeyHash,PrivateKey,ScriptHash,Time,Transaction,TransactionBody,TransactionHash,TxOut,mainnet} from "@evolution-sdk/evolution";
import {blake2b} from "@noble/hashes/blake2.js";
import type {ContractRelease,PublicUTxO} from "@aggro/api";
import type {Listing,Offer,TxIntent} from "@aggro/types";
import {afterAll,beforeAll,describe,it,expect,vi} from "vitest";
import legacy from "../test-fixtures/jab-legacy-deployment.json";
import deployments from "../test-fixtures/jab-recovery-deployments.json";
import protocol from "../test-fixtures/mainnet-protocol-2026-10-14.json";
import {approvedReleases} from "../src/approved-release.ts";
import {buildUnsignedTx,type BuildWallet} from "../src/build-tx.ts";
import {authenticateDatum,decodeDatumTransaction,serializeDatumTransaction} from "../src/datum-witness.ts";
import {jabAddressData,jabAddressFromBech32,jabAddressToBech32} from "../src/jab-market.ts";
import {jabLegacySourceFromUtxo} from "../src/jab-legacy-settlement.ts";
import {jabLegacySourceManifest} from "../src/jab-remaining-value.ts";
import {planJabLegacyPurchase} from "../src/jab-legacy.ts";
import {legacyFeeReceipt} from "../src/legacy-fee-authorization.ts";
import {bytesToHex,hexToBytes} from "../src/hex.ts";
import {decodeUTxO,makePublicChainClient,type PublicAPI} from "../src/public-provider.ts";
import {compileRelease} from "../src/release-cli.ts";
import {addressFromPaymentStake,scriptAddressFromHash} from "../src/scripts.ts";
import {databaseBackedIntegrationEnabled} from "../src/integration-prerequisites.ts";
const exec=promisify(execFile),seed="11".repeat(32),actorKey=KeyHash.toHex(KeyHash.fromPrivateKey(PrivateKey.fromHex(seed))),actor=addressFromPaymentStake(actorKey,"22".repeat(28),"mainnet"),owner="33".repeat(28),seller=addressFromPaymentStake(owner,"44".repeat(28),"mainnet"),royaltyKey="55".repeat(28),authority=KeyHash.toHex(KeyHash.fromPrivateKey(PrivateKey.fromHex("79".repeat(32)))),incidental="99".repeat(28),hasDB=databaseBackedIntegrationEnabled();
const c=(...fields:Data.Data[])=>new Data.Constr({index:0n,fields}),none=()=>new Data.Constr({index:1n,fields:[]});
let release:ContractRelease,directory:string,compiled:Promise<void>|undefined,next=0;const original=approvedReleases.mainnet;
beforeAll(()=>{release=compileRelease("mainnet","01".repeat(32)+"#0","job-remaining-candidate",authority);approvedReleases.mainnet=release;directory=mkdtempSync(path.join(tmpdir(),"job-remaining-runtime-"));});afterAll(()=>{approvedReleases.mainnet=original;if(directory)rmSync(directory,{recursive:true,force:true});});
async function run(fixture: object, test: string) {
    const backend = path.resolve(import.meta.dirname, "../../../backend"), binary = path.join(directory, "transactions.test");
    compiled ??= exec(process.env.GO_TEST_BINARY ?? "go", ["test", "-c", "-p=2", "-o", binary, "./internal/transactions"], { cwd: backend, env: { ...process.env, GOMAXPROCS: "2" }, timeout: 90000, maxBuffer: 4 * 1024 * 1024 }).then(() => undefined);
    await compiled;
    const file = path.join(directory, `fixture-${next++}.json`);
    writeFileSync(file, JSON.stringify(fixture));
    try {
        return (await exec(binary, ["-test.run", `^${test}$`, "-test.v", "-test.count=1"], { cwd: backend, env: { ...process.env, NFT_MARKET_PRIVATE_BROWSER_FIXTURE: file, GOMAXPROCS: "2" }, timeout: 90000, maxBuffer: 4 * 1024 * 1024 })).stdout;
    }
    catch (error) {
        const e = error as {
            stdout?: string;
            stderr?: string;
        };
        throw new Error(`Actual JOB remaining fixture failed: ${e.stdout ?? String(error)}\n${e.stderr ?? ""}`);
    }
    finally {
        rmSync(file, { force: true });
    }
}

type Options={profile?:"jab-legacy"|"jab-instant-buy"|"jab-offer";pointer?:boolean;maximum?:boolean;emptyName?:boolean;selfRoyalty?:boolean;incidental?:boolean;sourcePointer?:boolean;highMinimum?:boolean;price?:string};
async function environment(options:Options={}){
 const parameters={...protocol,...(options.highMinimum?{coinsPerUtxoByte:(BigInt(protocol.coinsPerUtxoByte)*2n).toString()}: {})},price=BigInt(options.price??"100000000");
 const profile=options.profile??"jab-legacy",isOffer=profile==="jab-offer",pointer={slot:0xffffffff,txIndex:0xffff,certIndex:0xffff};
 const ownerAddress=options.pointer?jabAddressToBech32({payment:{kind:"key",hash:owner},stake:null,pointer}):seller;
 const royaltyAddress=options.selfRoyalty?ownerAddress:jabAddressToBech32({payment:{kind:"key",hash:royaltyKey},stake:null,...(options.pointer?{pointer:{slot:2498243,txIndex:27,certIndex:3}}:{})});
 const ownerData=jabAddressData(jabAddressFromBech32(ownerAddress)),royaltyData=jabAddressData(jabAddressFromBech32(royaltyAddress)),unit="aa".repeat(28)+(options.emptyName?"":"42"),asset=c(hexToBytes(unit.slice(0,56)),unit.slice(56)?hexToBytes(unit.slice(56)):new Uint8Array()),withdraw=c(royaltyData);
 const datum=profile==="jab-legacy"?c(ownerData,price,asset,c(c(500n,royaltyData))):c(ownerData,withdraw,none(),100000000n,...(isOffer?[c(asset)]:[]),c(c(500n,withdraw)));
 const raw=Data.toCBORHex(datum),hash=bytesToHex(blake2b(hexToBytes(raw),{dkLen:32})),deployment=profile==="jab-legacy"?legacy:deployments.profiles.find(p=>p.profile===profile)!;
 const source:PublicUTxO={txHash:"cc".repeat(32),index:0,address:options.sourcePointer?jabAddressToBech32({payment:{kind:"script",hash:deployment.paymentHash},stake:null,pointer}):scriptAddressFromHash(ScriptHash.fromHex(deployment.paymentHash),"mainnet"),lovelace:isOffer?"100000000":"2000000",assets:isOffer?[]:[{unit,quantity:"1"},...(options.incidental===false?[]:[{unit:incidental,quantity:options.maximum?"18446744073709551615":"7"}])],datumType:"hash",datum:raw,datumHash:hash};
 if(profile!=="jab-legacy"&&!isOffer&&options.incidental!==true)source.assets=source.assets.slice(0,1);
 const rows:PublicUTxO[]=[source,{txHash:"a1".repeat(32),index:0,address:actor,lovelace:"800000000",assets:isOffer?[{unit,quantity:"1"}]:[]},{txHash:"b1".repeat(32),index:0,address:actor,lovelace:"50000000",assets:[]},{txHash:"b2".repeat(32),index:0,address:actor,lovelace:"60000000",assets:[]}];
 const common={id:"job-remaining:"+source.txHash+"#0",venue:"jamonbread" as const,chain:"cardano" as const,utxo:{txHash:source.txHash,index:0},marketProfile:profile,marketAddress:source.address,marketOwnerKey:owner};
 const listing:Listing={...common,asset:{unit,policyId:unit.slice(0,56),assetName:unit.slice(56),quantity:"1"},collectionPolicyId:unit.slice(0,56),seller:ownerAddress,priceLovelace:price.toString(),name:"Named JOB NFT",image:""};
 if(profile==="jab-legacy"&&source.assets.length>1){const u=decodeUTxO(source),w=authenticateDatum(raw,hash),p=planJabLegacyPurchase(jabLegacySourceFromUtxo(u,w,"mainnet"));listing.marketOrder=jabLegacySourceManifest(u,raw,p);}
 const offer:Offer={...common,kind:"asset",policyId:unit.slice(0,56),assetName:unit.slice(56),offeror:ownerAddress,amountLovelace:"100000000"};
 const action=isOffer?"accept-offer" as const:"buy" as const,intent:TxIntent={kind:action,chain:"cardano",venue:"jamonbread",aggroService:!isOffer,description:"Review exact JOB complete refund and full pointer recipients",notes:[],payouts:isOffer?[]:[{address:release.serviceAddress,lovelace:"5000000",label:"Aggro service fee",side:"debit"}],build:isOffer?{action:"accept-offer",offer,assetUnit:unit}:{action:"buy",listings:[listing]}};
 const wallet:BuildWallet={changeAddress:actor,addresses:[actor]};if(!isOffer)wallet.feeQuote={id:"job-remaining-local",programId:"browser-program",network:"mainnet",releaseId:release.id,changeAddress:actor,action:"buy",assetCount:1,confirmedCount:0,tier:0,serviceLovelace:"5000000",identityVerified:false,feeAuthorizationKeyHash:authority,expiresAt:new Date(Date.now()+300000).toISOString(),expiresAtSlot:(Time.unixTimeToSlot(BigInt(Date.now()),mainnet.slotConfig)+300n).toString()};
 const evaluated:string[]=[],api={protocol:async()=>parameters,chainContext:async()=>{const now=Date.now(),slot=Time.unixTimeToSlot(BigInt(now),mainnet.slotConfig).toString();return {network:"mainnet",slot,blockSlot:slot,unixTimeMs:now.toString()};},script:async()=>({language:profile==="jab-legacy"?"PlutusV1" as const:"PlutusV2" as const,cbor:deployment.cbor}),datum:async()=>({cbor:raw}),utxos:async({body}:{body:{refs?:Array<{txHash:string;index:number}>;address?:string;addresses?:string[];unit?:string}})=>rows.filter(r=>body.refs?body.refs.some(q=>q.txHash===r.txHash&&q.index===r.index):body.addresses?body.addresses.includes(r.address):body.address?r.address===body.address:r.assets.some(a=>a.unit===body.unit)),evaluate:async({body}:{body:{cbor:string}})=>{const result=await run({cbor:body.cbor,rows,protocol:parameters},"TestBrowserScriptEvaluationFixture"),line=result.split("\n").find(l=>l.startsWith("SCRIPT_EVALUATION:"));if(!line)throw new Error(result);evaluated.push(body.cbor);return JSON.parse(line.slice("SCRIPT_EVALUATION:".length));}};
 return {options,profile,parameters,rows,source,unit,ownerAddress,royaltyAddress,listing,offer,intent,wallet,client:makePublicChainClient(api as unknown as PublicAPI,"mainnet"),evaluated};
}
type Environment=Awaited<ReturnType<typeof environment>>;
function fixture(e:Environment,built?:{cbor:string;hash:string},loyalty=false){return {release,protocol:e.parameters,rows:e.rows,tip:Number(Time.unixTimeToSlot(BigInt(Date.now()),mainnet.slotConfig)),seed:Buffer.from(seed,"hex").toString("base64"),loyalty,request:{cbor:built?.cbor??"",bodyHash:built?.hash??"",intent:e.intent,wallet:{changeAddress:actor,addresses:[actor]}}};}
async function build(e:Environment){const output=await run(fixture(e),"TestBrowserForeignPreparedFixture"),line=output.split("\n").find(l=>l.startsWith("PREPARED_INTENT:"));if(!line)throw new Error(output);e.intent=JSON.parse(line.slice("PREPARED_INTENT:".length));return buildUnsignedTx({intent:{...e.intent,...(e.wallet.feeQuote?{feeQuote:e.wallet.feeQuote}:{})},wallet:e.wallet,network:"mainnet",client:e.client});}
const cases:Options[]=[{},{maximum:true,emptyName:true},{pointer:true},{pointer:true,selfRoyalty:true},{profile:"jab-instant-buy",pointer:true},{profile:"jab-offer",pointer:true},{pointer:true,sourcePointer:true},{profile:"jab-instant-buy",pointer:true,sourcePointer:true},{pointer:true,incidental:false},{pointer:true,price:"1",highMinimum:true}];
describe("remaining JOB original program and private boundaries",()=>{
 it("keeps the fixture chain clock coherent across a slot boundary",async()=>{
  const e=await environment(),time=Date.UTC(2026,10,7,12,0,0,999);
  let reads=0;
  const clock=vi.spyOn(Date,"now").mockImplementation(()=>time+(reads++===0?0:1));
  try{expect(await e.client.getCurrentTime!()).toBe(BigInt(time));}
  finally{clock.mockRestore();}
 });
 it.each(cases)("balances exact source/refund and full address $profile $pointer $maximum $selfRoyalty",async options=>{const e=await environment(options),built=await build(e),tx=decodeDatumTransaction(built.cbor);expect(e.evaluated.at(-1)).toBe(built.cbor);if(e.profile==="jab-legacy"){const refunds=tx.body.outputs.filter(o=>Address.toBech32(o.address)===e.ownerAddress);expect(refunds).toHaveLength(1);if(e.source.assets.length>1){expect(Assets.getByUnit(refunds[0]!.assets,incidental)).toBe(BigInt(e.source.assets[1]!.quantity));expect(e.intent.payouts.find(p=>p.label==="Native escrow returned to owner")?.assets).toEqual([e.source.assets[1]]);}else expect(e.intent.payouts.find(p=>p.label==="Native escrow returned to owner")).toBeUndefined();const receipt=legacyFeeReceipt(authority,e.source);expect(tx.body.outputs.filter(o=>Assets.getByUnit(o.assets,e.unit)===1n&&Assets.getByUnit(o.assets,receipt.unit)===1n)).toHaveLength(1);expect(tx.body.requiredSigners).toHaveLength(1);const build=e.intent.build;if(build?.action!=="buy")throw new Error("buy absent");const terms=build.listings[0]!.marketTerms!;const actualMin=BigInt(e.intent.payouts.find(p=>p.label==="Additional output funding")?.lovelace??"0"),expected=BigInt(options.price??"100000000")+actualMin+BigInt(terms.nftDepositLovelace)+5000000n;expect(breakdownLines(e.intent).total).toBe(expected);expect(breakdownLines(e.intent,tx.body.fee.toString()).total).toBe(expected+tx.body.fee);if(e.source.assets.length>1)expect(e.intent.build?.action==="buy"&&e.intent.build.listings[0]?.marketOrder?.offered).toEqual([{unit:e.unit,quantity:"1"}]);if(options.highMinimum){expect(e.intent.build?.action==="buy"&&e.intent.build.listings[0]?.priceLovelace).toBe("1");expect(e.intent.payouts.find(p=>p.label==="Seller")?.lovelace).toBe("1");expect(BigInt(e.intent.payouts.find(p=>p.label==="Additional output funding")?.lovelace??"0")).toBeGreaterThan(0n);expect(e.intent.payouts.find(p=>p.label==="Source escrow returned to owner")?.side).toBe("info");}}else if(e.profile==="jab-offer")expect(await run({...fixture(e,built),validateOnly:true},"TestBrowserProducedTransactionFixture")).toContain("PRIVATE_VALIDATION:");},180000);
 it.skipIf(!hasDB).each(cases)("normal quote/private authorizer/SQL $profile $pointer $maximum $selfRoyalty",async options=>{const e=await environment(options),built=await build(e);const result=await run(fixture(e,built,e.profile!=="jab-offer"),"TestBrowserProducedTransactionFixture");expect(result).toContain(e.profile==="jab-legacy"?"LEGACY_AUTHORIZATION:":"PASS");},180000);
 it.skipIf(!hasDB)("rejects conserved incidental diversion, dropped source manifest and full pointer payout mutation",async()=>{const e=await environment({pointer:true}),built=await build(e),tx=decodeDatumTransaction(built.cbor),sellerIndex=tx.body.outputs.findIndex(o=>Address.toBech32(o.address)===e.ownerAddress),buyerIndex=tx.body.outputs.findIndex(o=>Assets.getByUnit(o.assets,e.unit)===1n);if(sellerIndex<0||buyerIndex<0)throw new Error("outputs absent");const outputs=tx.body.outputs.map((o,i)=>i===sellerIndex?new TxOut.TransactionOutput({...o,assets:Assets.merge(o.assets,Assets.fromHexStrings(incidental,"",-1n))}):i===buyerIndex?new TxOut.TransactionOutput({...o,assets:Assets.merge(o.assets,Assets.fromHexStrings(incidental,"",1n))}):o),body=new TransactionBody.TransactionBody({...tx.body,outputs}),bad=new Transaction.Transaction({...tx,body});await expect(run({...fixture(e,{cbor:serializeDatumTransaction(bad),hash:TransactionHash.toHex(TransactionBody.toHash(body))},true),validateOnly:true},"TestBrowserProducedTransactionFixture")).rejects.toThrow();const wrong=tx.body.outputs.map((o,i)=>i===sellerIndex?new TxOut.TransactionOutput({...o,address:Address.fromBech32(jabAddressToBech32({payment:{kind:"key",hash:owner},stake:null,pointer:{slot:0xfffffffe,txIndex:0xffff,certIndex:0xffff}}))}):o),wrongBody=new TransactionBody.TransactionBody({...tx.body,outputs:wrong}),wrongTx=new Transaction.Transaction({...tx,body:wrongBody}),wrongBuilt={cbor:serializeDatumTransaction(wrongTx),hash:TransactionHash.toHex(TransactionBody.toHash(wrongBody))};await expect(run({...fixture(e,wrongBuilt,true),validateOnly:true},"TestBrowserProducedTransactionFixture")).rejects.toThrow();await expect(run({cbor:wrongBuilt.cbor,rows:e.rows,protocol},"TestBrowserScriptEvaluationFixture")).rejects.toThrow();const b=e.intent.build;if(b?.action!=="buy")throw new Error("buy absent");delete b.listings[0]!.marketOrder;await expect(run({...fixture(e,built,true),validateOnly:true},"TestBrowserProducedTransactionFixture")).rejects.toThrow();},180000);
});
