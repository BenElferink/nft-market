import { Address, Data, DatumHash, KeyHash, ScriptHash, TransactionHash, TransactionInput, type UTxO } from "@evolution-sdk/evolution";
import { blake2b } from "@noble/hashes/blake2.js";
import { marketComposition, type MarketOrderManifest, type Offer, type TxBuildSpec, type TxIntent } from "@aggro/types";
import type { BuildWallet, BuiltTx, finishTransaction } from "./build-tx.ts";
import type { ChainClient } from "./evolution.ts";
import type { NetworkId } from "./network.ts";
import { authenticateDatum, decodeDatumTransaction, type AuthenticatedDatum } from "./datum-witness.ts";
import { transactionBodyBytes } from "./cbor-slices.ts";
import { bytesToHex } from "./hex.ts";
import { JPG_V2_HASH } from "./jpg-market.ts";
import { jpgValuePaymentKey, jpgValueSourceFromUtxo, type JpgValueSource } from "./jpg-value-ask.ts";
import { parseJpgValueOffer } from "./jpg-value-offer.ts";
import { planJpgGeneralBatch } from "./jpg-general-batch.ts";
import { assertFinalJpgGeneralBatchOperation, type JpgGeneralBatchOperation } from "./jpg-general-batch-browser-flow.ts";
import { marketOrderManifestKey } from "./market-order-manifest.ts";
import { contractRelease } from "./scripts.ts";
import { resolveVenueScript } from "./venue-spend.ts";

