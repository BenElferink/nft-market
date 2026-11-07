// @vitest-environment node
import {execFile} from "node:child_process";
import {mkdtempSync,rmSync,writeFileSync} from "node:fs";
import {tmpdir} from "node:os";
import path from "node:path";
import {promisify} from "node:util";
import {Address,Assets,KeyHash,PrivateKey,Time,Transaction,TransactionBody,TransactionHash,TxOut,mainnet} from "@evolution-sdk/evolution";
import type {ContractRelease} from "@aggro/api";
import type {TxIntent} from "@aggro/types";
import {afterAll,beforeAll,describe,expect,it,vi} from "vitest";
import protocol from "../test-fixtures/mainnet-protocol-2026-10-14.json";
import deployment from "../test-fixtures/jpg-deployments.json";
import {jpgAdaAliasFixture,aliasSeed,aliasWallet,aliasUnit,aliasUnused,aliasMaker,type AliasOptions} from "../test-fixtures/jpg-ada-alias.ts";
import {breakdownLines} from "../../../apps/web/src/components/fee-breakdown";
import {approvedReleases} from "../src/approved-release.ts";
import {compileRelease} from "../src/release-cli.ts";
import {buildUnsignedTx,type BuildWallet} from "../src/build-tx.ts";
import {makePublicChainClient,type PublicAPI} from "../src/public-provider.ts";
import {authenticateDatum,decodeDatumTransaction,serializeDatumTransaction,withDatumWitnesses} from "../src/datum-witness.ts";
import {escrowContribution,intentSettlementAmounts} from "../src/intents.ts";

