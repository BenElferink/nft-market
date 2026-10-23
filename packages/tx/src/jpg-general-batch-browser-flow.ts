import { Address, Assets, Data, DatumHash, InlineDatum, KeyHash, ScriptHash, Time, TransactionHash, TransactionInput, mainnet, type Transaction, type UTxO } from "@evolution-sdk/evolution";
import { blake2b } from "@noble/hashes/blake2.js";
import { transactionValidityDeadline } from "./transaction-validity.ts";
import { marketProfileCan, type Payout, type Listing, type MarketPaymentSelection, type TxIntent } from "@aggro/types";
import type { BuildWallet, BuiltTx, finishTransaction } from "./build-tx.ts";
import type { ChainClient } from "./evolution.ts";
import type { NetworkId } from "./network.ts";
import { approvedFeeAuthorizationKeys } from "./approved-release.ts";
import { authenticateDatum, datumWitnessPreimages, decodeDatumTransaction, serializeDatumTransaction, transactionRedeemers, type AuthenticatedDatum } from "./datum-witness.ts";
import { transactionBodyBytes } from "./cbor-slices.ts";
import { feeQuoteServiceFee } from "./fees.ts";
import { bytesToHex } from "./hex.ts";
import { JPG_V2_HASH } from "./jpg-market.ts";
import { jpgValuePaymentKey, jpgValueSourceFromUtxo, type JpgValueSource } from "./jpg-value-ask.ts";
import { assertJpgGeneralBatchListing, isJpgGeneralBatchBuild, planJpgGeneralBatch, type JpgGeneralBatchPlan } from "./jpg-general-batch.ts";
import { legacyFeePolicy } from "./legacy-fee-authorization.ts";
import { serviceTag } from "./plutus-data.ts";
import { contractRelease } from "./scripts.ts";
import { resolveVenueScript } from "./venue-spend.ts";

const id=(r:{transactionId:TransactionHash.TransactionHash;index:bigint})=>`${TransactionHash.toHex(r.transactionId)}#${r.index}`;
const rows=(v:Assets.Assets)=>Assets.getUnits(v).filter(u=>u!=="lovelace").sort().map(unit=>({unit,quantity:Assets.getByUnit(v,unit).toString()}));
const valueKey=(v:Assets.Assets)=>JSON.stringify([Assets.lovelaceOf(v).toString(),rows(v)]);
const payoutKey=(v:readonly Payout[])=>JSON.stringify(v.map(p=>[p.address,p.lovelace,p.label??"",p.side??"",[...p.assets??[]].sort((a,b)=>a.unit.localeCompare(b.unit))]));
const termsKey=(t:NonNullable<Listing["marketTerms"]>)=>JSON.stringify([t.payouts.map(p=>[p.address,p.lovelace,p.label??"",[...p.assets??[]].sort((a,b)=>a.unit.localeCompare(b.unit))]),t.sellerLovelace,t.royaltyLovelace,t.venueFeeLovelace,t.depositLovelace,t.escrowLovelace,t.nftDepositLovelace]);
const sessionKey=(w:BuildWallet)=>JSON.stringify({changeAddress:w.changeAddress,addresses:w.addresses??[],quote:w.feeQuote,serviceAddress:w.expectedServiceAddress,service:w.expectedServiceLovelace?.toString(),required:w.operationServiceRequired});
function ordinary(u:UTxO.UTxO,w:BuildWallet){const key=jpgValuePaymentKey(Address.toBech32(u.address));return key!==null&&[w.changeAddress,...w.addresses??[]].some(a=>jpgValuePaymentKey(a)===key)&&!u.datumOption&&!u.scriptRef;}
export type JpgGeneralBatchOperation={sources:UTxO.UTxO[];selections:MarketPaymentSelection[];plan:JpgGeneralBatchPlan;witnesses:AuthenticatedDatum[];serviceAddress:string;service:bigint;session:string;validity:{from:bigint;until:bigint}};