export function isJpgOwnerCancelBatchBuild(spec: TxBuildSpec): boolean {
 return spec.action==="cancel-offer"&&spec.offer.venue==="jpg-v2"&&spec.offer.marketProfile==="jpg-v2-swap"&&(Boolean(spec.jpgCancelSource)||Boolean(spec.offers?.length));
}
export function jpgOwnerCancelBatchIntent(offers:readonly Offer[],nativeSource?:MarketOrderManifest):TxIntent{
 if(nativeSource?offers.length!==1:offers.length!==2)throw new Error("Choose exactly two original JPG cancellation sources.");
 return {kind:"cancel-offer",chain:"cardano",venue:"jpg-v2",description:"Recover two complete existing JPG sources",aggroService:false,payouts:[],notes:["Each complete original source returns to your wallet without a service fee or mint."],build:{action:"cancel-offer",offer:offers[0]!,...(nativeSource?{jpgCancelSource:nativeSource}:{offers:[...offers]})}};
}
const id=(r:{transactionId:TransactionHash.TransactionHash;index:bigint})=>`${TransactionHash.toHex(r.transactionId)}#${r.index}`;
const sessionKey=(w:BuildWallet)=>JSON.stringify({changeAddress:w.changeAddress,addresses:w.addresses??[],quote:w.feeQuote,serviceAddress:w.expectedServiceAddress,service:w.expectedServiceLovelace?.toString(),required:w.operationServiceRequired});
const termsKey=(t:NonNullable<Offer["marketTerms"]>)=>JSON.stringify([t.payouts,t.sellerLovelace,t.royaltyLovelace,t.venueFeeLovelace,t.depositLovelace,t.escrowLovelace,t.nftDepositLovelace]);
const payoutKey=(rows:TxIntent["payouts"])=>JSON.stringify(rows.map(p=>[p.address,p.lovelace,p.label??"",p.side??"",p.assets??[]]));
export async function buildJpgOwnerCancelBatchOperation(input:{client:ChainClient;wallet:BuildWallet;available:UTxO.UTxO[];network:NetworkId;intent:TxIntent;finish:typeof finishTransaction}):Promise<BuiltTx>{
 const {client,wallet,intent}=input,spec=intent.build;
 if(input.network!=="mainnet"||!spec||spec.action!=="cancel-offer"||!isJpgOwnerCancelBatchBuild(spec)||intent.aggroService||wallet.feeQuote!==undefined||wallet.operationServiceRequired!==false||wallet.expectedServiceLovelace!==0n||spec.cnftAction)throw new Error("JPG C0 group is an exact existing service-free mainnet recovery.");
 const offers=spec.offers??[spec.offer];if(spec.jpgCancelSource?offers.length!==1||spec.offers!==undefined:offers.length!==2||JSON.stringify(spec.offer)!==JSON.stringify(offers[0]))throw new Error("JPG C0 group has ambiguous original source operands.");
 const manifests=[...offers.map(o=>o.marketOrder),...(spec.jpgCancelSource?[spec.jpgCancelSource]:[])];if(manifests.length!==2||manifests.some(m=>!m))throw new Error("JPG C0 requires both original complete source manifests.");
 const original=manifests.filter((m):m is MarketOrderManifest=>!!m),composition=marketComposition(offers,"cancelOffer");if(!composition.compatible)throw new Error(composition.reason);
 const refs=original.map(m=>new TransactionInput.TransactionInput({transactionId:TransactionHash.fromHex(m.source.ref.txHash),index:BigInt(m.source.ref.index)}));if(new Set(refs.map(id)).size!==2)throw new Error("JPG C0 source was selected twice.");
 const resolved=await client.getUtxosByOutRef(refs),sources=refs.map(r=>resolved.find(u=>id(u)===id(r)));if(resolved.length!==2||sources.some(u=>!u))throw new Error("A selected JPG C0 source is missing or spent.");
 const live=sources.filter((u):u is UTxO.UTxO=>!!u),witnesses:AuthenticatedDatum[]=[],data:JpgValueSource[]=[];
 for(const [i,u]of live.entries()){if(Address.toBech32(u.address)!==original[i]!.source.address)throw new Error("JPG C0 source address changed.");const witness=u.datumOption?._tag==="DatumHash"&&client.datumByHash?authenticateDatum((await client.datumByHash(DatumHash.toHex(u.datumOption))).cbor,DatumHash.toHex(u.datumOption)):undefined;if(witness)witnesses.push(witness);data.push(jpgValueSourceFromUtxo(u,witness));}
 const protocol=await client.getProtocolParameters(),plan=planJpgGeneralBatch(data,wallet.changeAddress,protocol,"unlist",[],wallet.addresses??[]);
 for(const [i,item]of plan.items.entries()){
  if(marketOrderManifestKey(original[i]!)!==marketOrderManifestKey(item.manifest))throw new Error("JPG C0 complete source or return allocation changed after review.");
  if(i<offers.length){const o=offers[i]!,v=parseJpgValueOffer(data[i]!);if(o.venue!=="jpg-v2"||o.marketProfile!=="jpg-v2-swap"||o.marketAddress!==data[i]!.sourceAddress||o.kind!==v.kind||o.policyId!==v.policyId||(o.assetName??"")!==(v.assetName??"")||o.amountLovelace!==v.price.toString()||o.amountAssets?.length||o.offeror!==v.manifest.refundAddress||!o.marketTerms||termsKey(o.marketTerms)!==termsKey(item.terms))throw new Error("JPG original ADA offer or refund minimum changed.");}else if(!data[i]!.inputAssets.length)throw new Error("JPG mixed C0 peer is a raw native source, not an invented Listing.");
 }
 const presentation=plan.presentation.filter(p=>p.label!=="Ask");if(payoutKey(intent.payouts)!==payoutKey(presentation))throw new Error("JPG C0 complete refund review changed.");
 const script=await resolveVenueScript(client,live[0]!,new Map(),"mainnet");if(script._tag!=="PlutusV2"||ScriptHash.toHex(ScriptHash.fromScript(script))!==JPG_V2_HASH)throw new Error("JPG C0 pinned program changed.");
 if(!client.getCurrentTime)throw new Error("JPG C0 requires the authoritative chain clock.");const now=await client.getCurrentTime(),from=now/1000n*1000n,until=(now+300000n)/1000n*1000n;
 let builder=client.newTx().collectFrom({inputs:live,redeemer:new Data.Constr({index:0n,fields:[]})}).attachScript({script}).addSigner({keyHash:KeyHash.fromHex(plan.requiredSigner)});
 for(const output of plan.outputs)builder=builder.payToAddress({address:Address.fromBech32(output.address),assets:output.assets,autoMinUtxo:false});
 const ordinary=(u:UTxO.UTxO)=>!u.datumOption&&!u.scriptRef&&[wallet.changeAddress,...wallet.addresses??[]].some(a=>jpgValuePaymentKey(a)===jpgValuePaymentKey(Address.toBech32(u.address)));
 wallet.operationForeign=true;wallet.operationDatums=witnesses;wallet.operationOutputCount=plan.outputs.length;wallet.operationValidity={from,until};
 const operation:JpgGeneralBatchOperation={sources:live,selections:[],plan,witnesses,serviceAddress:contractRelease("mainnet").serviceAddress,service:0n,session:sessionKey(wallet),validity:{from,until}};
 const built=await input.finish(client,builder,wallet,input.available.filter(ordinary));if(bytesToHex(blake2b(transactionBodyBytes(built.cbor),{dkLen:32}))!==built.hash)throw new Error("JPG C0 original final body changed.");await assertFinalJpgGeneralBatchOperation(client,decodeDatumTransaction(built.cbor),wallet,operation);return built;
}
