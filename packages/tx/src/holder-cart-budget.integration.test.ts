// @vitest-environment node
import { execFile } from "node:child_process";
import { promisify } from "node:util";
import { mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { Data, KeyHash, PrivateKey, Time, Transaction, mainnet } from "@evolution-sdk/evolution";
import type { PublicUTxO } from "@aggro/api";
import { BULK_TX_ASSET_CAP, type Listing } from "@aggro/types";
import { afterEach, describe, expect, it, vi } from "vitest";
import releases from "../test-fixtures/holder-releases.json";
import { approvedReleases } from "./approved-release.ts";
import type { ContractRelease } from "@aggro/api";
import { applyFeeQuote, type FeeQuote, type HolderEvidence } from "./fees.ts";
import protocol from "../test-fixtures/mainnet-protocol-2026-10-14.json";
import { buildUnsignedTx } from "./build-tx.ts";
import { buyIntent } from "./intents.ts";
import { addressFromPaymentStake } from "./scripts.ts";
import { askDatum, registryDatum } from "./plutus-data.ts";
import { makePublicChainClient, type PublicAPI } from "./public-provider.ts";

const exec = promisify(execFile);
const seed = "11".repeat(32);
async function runFixture(input: object, test: string) {
  const directory = mkdtempSync(path.join(tmpdir(), "aggro-cart-evaluation-"));
  try {
    const file = path.join(directory,"fixture.json"); writeFileSync(file,JSON.stringify(input));
    try { return (await exec(process.env.GO_TEST_BINARY ?? "go",["test","./internal/transactions","-run",`^${test}$`,"-count=1","-v"], {cwd:path.resolve(import.meta.dirname,"../../../backend"),env:{...process.env,NFT_MARKET_PRIVATE_BROWSER_FIXTURE:file},timeout:90000})).stdout; }
    catch (error) { throw new Error(`Compiled cart fixture failed: ${error && typeof error==="object" && "stdout" in error ? String(error.stdout) : String(error)}`); }
  } finally {rmSync(directory,{recursive:true,force:true});}
}
const previousRelease = approvedReleases.mainnet;
afterEach(()=>{vi.useRealTimers(); approvedReleases.mainnet = previousRelease;});
describe("compiled holder-waived ten-item cart",()=>{
  it.each([false,true])("builds and evaluates ten purchases (distinct policies: %s) within mainnet limits",async distinct=>{
    approvedReleases.mainnet = releases.mainnet as ContractRelease;
    vi.useFakeTimers({toFake:["Date"]});vi.setSystemTime(new Date("2026-10-14T12:00:00Z"));
    expect(BULK_TX_ASSET_CAP).toBe(10);
    const wallet=addressFromPaymentStake(KeyHash.toHex(KeyHash.fromPrivateKey(PrivateKey.fromHex(seed))),"22".repeat(28),"mainnet");
    const owner=addressFromPaymentStake("55".repeat(28),"66".repeat(28),"mainnet");
    const rows:PublicUTxO[]=[{txHash:"aa".repeat(32),index:0,address:wallet,lovelace:"5000000000",assets:[]},{txHash:"bb".repeat(32),index:0,address:wallet,lovelace:"50000000",assets:[]}];
    const listings:Listing[]=[];
    for(let i=0;i<10;i++) {
      const policy=(distinct ? (0x70+i).toString(16) : "ab").repeat(28),name=i.toString(16).padStart(2,"0").padEnd(64,"4"),unit=policy+name;
      const sellerKey=(0x30+i).toString(16).repeat(28),seller=addressFromPaymentStake(sellerKey,"44".repeat(28),"mainnet");
      rows.push({txHash:"cc".repeat(32),index:i,address:releases.mainnet.scripts.ask.address,lovelace:"2000000",assets:[{unit,quantity:"1"}],datumType:"inline",datum:Data.toCBORHex(askDatum({sellerVkh:sellerKey,stakeHex:"44".repeat(28),policyId:policy,assetName:name,price:100000000n,maxRoyaltyBps:500n}))});
      if(distinct || i===0) rows.push({txHash:"dd".repeat(32),index:i,address:releases.mainnet.scripts.registry.address,lovelace:"3000000",assets:[{unit:releases.mainnet.scripts.registry.hash+policy,quantity:"1"}],datumType:"inline",datum:Data.toCBORHex(registryDatum({policyId:policy,ownerVkh:"55".repeat(28),ownerStake:"66".repeat(28),royaltyBps:500n,metadataHash:"99".repeat(32)}))});
      listings.push({id:`ask-${i}`,chain:"cardano",venue:"aggro",utxo:{txHash:"cc".repeat(32),index:i},asset:{unit,policyId:policy,assetName:name,quantity:"1"},name:`NFT ${i}`,image:"",seller,priceLovelace:"100000000",collectionPolicyId:policy});
    }
    const evidence: HolderEvidence[] = ["12", "13"].map((value, index) => ({ categoryId: `synthetic-${index}`, policyId: value.repeat(28), unit: value.repeat(28)+"01", outRef:{txHash:(index?"ee":"ff").repeat(32),index:0}, holderPaymentKey:KeyHash.toHex(KeyHash.fromPrivateKey(PrivateKey.fromHex(seed))), holderAddress:wallet }));
    rows.push(...evidence.map(item=>({...item.outRef,address:wallet,lovelace:"3000000",assets:[{unit:item.unit,quantity:"1"}]})));
    let measured:Array<{tag:"spend";index:number;memory:string;cpu:string}>=[];
    const api={chainContext:async()=>({network:"mainnet",slot:Time.unixTimeToSlot(BigInt(Date.now()),mainnet.slotConfig).toString(),blockSlot:Time.unixTimeToSlot(BigInt(Date.now()),mainnet.slotConfig).toString(),unixTimeMs:Date.now().toString()}),protocol:async()=>protocol,utxos:async(input:{body:{addresses?:string[];unit?:string;refs?:Array<{txHash:string;index:number}>}})=>rows.filter(row=>input.body.addresses ? input.body.addresses.includes(row.address) : input.body.unit ? row.assets.some(a=>a.unit===input.body.unit) : input.body.refs?.some(r=>r.txHash===row.txHash&&r.index===row.index)),evaluate:async(input:{body:{cbor:string}})=>{
      const output=await runFixture({cbor:input.body.cbor,rows,protocol},"TestBrowserScriptEvaluationFixture");
      const line=output.split("\n").find(line=>line.startsWith("SCRIPT_EVALUATION:"));if(!line)throw new Error(output);
      measured=JSON.parse(line.slice("SCRIPT_EVALUATION:".length));
      console.info(JSON.stringify({distinct,memory:measured.reduce((sum,r)=>sum+BigInt(r.memory),0n).toString(),cpu:measured.reduce((sum,r)=>sum+BigInt(r.cpu),0n).toString()}));
      return measured;
    }};
    const slot=Time.unixTimeToSlot(BigInt(Date.now()),mainnet.slotConfig);
    const quote: FeeQuote={id:"synthetic-holder-cart",programId:"synthetic",network:"mainnet",releaseId:releases.mainnet.id,changeAddress:wallet,action:"buy",assetCount:10,confirmedCount:300,tier:3,baseServiceLovelace:"10000000",holderDiscountLovelace:"10000000",holderCategories:evidence.map(item=>item.categoryId),holderEvidence:evidence,benefitsConfigVersion:"synthetic-v1",verificationPoint:{slot:slot.toString(),hash:"00".repeat(32)},feeAuthorizationKeyHash:releases.mainnet.feeAuthorizationKeyHash,serviceLovelace:"0",expiresAt:new Date(Date.now()+300000).toISOString(),expiresAtSlot:(slot+300n).toString(),identityVerified:true};
    const intent=applyFeeQuote(buyIntent(listings,{bps:500n,address:owner}),quote);
    const built=await buildUnsignedTx({intent,wallet:{changeAddress:wallet,addresses:[wallet]},client:makePublicChainClient(api as unknown as PublicAPI,"mainnet"),network:"mainnet"});
    const tx=Transaction.fromCBORHex(built.cbor);
    expect(measured).toHaveLength(10);
    expect(built.cbor.length/2).toBeLessThan(Number(protocol.maxTxSize));
    expect(measured.reduce((n,r)=>n+BigInt(r.memory),0n)).toBeLessThan(BigInt(protocol.maxTxExMem)*95n/100n);
    expect(measured.reduce((n,r)=>n+BigInt(r.cpu),0n)).toBeLessThan(BigInt(protocol.maxTxExSteps)*85n/100n);
    expect(tx.body.collateralInputs?.length).toBeGreaterThan(0);
    console.info(JSON.stringify({distinct,unsignedBytes:built.cbor.length/2,maxTxSize:protocol.maxTxSize,protocolMemoryLimit:protocol.maxTxExMem}));
    // Re-evaluate the balanced final body, not only the builder's draft.
    const finalUnits=await api.evaluate({body:{cbor:built.cbor}});
    expect(finalUnits).toHaveLength(10);
    expect(finalUnits.reduce((n,r)=>n+BigInt(r.memory),0n)).toBeLessThan(BigInt(protocol.maxTxExMem)*95n/100n);
    expect(finalUnits.reduce((n,r)=>n+BigInt(r.cpu),0n)).toBeLessThan(BigInt(protocol.maxTxExSteps)*85n/100n);
    const declared=tx.witnessSet.redeemers;
    if (!declared) throw new Error("Script cart lacks redeemers.");
    const budgets=declared._tag==="RedeemerMap" ? declared.toArray() : declared.value;
    expect(budgets).toHaveLength(10);
    expect(budgets.reduce((n,r)=>n+r.exUnits.mem,0n)).toBeLessThanOrEqual(BigInt(protocol.maxTxExMem));
    expect(budgets.reduce((n,r)=>n+r.exUnits.steps,0n)).toBeLessThanOrEqual(BigInt(protocol.maxTxExSteps));
    for(const row of finalUnits) {
      const budget=budgets.find(r=>r.tag===row.tag && r.index===BigInt(row.index));
      expect(budget?.exUnits.mem).toBeGreaterThanOrEqual(BigInt(row.memory));
      expect(budget?.exUnits.steps).toBeGreaterThanOrEqual(BigInt(row.cpu));
    }

  },180000);
});
