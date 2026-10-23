import {Data,DatumHash} from "@evolution-sdk/evolution";
import {describe,expect,it} from "vitest";
import {hexToBytes} from "./hex.ts";
import {addressFromPaymentStake} from "./scripts.ts";
import {parseFliprNativeDatum,planFliprNativeBuy,normalizeFliprNativeBuy,type FliprNativeOrderInput} from "./flipr-native.ts";
import {fliprNativeSourceManifest} from "./flipr-native-value.ts";
import {fliprSourceRefundAssets} from "./flipr-source-value.ts";
const nft="33".repeat(28)+"44",policy="aa".repeat(28),buyer=addressFromPaymentStake("66".repeat(28),null,"mainnet");
function source(name:string):FliprNativeOrderInput{
 const raw=new Data.Constr({index:0n,fields:[hexToBytes("11".repeat(28)),9007199254740993n,hexToBytes(nft.slice(0,56)),hexToBytes(nft.slice(56)),hexToBytes("22".repeat(28)),100n,hexToBytes(policy),name?hexToBytes(name):new Uint8Array(),hexToBytes("55".repeat(28)),5n]});
 return{profile:"flipr-v2",sourceAddress:"addr1w8cklyxvkfu4k9k9tevcnqsrk5fxc5rvw2fqwxfvjaswrrgzlu9dt",sourceRef:{txHash:"88".repeat(32),index:1},datumType:"hash",datumCbor:Data.toCBORHex(raw),datumHash:DatumHash.toHex(Data.toDatumHash(raw)),network:"mainnet",inputLovelace:500000n,inputAssets:[{unit:policy+name,quantity:"18446744073709551615"},{unit:nft,quantity:"1"},{unit:"00".repeat(28),quantity:"7"}]};
}
describe("Flipr named NFT plus incidental raw source Value",()=>{
 it.each(["","bb"])("adds independent %s native price to complete same-unit maker refund",name=>{
  const input=source(name),datum=parseFliprNativeDatum(Data.fromCBORHex(input.datumCbor))!,plan=planFliprNativeBuy({datum,sourceRef:input.sourceRef,inputLovelace:input.inputLovelace,inputAssets:input.inputAssets,buyerAddress:buyer}),refund=plan.payouts.find(p=>p.label==="Source escrow returned to owner")!;
  expect(refund.assets).toEqual([{unit:"00".repeat(28),quantity:"7"},{unit:policy+name,quantity:"18446744073709551615"}]);
  expect(plan.priceAssets).toEqual([{unit:policy+name,quantity:"9007199254740993"}]);
  const manifest=fliprNativeSourceManifest(input);expect(manifest.offered).toEqual([{unit:nft,quantity:"1"}]);expect(manifest.source.value.assets).toHaveLength(3);
  expect(manifest.obligations.flatMap(p=>p.exact.assets??[]).reduce((s,a)=>s+BigInt(a.quantity),0n)).toBe(9007199254740993n);
  const normalized=normalizeFliprNativeBuy(plan,{coinsPerUtxoByte:4310n} as Parameters<typeof normalizeFliprNativeBuy>[1],"79".repeat(28));
  expect(normalized.payouts.find(p=>p.label==="Source escrow returned to owner")!.lovelace).toBeGreaterThan(input.inputLovelace);
  input.inputAssets[0]!.quantity="9";refund.assets[1]!.quantity="8";
  expect(manifest.source.value.assets?.find(a=>a.unit===policy+name)?.quantity).toBe("18446744073709551615");
  expect(normalized.payouts.find(p=>p.label==="Source escrow returned to owner")!.assets[1]!.quantity).toBe("18446744073709551615");
 });
 it("rejects malformed source units, duplicates, quantities and non-single datum NFT",()=>{
  const valid=source("").inputAssets;
  for(const assets of [[],valid.filter(a=>a.unit!==nft),valid.map(a=>a.unit===nft?{...a,quantity:"2"}:a),[...valid,{...valid[0]!}],valid.map(a=>a.unit===policy?{...a,quantity:"0"}:a),valid.map(a=>a.unit===policy?{...a,quantity:"07"}:a),valid.map(a=>a.unit===policy?{...a,quantity:"18446744073709551616"}:a)])expect(()=>fliprSourceRefundAssets(assets,nft)).toThrow();
 });
});