const exec=promisify(execFile),authority=KeyHash.toHex(KeyHash.fromPrivateKey(PrivateKey.fromHex("79".repeat(32))));
let release:ContractRelease,directory:string,compiled:Promise<void>|undefined,next=0;
const original=approvedReleases.mainnet;
beforeAll(()=>{release=compileRelease("mainnet","01".repeat(32)+"#0","jpg-ada-alias-candidate",authority);approvedReleases.mainnet=release;directory=mkdtempSync(path.join(tmpdir(),"jpg-ada-alias-"));});
afterAll(()=>{approvedReleases.mainnet=original;if(directory)rmSync(directory,{recursive:true,force:true});});
async function run(input:object,test:string){
 const backend=path.resolve(import.meta.dirname,"../../../backend"),binary=path.join(directory,"transactions.test");
 compiled??=exec(process.env.GO_TEST_BINARY??"go",["test","-c","-p=2","-o",binary,"./internal/transactions"],{cwd:backend,env:{...process.env,GOMAXPROCS:"2"},timeout:90000,maxBuffer:4*1024*1024}).then(()=>undefined);
 await compiled;const file=path.join(directory,`fixture-${next++}.json`);writeFileSync(file,JSON.stringify(input));
 try{return(await exec(binary,["-test.run",`^${test}$`,"-test.v","-test.count=1"],{cwd:backend,env:{...process.env,NFT_MARKET_PRIVATE_BROWSER_FIXTURE:file,GOMAXPROCS:"2"},timeout:90000,maxBuffer:4*1024*1024})).stdout;}
 catch(error){const e=error as {stdout?:string;stderr?:string};throw new Error(`Actual JPG alias fixture failed: ${e.stdout??String(error)}\n${e.stderr??""}`);}
 finally{rmSync(file,{force:true});}
}
async function environment(options:AliasOptions={}){
 const f=jpgAdaAliasFixture(options),wallet:BuildWallet={changeAddress:aliasWallet,addresses:f.addresses},evaluated:string[]=[];
 const api={protocol:async()=>protocol,chainContext:async()=>{const now=Date.now(),slot=Time.unixTimeToSlot(BigInt(now),mainnet.slotConfig).toString();return {network:"mainnet",slot,blockSlot:slot,unixTimeMs:now.toString()};},
  script:async()=>({language:"PlutusV2" as const,cbor:deployment.profiles.find(p=>p.id==="jpg-v2-swap")!.cbor}),
  datum:async({path}:{path:{hash:string}})=>{const row=f.rows.find(r=>r.datumHash===path.hash);if(!row)throw new Error("Unknown original alias datum.");return {cbor:row.datum};},
  utxos:async({body}:{body:{refs?:Array<{txHash:string;index:number}>;addresses?:string[];address?:string;unit?:string}})=>f.rows.filter(r=>body.refs?body.refs.some(q=>q.txHash===r.txHash&&q.index===r.index):body.addresses?body.addresses.includes(r.address):body.address?body.address===r.address:r.assets.some(a=>a.unit===body.unit)),
  evaluate:async({body}:{body:{cbor:string}})=>{const output=await run({cbor:body.cbor,rows:f.rows,protocol},"TestBrowserScriptEvaluationFixture"),line=output.split("\n").find(l=>l.startsWith("SCRIPT_EVALUATION:"));if(!line)throw new Error(output);evaluated.push(body.cbor);return JSON.parse(line.slice("SCRIPT_EVALUATION:".length));},
 };
 return {...f,wallet,evaluated,client:makePublicChainClient(api as unknown as PublicAPI,"mainnet")};
}
type Environment=Awaited<ReturnType<typeof environment>>;
function fixture(e:Environment,built?:{cbor:string;hash:string}){return {release,protocol,rows:e.rows,tip:Number(Time.unixTimeToSlot(BigInt(Date.now()),mainnet.slotConfig)),seeds:[Buffer.from(aliasSeed,"hex").toString("base64"),...(e.options.secondKey?[Buffer.from("12".repeat(32),"hex").toString("base64")]:[])],request:{cbor:built?.cbor??"",bodyHash:built?.hash??"",intent:e.intent,wallet:{changeAddress:aliasWallet,addresses:e.addresses}}};}
async function build(e:Environment){const out=await run(fixture(e),"TestBrowserForeignPreparedFixture"),line=out.split("\n").find(l=>l.startsWith("PREPARED_INTENT:"));if(!line)throw new Error(out);e.intent=JSON.parse(line.slice("PREPARED_INTENT:".length)) as TxIntent;return buildUnsignedTx({intent:e.intent,wallet:e.wallet,network:"mainnet",client:e.client});}
function altered(e:Environment,built:{cbor:string},mutate:(outputs:TxOut.TransactionOutput[])=>void){const tx=decodeDatumTransaction(built.cbor),outputs=[...tx.body.outputs];mutate(outputs);const body=new TransactionBody.TransactionBody({...tx.body,outputs}),wire=serializeDatumTransaction(withDatumWitnesses(new Transaction.Transaction({...tx,body}),[e.source,...e.options.paired?[e.ask]:[]].filter(s=>s.datumType==="hash").map(s=>authenticateDatum(s.datum!,s.datumHash!)),protocol));return {cbor:wire,hash:TransactionHash.toHex(TransactionBody.toHash(body))};}

