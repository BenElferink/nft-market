// @vitest-environment node
import { execFile } from "node:child_process";
import { mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { promisify } from "node:util";
import { Address, Assets, Data, KeyHash, PrivateKey, Redeemer, Redeemers, ScriptHash, Time, Transaction, TransactionBody, TransactionHash, TransactionWitnessSet, TxOut, mainnet } from "@evolution-sdk/evolution";
import { blake2b } from "@noble/hashes/blake2.js";
import type { ContractRelease, PublicUTxO } from "@aggro/api";
import type { Listing, TxIntent } from "@aggro/types";
import { afterAll, beforeAll, describe, expect, it } from "vitest";
import deployment from "../test-fixtures/jpg-deployments.json";
import protocol from "../test-fixtures/mainnet-protocol-2026-10-14.json";
import { approvedReleases } from "./approved-release.ts";
import { buildUnsignedTx, finishTransaction, type BuildWallet } from "./build-tx.ts";
import { authenticateDatum, decodeDatumTransaction, serializeDatumTransaction, transactionRedeemers, withDatumWitnesses } from "./datum-witness.ts";
import { JPG_V3_HASH, plutusAddress } from "./jpg-market.ts";
import { buildJpgV3BasketOperation, assertFinalJpgV3BasketOperation, type JpgV3BasketOperation } from "./jpg-v3-basket-browser-flow.ts";
import { jpgValueSourceFromUtxo } from "./jpg-value-ask.ts";
import { jpgV3BasketPresentation, planJpgV3Basket, parseJpgV3Basket } from "./jpg-v3-basket.ts";
import { bytesToHex, hexToBytes } from "./hex.ts";
import { decodeUTxO, makePublicChainClient, type PublicAPI } from "./public-provider.ts";
import { compileRelease } from "./release-cli.ts";
import { addressFromPaymentStake, scriptAddressFromHash } from "./scripts.ts";
import { databaseBackedIntegrationEnabled } from "./integration-prerequisites.ts";
const exec = promisify(execFile), seed = "11".repeat(32), buyerKey = KeyHash.toHex(KeyHash.fromPrivateKey(PrivateKey.fromHex(seed))), buyer = addressFromPaymentStake(buyerKey, "77".repeat(28), "mainnet"), owner = "22".repeat(28), seller = addressFromPaymentStake(owner, "66".repeat(28), "mainnet"), recipient = addressFromPaymentStake("44".repeat(28), null, "mainnet");
const authority = KeyHash.toHex(KeyHash.fromPrivateKey(PrivateKey.fromHex("79".repeat(32)))), policy = "aa".repeat(28), nft = "33".repeat(28) + "44", other = "cc".repeat(28) + "55", sourceRef = { txHash: "88".repeat(32), index: 1 }, sourceAddress = scriptAddressFromHash(ScriptHash.fromHex(JPG_V3_HASH), "mainnet"), hasDB = databaseBackedIntegrationEnabled();
const c = (...fields: Data.Data[]) => new Data.Constr({ index: 0n, fields });
let release: ContractRelease, directory: string, compile: Promise<void> | undefined, next = 0;
const originalRelease = approvedReleases.mainnet;
beforeAll(() => { release = compileRelease("mainnet", "01".repeat(32) + "#0", "jpg-v3-basket-candidate", authority); approvedReleases.mainnet = release; directory = mkdtempSync(path.join(tmpdir(), "jpg-value-runtime-")); });
afterAll(() => {
    approvedReleases.mainnet = originalRelease;
    if (directory)
        rmSync(directory, { recursive: true, force: true });
});
async function run(fixture: object, test: string) {
    const backend = path.resolve(import.meta.dirname, "../../../backend"), binary = path.join(directory, "transactions.test");
    compile ??= exec(process.env.GO_TEST_BINARY ?? "go", ["test", "-c", "-p=2", "-o", binary, "./internal/transactions"], { cwd: backend, env: { ...process.env, GOMAXPROCS: "2" }, timeout: 90000, maxBuffer: 4 * 1024 * 1024 }).then(() => undefined);
    await compile;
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
        throw new Error(`Actual JPG candidate fixture failed: ${e.stdout ?? String(error)}\n${e.stderr ?? ""}`);
    }
    finally {
        rmSync(file, { force: true });
    }
}
import { historicalJpgPreimage } from "../test-fixtures/jpg-historical.ts";
async function environment(options: { inline?: boolean; rawQuantities?: boolean; unlist?: boolean; noOwnerPayout?: boolean; tiny?: boolean } = {}) {
 const historical=deployment.profiles.find(p=>p.id==="jpg-v3-ask")!.historicalWitnesses.find(w=>w.resolvedInput!.assets.length===4)!;
 const historicalDatum=historicalJpgPreimage(historical.datum);
 let raw=historicalDatum.cbor;
 if(options.noOwnerPayout||options.tiny) raw=Data.toCBORHex(c([c(plutusAddress(recipient),options.tiny ? 1n : 49000000n)],hexToBytes(owner)));
 const hash=bytesToHex(blake2b(hexToBytes(raw),{dkLen:32}));
 const source:PublicUTxO={...historical.resolvedInput!,assets:historical.resolvedInput!.assets.map(a=>({...a})),datumType:options.inline ? "inline" : "hash",datumHash:hash,datum:raw};
 if(options.rawQuantities) source.assets=[{unit:"33".repeat(28),quantity:"18446744073709551615"},{unit:"33".repeat(28)+"44",quantity:"7"},{unit:"55".repeat(28)+"66",quantity:"1"},{unit:"77".repeat(28)+"88",quantity:"9007199254740993"}];
 const sourceUtxo=decodeUTxO(source),witness=options.inline ? undefined : authenticateDatum(raw,hash);
 const parsed=parseJpgV3Basket(jpgValueSourceFromUtxo(sourceUtxo,witness));
 const action=options.unlist ? "unlist" as const : "buy" as const,changeAddress=options.unlist ? parsed.manifest.refundAddress : buyer;
 const rows:PublicUTxO[]=[source,...["a1","a2","b1"].map(x=>({txHash:x.repeat(32),index:0,address:changeAddress,lovelace:"90000000",assets:[]}))];
 const evaluated:string[]=[];
 const api={protocol:async()=>protocol,chainContext:async()=>{const slot=Time.unixTimeToSlot(BigInt(Date.now()),mainnet.slotConfig).toString();return {network:"mainnet",slot,blockSlot:slot,unixTimeMs:Date.now().toString()};},script:async()=>({language:"PlutusV2" as const,cbor:deployment.profiles.find(p=>p.id==="jpg-v3-ask")!.cbor}),datum:async()=>({cbor:raw}),utxos:async({body}:{body:{refs?:Array<{txHash:string;index:number}>;addresses?:string[];address?:string;unit?:string}})=>rows.filter(r=>body.refs ? body.refs.some(ref=>ref.txHash===r.txHash&&ref.index===r.index) : body.addresses ? body.addresses.includes(r.address) : body.address ? body.address===r.address : r.assets.some(a=>a.unit===body.unit)),evaluate:async({body}:{body:{cbor:string}})=>{const output=await run({cbor:body.cbor,rows,protocol},"TestBrowserScriptEvaluationFixture"),line=output.split("\n").find(l=>l.startsWith("SCRIPT_EVALUATION:"));if(!line)throw new Error(output);evaluated.push(body.cbor);return JSON.parse(line.slice("SCRIPT_EVALUATION:".length));}};
 const client=makePublicChainClient(api as unknown as PublicAPI,"mainnet"),settlement=planJpgV3Basket(jpgValueSourceFromUtxo(sourceUtxo,witness),changeAddress,await client.getProtocolParameters(),action),focused=settlement.manifest.offered[0]!;
 const listing:Listing={id:"jpg-v3-basket-source",chain:"cardano",venue:"jpg-v3",marketProfile:"jpg-v3-ask",marketAddress:source.address,marketOwnerKey:settlement.manifest.makerAuthority,utxo:{txHash:source.txHash,index:source.index},asset:{unit:focused.unit,policyId:focused.unit.slice(0,56),assetName:focused.unit.slice(56),quantity:focused.quantity},collectionPolicyId:focused.unit.slice(0,56),seller:settlement.manifest.refundAddress,priceLovelace:settlement.price.toString(),marketOrder:settlement.manifest,marketTerms:settlement.terms,name:"Complete JPG V3 source basket",image:""};
 const service=options.unlist ? 0n : 5000000n,intent:TxIntent={kind:action,chain:"cardano",venue:"jpg-v3",aggroService:!options.unlist,description:"Review complete JPG V3 basket",notes:[],payouts:[...jpgV3BasketPresentation(settlement),...(service>0n ? [{address:release.serviceAddress,lovelace:service.toString(),label:"Aggro service fee",side:"debit" as const}] : [])],build:{action,listings:[listing]}};
 const wallet:BuildWallet={changeAddress,addresses:[changeAddress],operationWalletSpends:new Map(),operationServiceRequired:!options.unlist,expectedServiceAddress:release.serviceAddress,expectedServiceLovelace:service,feeQuote:options.unlist ? undefined : {id:"jpg-v3-local-quote",programId:"jpg-v3-local-program",network:"mainnet",releaseId:release.id,changeAddress,action,assetCount:1,confirmedCount:0,tier:0,serviceLovelace:service.toString(),identityVerified:false,feeAuthorizationKeyHash:authority,expiresAt:new Date(Date.now()+300000).toISOString(),expiresAtSlot:(Time.unixTimeToSlot(BigInt(Date.now()),mainnet.slotConfig)+300n).toString()}};
 return {client,rows,source,raw,witness,utxo:sourceUtxo,settlement,listing,intent,wallet,evaluated,selections:[],available:rows.filter(r=>r.address===changeAddress).map(decodeUTxO)};
}
type Environment = Awaited<ReturnType<typeof environment>>;
function fixture(e: Environment, built?: {
    cbor: string;
    hash: string;
}) { return { release, protocol, rows: e.rows, tip: Number(Time.unixTimeToSlot(BigInt(Date.now()), mainnet.slotConfig)), request: { cbor: built?.cbor ?? "", bodyHash: built?.hash ?? "", intent: e.intent, wallet: { changeAddress: e.wallet.changeAddress, addresses: e.wallet.addresses ?? [] } }, seed: Buffer.from(seed, "hex").toString("base64") }; }
async function prepare(e: Environment) {
    const output = await run(fixture(e), "TestBrowserForeignPreparedFixture"), line = output.split("\n").find(l => l.startsWith("PREPARED_INTENT:"));
    if (!line)
        throw new Error(output);
    e.intent = JSON.parse(line.slice("PREPARED_INTENT:".length)) as TxIntent;
    return e;
}
async function build(e: Environment) {
    const intent: TxIntent & {
        feeQuote?: BuildWallet["feeQuote"];
    } = { ...e.intent, feeQuote: e.wallet.feeQuote };
    return buildUnsignedTx({ intent, wallet: e.wallet, network: "mainnet", client: e.client });
}
describe("published JPG V3 complete basket browser/private flow",()=>{
 const cases=[{}, {inline:true}, {rawQuantities:true}, {noOwnerPayout:true}, {tiny:true}, {unlist:true,rawQuantities:true}];
 it.each(cases)("builds and evaluates exact pinned V3 branch $inline $rawQuantities $noOwnerPayout $tiny $unlist",async options=>{
  const e=await prepare(await environment(options)),built=await build(e),tx=decodeDatumTransaction(built.cbor);
  expect(e.evaluated.at(-1)).toBe(built.cbor);
  for(const a of e.settlement.manifest.offered) expect(tx.body.outputs.some(o=>Address.toBech32(o.address)===e.wallet.changeAddress&&Assets.getByUnit(o.assets,a.unit)===BigInt(a.quantity))).toBe(true);
  expect(e.settlement.manifest.offered).toHaveLength(4);
  expect(tx.body.mint).toBeUndefined();
  expect(new Set(tx.body.requiredSigners!.map(k=>KeyHash.toHex(k)))).toEqual(new Set([e.settlement.requiredSigner,...(options.unlist ? [] : [authority])]));
  if(!options.unlist) {expect(tx.body.outputs[0]!.datumOption?._tag).toBe("InlineDatum");expect(tx.body.outputs[1]!.datumOption).toBeUndefined();}
 },180000);
 it.skipIf(!hasDB).each(cases)("private Prepare/Validate binds exact body without signing $inline $rawQuantities $noOwnerPayout $tiny $unlist",async options=>{
  const e=await prepare(await environment(options)),built=await build(e);
  expect(await run({...fixture(e,built),loyalty:!options.unlist,validateOnly:true},"TestBrowserProducedTransactionFixture")).toContain("PRIVATE_VALIDATION:");
 },180000);
 it("rejects changed source, payout order, datum tag, branch offset and delivery",async()=>{
  const e=await prepare(await environment()),built=await build(e),tx=decodeDatumTransaction(built.cbor),quote=e.wallet.feeQuote!,parameters=await e.client.getProtocolParameters();
  const operation:JpgV3BasketOperation={source:e.utxo,selections:[],settlement:e.settlement,witness:e.witness,outputs:[...e.settlement.outputs,e.settlement.nftOutput!],serviceAddress:release.serviceAddress,service:5000000n,session:JSON.stringify({changeAddress:e.wallet.changeAddress,addresses:e.wallet.addresses??[],quote,serviceAddress:e.wallet.expectedServiceAddress,service:e.wallet.expectedServiceLovelace?.toString(),required:e.wallet.operationServiceRequired}),validity:{from:Time.slotToUnixTime(tx.body.validityIntervalStart!,mainnet.slotConfig),until:Time.slotToUnixTime(tx.body.ttl!,mainnet.slotConfig)}};
  const mutations=[tx.body.outputs.map((o,i)=>i===0 ? new TxOut.TransactionOutput({...o,datumOption:undefined}) : o),tx.body.outputs.map((o,i)=>i===1 ? tx.body.outputs[2]! : i===2 ? tx.body.outputs[1]! : o),tx.body.outputs.map((o,i)=>i===e.settlement.outputs.length ? new TxOut.TransactionOutput({...o,assets:Assets.fromLovelace(Assets.lovelaceOf(o.assets))}) : o)];
  for(const outputs of mutations) { const bad=withDatumWitnesses(new Transaction.Transaction({...tx,body:new TransactionBody.TransactionBody({...tx.body,outputs})}),[e.witness!],parameters);await expect(assertFinalJpgV3BasketOperation(e.client,bad,e.wallet,operation)).rejects.toThrow(); }
  const original=transactionRedeemers(tx)[0]!;
  for(const data of [new Data.Constr({index:0n,fields:[1n]}),new Data.Constr({index:1n,fields:[]})]) {
   const bad=withDatumWitnesses(new Transaction.Transaction({...tx,witnessSet:new TransactionWitnessSet.TransactionWitnessSet({...tx.witnessSet,redeemers:Redeemers.makeRedeemerMap([new Redeemer.Redeemer({...original,data})])})}),[e.witness!],parameters);
   await expect(assertFinalJpgV3BasketOperation(e.client,bad,e.wallet,operation)).rejects.toThrow(/branch|offset|redeemer/i);
  }
  e.source.assets[0]!.quantity="2";await expect(build(e)).rejects.toThrow(/manifest|source/i);
 },180000);
});
