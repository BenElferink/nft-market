import { Data } from "@evolution-sdk/evolution";
import { describe,expect,it } from "vitest";
import deployment from "../test-fixtures/jpg-deployments.json";
import { historicalJpgPreimage } from "../test-fixtures/jpg-historical.ts";
import { bytesToHex,hexToBytes } from "./hex.ts";
import { blake2b } from "@noble/hashes/blake2.js";
import { addressFromPaymentStake } from "./scripts.ts";
import { plutusAddress } from "./jpg-market.ts";
import { parseJpgV3Basket } from "./jpg-v3-basket.ts";
import type { JpgValueSource } from "./jpg-value-ask.ts";
const c=(...fields:Data.Data[])=>new Data.Constr({index:0n,fields});
function source():JpgValueSource {
 const witness=deployment.profiles.find(p=>p.id==="jpg-v3-ask")!.historicalWitnesses.find(w=>w.resolvedInput!.assets.length===4)!;
 const raw=historicalJpgPreimage(witness.datum).cbor,u=witness.resolvedInput!;
 return {network:"mainnet",sourceRef:{txHash:u.txHash,index:u.index},sourceAddress:u.address,inputLovelace:BigInt(u.lovelace),inputAssets:u.assets.map(a=>({...a})),datumType:"hash",datumHash:witness.datum.hash,datumCbor:raw};
}
function datum(u:JpgValueSource,raw:string):JpgValueSource {return {...u,datumCbor:raw,datumHash:bytesToHex(blake2b(hexToBytes(raw),{dkLen:32}))};}
describe("published JPG V3 basket ABI",()=>{
 it("keeps original source identity and one ADA price for four raw members",()=>{
  const u=source(),order=parseJpgV3Basket(u);
  expect(order.manifest.offered).toHaveLength(4);expect(order.price).toBe(53000000n);expect(order.fee).toBe(1060000n);
  expect(order.manifest.orderId).toBe(`jpg-v3-ask:${u.sourceRef.txHash}#${u.sourceRef.index}`);
  expect(order.manifest.source.datumHash).toBe(u.datumHash);
  order.manifest.offered[0]!.quantity="9";expect(u.inputAssets.some(a=>a.quantity==="9")).toBe(false);
 });
 it("uses exact uint64 ADA and enterprise fallback without an owner payout",()=>{
  const owner="11".repeat(28),recipient=addressFromPaymentStake("22".repeat(28),null,"mainnet"),raw=Data.toCBORHex(c([c(plutusAddress(recipient),0xffffffffffffffffn)],hexToBytes(owner)));
  const order=parseJpgV3Basket(datum(source(),raw));expect(order.manifest.refundAddress).toBe(addressFromPaymentStake(owner,null,"mainnet"));expect(order.manifest.obligations[0]!.exact.lovelace).toBe("18446744073709551615");
 });
 it.each([0n,-1n,0x10000000000000000n,new Map<Data.Data,Data.Data>([[new Uint8Array(),1n]])])("rejects a nonexecutable or non-ADA payout %s",amount=>{
  const raw=Data.toCBORHex(c([c(plutusAddress(addressFromPaymentStake("22".repeat(28),null,"mainnet")),amount)],hexToBytes("11".repeat(28))));
  expect(()=>parseJpgV3Basket(datum(source(),raw))).toThrow();
 });
 it.each(["0","01","18446744073709551616"])("rejects malformed source quantity %s",quantity=>{const u=source();u.inputAssets[0]!.quantity=quantity;expect(()=>parseJpgV3Basket(u)).toThrow();});
});