export async function buildJpgGeneralBatchOperation(input:{client:ChainClient;wallet:BuildWallet;available:UTxO.UTxO[];network:NetworkId;intent:TxIntent;finish:typeof finishTransaction}):Promise<BuiltTx>{
 const {client,wallet}=input,spec=input.intent.build;
 if(input.network!=="mainnet"||!spec||!isJpgGeneralBatchBuild(spec)||(spec.action!=="buy"&&spec.action!=="unlist"))throw new Error("JPG batch requires two exact existing mainnet sources.");
 if(!marketProfileCan("jpg-v2-swap",spec.action)||spec.action==="buy"&&(spec.selectedReceives!==undefined||spec.selectedPaymentUnit!==undefined))throw new Error("JPG batch has ambiguous receive or payment selections.");
 const selections=structuredClone(spec.action==="buy"?spec.selectedPayments??[]:[]),release=contractRelease("mainnet"),buy=spec.action==="buy";
 if(buy?(release.serviceFeeVersion!=="holder-v1"||!wallet.feeQuote||wallet.feeQuote.feeAuthorizationKeyHash!==release.feeAuthorizationKeyHash||wallet.operationServiceRequired!==true||wallet.expectedServiceLovelace!==feeQuoteServiceFee(wallet.feeQuote,{assetCount:2,network:"mainnet",releaseId:release.id,changeAddress:wallet.changeAddress,action:"buy"})):wallet.feeQuote!==undefined||wallet.operationServiceRequired!==false||wallet.expectedServiceLovelace!==0n)throw new Error("JPG batch requires the exact two-source fee policy.");
 const refs=spec.listings.map(l=>new TransactionInput.TransactionInput({transactionId:TransactionHash.fromHex(l.utxo.txHash),index:BigInt(l.utxo.index)}));
 if(new Set(refs.map(id)).size!==2)throw new Error("JPG batch repeats an original source.");
 const resolved=await client.getUtxosByOutRef(refs),sources=refs.map(ref=>resolved.find(u=>id(u)===id(ref)));
 if(resolved.length!==2||sources.some(u=>!u))throw new Error("JPG batch original source is missing or spent.");
 const original=sources.filter((u):u is UTxO.UTxO=>u!==undefined),witnesses:AuthenticatedDatum[]=[],data:JpgValueSource[]=[];
 for(const [i,u]of original.entries()){
  if(Address.toBech32(u.address)!==spec.listings[i]!.marketAddress)throw new Error("JPG batch original source address changed.");
  const witness=u.datumOption?._tag==="DatumHash"&&client.datumByHash?authenticateDatum((await client.datumByHash(DatumHash.toHex(u.datumOption))).cbor,DatumHash.toHex(u.datumOption)):undefined;
  if(witness)witnesses.push(witness);data.push(jpgValueSourceFromUtxo(u,witness));
 }
 const protocol=await client.getProtocolParameters(),plan=planJpgGeneralBatch(data,wallet.changeAddress,protocol,spec.action,selections,wallet.addresses??[]);
 for(const [i,item]of plan.items.entries()){const l=spec.listings[i]!;assertJpgGeneralBatchListing(l,item);if(!l.marketTerms||termsKey(l.marketTerms)!==termsKey(item.terms))throw new Error("JPG batch physical payouts or minimums changed after review.");}
 const forbidden=approvedFeeAuthorizationKeys("mainnet").map(legacyFeePolicy),service=buy?wallet.expectedServiceLovelace!:0n,serviceAddress=release.serviceAddress;
 if(buy&&plan.items.some(p=>p.manifest.offered.some(a=>forbidden.includes(a.unit.slice(0,56)))||p.priceAssets.some(a=>forbidden.includes(a.unit.slice(0,56)))||p.manifest.obligations.some(o=>jpgValuePaymentKey(o.address)===release.feeAuthorizationKeyHash)))throw new Error("JPG batch assets or recipients conflict with private fee authority.");
 const outputs=[...plan.outputs];if(outputs.some(p=>p.address===serviceAddress)||[wallet.changeAddress,...wallet.addresses??[]].includes(serviceAddress))throw new Error("JPG service aliases a batch recipient or wallet.");
 if(service>0n)outputs.push({address:serviceAddress,assets:Assets.fromLovelace(service),datum:serviceTag(),label:"Aggro service fee"});
 const expectedView=[...plan.presentation,...(buy?[{address:serviceAddress,lovelace:service.toString(),label:"Aggro service fee",side:"debit" as const}]:[])];
 if(payoutKey(input.intent.payouts)!==payoutKey(expectedView))throw new Error("JPG batch complete source review or service amount changed.");
 const script=await resolveVenueScript(client,original[0]!,new Map(),"mainnet");if(script._tag!=="PlutusV2"||ScriptHash.toHex(ScriptHash.fromScript(script))!==JPG_V2_HASH)throw new Error("JPG batch pinned program changed.");
 if(!client.getCurrentTime)throw new Error("JPG batch requires the authoritative chain clock.");
 const now=await client.getCurrentTime(),expiry=transactionValidityDeadline(now,wallet.feeQuote,input.network),from=now/1000n*1000n,until=expiry/1000n*1000n;if(until<=now)throw new Error("JPG batch fee quote expired.");
 let builder=client.newTx().collectFrom({inputs:original,redeemer:new Data.Constr({index:buy?1n:0n,fields:[]})}).attachScript({script}).addSigner({keyHash:KeyHash.fromHex(plan.requiredSigner)});
 for(const output of outputs)builder=builder.payToAddress({address:Address.fromBech32(output.address),assets:output.assets,datum:output.datum?new InlineDatum.InlineDatum({data:output.datum}):undefined,autoMinUtxo:false});
 const required=new Map(plan.priceAssets.map(a=>[a.unit,BigInt(a.quantity)])),funded=new Map<string,bigint>(),spends=wallet.operationWalletSpends??=new Map<string,Set<string>>();
 for(const u of input.available.filter(u=>ordinary(u,wallet)).sort((a,b)=>id(a).localeCompare(id(b)))){
  if([...required].every(([unit,q])=>(funded.get(unit)??0n)>=q))break;
  const outgoing=[...required].filter(([unit,q])=>(funded.get(unit)??0n)<q&&Assets.getByUnit(u.assets,unit)>0n).map(([unit])=>unit);if(!outgoing.length)continue;
  if(spends.has(id(u)))throw new Error("JPG batch ordinary payment input was already selected.");builder=builder.collectFrom({inputs:[u]});spends.set(id(u),new Set(outgoing));for(const unit of required.keys())funded.set(unit,(funded.get(unit)??0n)+Assets.getByUnit(u.assets,unit));
 }
 if([...required].some(([unit,q])=>(funded.get(unit)??0n)<q))throw new Error("Wallet lacks both sources' complete named and wildcard consideration.");
 wallet.operationForeign=true;wallet.operationDatums=witnesses;wallet.operationOutputCount=outputs.length;wallet.operationValidity={from,until};
 const operation:JpgGeneralBatchOperation={sources:original,selections,plan,witnesses,serviceAddress,service,session:sessionKey(wallet),validity:{from,until}};
 const built=await input.finish(client,builder,wallet,input.available.filter(u=>ordinary(u,wallet)));
 if(bytesToHex(blake2b(transactionBodyBytes(built.cbor),{dkLen:32}))!==built.hash||JSON.stringify(buy&&spec.action==="buy"?spec.selectedPayments??[]:[])!==JSON.stringify(selections))throw new Error("JPG batch original body or payment choices changed during construction.");
 await assertFinalJpgGeneralBatchOperation(client,decodeDatumTransaction(built.cbor),wallet,operation);return built;
}