describe("existing JPG offers with original ADA-only taker payouts",()=>{
 it("keeps the fixture chain clock coherent across a slot boundary",async()=>{
  const e=await environment(),time=Date.UTC(2026,10,7,12,0,0,999);
  let reads=0;
  const clock=vi.spyOn(Date,"now").mockImplementation(()=>time+(reads++===0?0:1));
  try{expect(await e.client.getCurrentTime!()).toBe(BigInt(time));}
  finally{clock.mockRestore();}
 });
 it.each([{},{paired:true,wildcard:true},{secondKey:true,inline:true},{paired:true,secondKey:true,wildcard:true},{paired:true,sameAddress:true,wildcard:true}])("balanced pinned program and normal service-free private Submit $paired $secondKey $inline",async options=>{
  const e=await environment(options),built=await build(e),tx=decodeDatumTransaction(built.cbor),min=BigInt(e.intent.payouts.find(p=>p.label==="Additional output funding")?.lovelace??"0");
  expect(e.evaluated.at(-1)).toBe(built.cbor);
  expect(e.intent.payouts.filter(p=>p.side==="credit").map(p=>[p.address,p.lovelace])).toEqual([[e.firstAlias,"5000000"],[e.secondAlias,"3000000"],[aliasWallet,"84000000"]]);
  expect(breakdownLines(e.intent,tx.body.fee.toString())).toMatchObject({received:92000000n,total:min+tx.body.fee});
  expect(escrowContribution(e.intent)).toBe(options.paired?104000000n:100000000n);expect(intentSettlementAmounts(e.intent).seller).toBe(84000000n);
  expect(tx.body.mint).toBeUndefined();expect(e.intent.aggroService).toBe(false);expect(e.wallet.feeQuote).toBeUndefined();expect(e.intent.payouts.some(p=>p.label==="Aggro service fee")).toBe(false);
  expect(tx.body.requiredSigners!.map(k=>KeyHash.toHex(k))).not.toContain(authority);expect(tx.body.outputs.some(o=>Address.toBech32(o.address)===release.serviceAddress)).toBe(false);
  for(const[address,amount]of [[e.firstAlias,5000000n],[e.secondAlias,3000000n]] as const){expect(tx.body.outputs.filter(o=>Address.toBech32(o.address)===address&&Assets.lovelaceOf(o.assets)===amount)).toHaveLength(1);}
  if(options.paired){const b=e.intent.build;if(b?.action!=="accept-offer"||!b.listing?.marketOrder)throw new Error("Paired source missing.");expect(b.listing.marketOrder.sourceAllocations?.at(-1)?.value).toEqual({lovelace:"4000000",assets:[{unit:aliasUnused,quantity:"9"}]});}
  const output=await run(fixture(e,built),"TestBrowserProducedTransactionFixture");expect(output).toContain("--- PASS: TestBrowserProducedTransactionFixture");expect(output).not.toContain("PRIVATE_VALIDATION:");expect(output).not.toContain("LEGACY_AUTHORIZATION:");
 },180000);
 it.each([{paired:false},{paired:true,secondKey:true}])("rejects source-valid native alias and native funding shortfall $paired",async options=>{
  const bad=await environment({...options,nativeAlias:true,wildcard:true});await expect(run(fixture(bad),"TestBrowserForeignPreparedFixture")).rejects.toThrow(/native|recipient|taker/);
  const short=await environment({...options,wildcard:true});for(const row of short.rows)if(short.addresses.includes(row.address))row.assets=row.assets.filter(a=>a.unit!==aliasUnit);await expect(build(short)).rejects.toThrow(/lacks|requested|supplemental/);
 },180000);
 it.each([{paired:false},{paired:true,secondKey:true,wildcard:true},{paired:true,sameAddress:true,wildcard:true}])("rejects conserving payout diversion, funding change and false incoming review $paired",async options=>{
  const e=await environment(options),built=await build(e);
  const redirected=altered(e,built,outputs=>{const index=outputs.findIndex(o=>Address.toBech32(o.address)===e.firstAlias);outputs[index]=new TxOut.TransactionOutput({...outputs[index]!,address:Address.fromBech32(options.sameAddress?aliasMaker:aliasWallet)});});
  await expect(run({...fixture(e,redirected),validateOnly:true},"TestBrowserProducedTransactionFixture")).rejects.toThrow();
  if(options.sameAddress)expect(await run({cbor:redirected.cbor,rows:e.rows,protocol},"TestBrowserScriptEvaluationFixture")).toContain("SCRIPT_EVALUATION:");else await expect(run({cbor:redirected.cbor,rows:e.rows,protocol},"TestBrowserScriptEvaluationFixture")).rejects.toThrow();
  const underpaid=altered(e,built,outputs=>{const index=outputs.findIndex(o=>Address.toBech32(o.address)===e.firstAlias),change=outputs.length-1;outputs[index]=new TxOut.TransactionOutput({...outputs[index]!,assets:Assets.merge(outputs[index]!.assets,Assets.fromLovelace(-1n))});outputs[change]=new TxOut.TransactionOutput({...outputs[change]!,assets:Assets.merge(outputs[change]!.assets,Assets.fromLovelace(1n))});});
  await expect(run({...fixture(e,underpaid),validateOnly:true},"TestBrowserProducedTransactionFixture")).rejects.toThrow();
  const original=e.intent;e.intent={...original,payouts:original.payouts.map(p=>p.address===e.firstAlias&&p.lovelace==="5000000"&&p.side==="credit"?{...p,side:"info"}:p)};await expect(run({...fixture(e,built),validateOnly:true},"TestBrowserProducedTransactionFixture")).rejects.toThrow();e.intent=original;
 },180000);
});