export async function assertFinalJpgGeneralBatchOperation(client:ChainClient,tx:Transaction.Transaction,wallet:BuildWallet,operation:JpgGeneralBatchOperation):Promise<void>{
 const buy=operation.plan.action==="buy",quote=wallet.feeQuote;
 if(sessionKey(wallet)!==operation.session||buy&&!quote||!buy&&quote!==undefined||wallet.operationLegacy||wallet.operationLegacySettlement||tx.body.mint||tx.witnessSet.nativeScripts?.length||tx.body.validityIntervalStart===undefined||tx.body.ttl===undefined||Time.slotToUnixTime(tx.body.validityIntervalStart,mainnet.slotConfig)!==operation.validity.from||Time.slotToUnixTime(tx.body.ttl,mainnet.slotConfig)!==operation.validity.until)throw new Error("JPG batch session, mint, authority or validity changed.");
 const refs=[...new Map([...tx.body.inputs,...tx.body.collateralInputs??[],...tx.body.referenceInputs??[]].map(r=>[id(r),r])).values()],live=await client.getUtxosByOutRef(refs),sourceIds=new Set(operation.sources.map(id));
 if(live.length!==refs.length||new Set(live.map(id)).size!==refs.length||live.some(u=>!refs.some(r=>id(r)===id(u)))||new Set(tx.body.inputs.map(id)).size!==tx.body.inputs.length)throw new Error("JPG batch source or funding input identity changed.");
 const fresh:JpgValueSource[]=[];
 for(const [i,original]of operation.sources.entries()){
  const source=live.find(u=>id(u)===id(original)),wanted=operation.plan.items[i]!.order.source;
  if(!source||!tx.body.inputs.some(r=>id(r)===id(original))||tx.body.collateralInputs?.some(r=>id(r)===id(original))||tx.body.referenceInputs?.some(r=>id(r)===id(original))||valueKey(source.assets)!==valueKey(original.assets)||Address.toBech32(source.address)!==wanted.sourceAddress||source.scriptRef)throw new Error("JPG batch complete original source changed.");
  const witness=source.datumOption?._tag==="DatumHash"&&client.datumByHash?authenticateDatum((await client.datumByHash(DatumHash.toHex(source.datumOption))).cbor,DatumHash.toHex(source.datumOption)):undefined,data=jpgValueSourceFromUtxo(source,witness);
  if(data.datumType!==wanted.datumType||data.datumHash!==wanted.datumHash||data.datumCbor!==wanted.datumCbor)throw new Error("JPG batch original authenticated datum changed.");fresh.push(data);
 }
 const plan=planJpgGeneralBatch(fresh,wallet.changeAddress,await client.getProtocolParameters(),operation.plan.action,operation.selections,wallet.addresses??[]),outputs=[...plan.outputs,...(operation.service>0n?[{address:operation.serviceAddress,assets:Assets.fromLovelace(operation.service),datum:serviceTag(),label:"Aggro service fee"}]:[])];
 for(const [i,out]of outputs.entries()){const actual=tx.body.outputs[i];if(!actual||Address.toBech32(actual.address)!==out.address||valueKey(actual.assets)!==valueKey(out.assets)||actual.scriptRef||(out.datum?actual.datumOption?._tag!=="InlineDatum"||!Data.equals(actual.datumOption.data,out.datum):actual.datumOption!==undefined))throw new Error("JPG batch payout, delivery, source refund or minimum changed.");}
 if(tx.body.outputs.slice(outputs.length).some(o=>Address.toBech32(o.address)!==wallet.changeAddress||o.datumOption||o.scriptRef))throw new Error("JPG batch funding remainder must return as active-wallet change.");
 const signers=new Set([plan.requiredSigner,...(quote?[quote.feeAuthorizationKeyHash!,...(quote.holderEvidence??[]).map(e=>e.holderPaymentKey)]:[])]);
 for(const ref of tx.body.inputs){const u=live.find(u=>id(u)===id(ref))!;if(sourceIds.has(id(u)))continue;if(!ordinary(u,wallet))throw new Error("JPG batch funding is not ordinary connected-wallet Value.");signers.add(jpgValuePaymentKey(Address.toBech32(u.address))!);}
 const actualSigners=tx.body.requiredSigners?.map(k=>KeyHash.toHex(k))??[];if(actualSigners.length!==signers.size||actualSigners.some(k=>!signers.has(k)))throw new Error("JPG batch required signers changed.");
 for(const ref of tx.body.collateralInputs??[]){const u=live.find(u=>id(u)===id(ref))!;if(sourceIds.has(id(u))||!ordinary(u,wallet))throw new Error("JPG batch collateral source changed.");}
 for(const ref of tx.body.referenceInputs??[])if(!(quote?.holderEvidence??[]).some(e=>`${e.outRef.txHash}#${e.outRef.index}`===id(ref)))throw new Error("JPG batch contains an unrelated reference input.");
 const redeemers=transactionRedeemers(tx);if(redeemers.length!==2||tx.witnessSet.plutusV1Scripts?.length||tx.witnessSet.plutusV3Scripts?.length||tx.witnessSet.plutusV2Scripts?.length!==1||ScriptHash.toHex(ScriptHash.fromScript(tx.witnessSet.plutusV2Scripts[0]!))!==JPG_V2_HASH)throw new Error("JPG batch canonical source program changed.");
 for(const source of operation.sources){const index=BigInt(tx.body.inputs.findIndex(r=>id(r)===id(source))),found=redeemers.filter(r=>r.tag==="spend"&&r.index===index),data=found[0]?.data;if(found.length!==1||!(data instanceof Data.Constr)||data.index!==(buy?1n:0n)||data.fields.length!==0)throw new Error("JPG batch original grouped action or source redeemer changed.");}
 const datums=datumWitnessPreimages(serializeDatumTransaction(tx)),expected=[...new Set(operation.witnesses.map(w=>w.cbor))].sort();if(JSON.stringify([...datums].sort())!==JSON.stringify(expected))throw new Error("JPG batch original datum preimages changed.");
 const balance=new Map<string,bigint>(),add=(v:Assets.Assets,sign:bigint)=>{for(const unit of Assets.getUnits(v))balance.set(unit,(balance.get(unit)??0n)+sign*Assets.getByUnit(v,unit));};for(const ref of tx.body.inputs)add(live.find(u=>id(u)===id(ref))!.assets,1n);for(const out of tx.body.outputs)add(out.assets,-1n);balance.set("lovelace",(balance.get("lovelace")??0n)-tx.body.fee);if([...balance.values()].some(q=>q!==0n))throw new Error("JPG batch final body does not conserve complete source and wallet Value.");
}
