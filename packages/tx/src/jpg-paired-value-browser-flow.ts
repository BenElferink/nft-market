import { Address, Assets, Data, DatumHash, KeyHash, ScriptHash, Time, TransactionHash, TransactionInput, mainnet, type Transaction, type UTxO } from "@evolution-sdk/evolution";
import { blake2b } from "@noble/hashes/blake2.js";
import { marketProfileCan, type Listing, type Payout, type TxIntent, type MarketPaymentSelection } from "@aggro/types";
import type { BuildWallet, BuiltTx, finishTransaction } from "./build-tx.ts";
import type { ChainClient } from "./evolution.ts";
import type { NetworkId } from "./network.ts";
import { authenticateDatum, decodeDatumTransaction, datumWitnessPreimages, serializeDatumTransaction, transactionRedeemers, type AuthenticatedDatum } from "./datum-witness.ts";
import { transactionBodyBytes } from "./cbor-slices.ts";
import { bytesToHex } from "./hex.ts";
import { jpgValueSourceFromUtxo, jpgValuePaymentKey, parseJpgValueAsk } from "./jpg-value-ask.ts";
import { marketOrderManifestKey } from "./market-order-manifest.ts";
import { planJpgPairedValue, type JpgPairedValueSettlement } from "./jpg-paired-value.ts";
import { assertPreparedForeignTerms } from "./foreign-settlement.ts";
import { approvedFeeAuthorizationKeys } from "./approved-release.ts";
import { legacyFeePolicy } from "./legacy-fee-authorization.ts";
import { contractRelease } from "./scripts.ts";
import { resolveVenueScript } from "./venue-spend.ts";
import { JPG_V2_HASH } from "./jpg-market.ts";
const id=(r:{transactionId:TransactionHash.TransactionHash;index:bigint})=>`${TransactionHash.toHex(r.transactionId)}#${r.index}`;
const refId=(r:{txHash:string;index:number})=>`${r.txHash}#${r.index}`;
const assets=(v:Assets.Assets)=>Assets.getUnits(v).filter(u=>u!=="lovelace").sort().map(unit=>({unit,quantity:Assets.getByUnit(v,unit).toString()}));
const valueKey=(v:Assets.Assets)=>JSON.stringify([Assets.lovelaceOf(v).toString(),assets(v)]);
const payoutKey=(p:readonly Payout[])=>JSON.stringify(p.map(p=>[p.address,p.lovelace,p.label??"",p.side??"",p.assets??[]]));
const session=(w:BuildWallet)=>JSON.stringify([w.changeAddress,w.addresses??[],w.feeQuote??null,w.operationServiceRequired,w.expectedServiceLovelace?.toString()]);
const ordinary=(u:UTxO.UTxO,w:BuildWallet)=>!u.datumOption&&!u.scriptRef&&u.address.networkId===1&&jpgValuePaymentKey(Address.toBech32(u.address))!==null&&[w.changeAddress,...w.addresses??[]].some(a=>jpgValuePaymentKey(a)===jpgValuePaymentKey(Address.toBech32(u.address)));
const termsKey=(t:Listing["marketTerms"])=>JSON.stringify(t&&[t.payouts,t.sellerLovelace,t.royaltyLovelace,t.venueFeeLovelace,t.depositLovelace,t.escrowLovelace,t.nftDepositLovelace]);
const askTerms=(source:ReturnType<typeof jpgValueSourceFromUtxo>)=>({payouts:[],sellerLovelace:"0",royaltyLovelace:"0",venueFeeLovelace:"0",depositLovelace:source.inputLovelace.toString(),escrowLovelace:source.inputLovelace.toString(),nftDepositLovelace:"0"});

export async function buildJpgPairedValueOperation(input:{client:ChainClient;wallet:BuildWallet;available:UTxO.UTxO[];network:NetworkId;intent:TxIntent;finish:typeof finishTransaction}):Promise<BuiltTx>{
 const {client,wallet,intent}=input,b=intent.build;
 if(input.network!=="mainnet"||!b||b.action!=="accept-offer"||!b.listing||b.offer.marketProfile!=="jpg-v2-swap"||b.listing.marketProfile!=="jpg-v2-swap"||b.offer.venue!=="jpg-v2"||b.listing.venue!=="jpg-v2"||b.selectedReceives?.length||b.assetUnit&&b.assetUnit!==b.listing.asset.unit||!marketProfileCan("jpg-v2-swap","acceptOffer")||wallet.feeQuote||wallet.operationServiceRequired!==false||wallet.expectedServiceLovelace!==0n)throw new Error("JPG pair requires its exact two-source service-free operation.");
 const review=JSON.stringify(intent),release=contractRelease("mainnet"),selections=structuredClone(b.selectedPayments??[]),cache=new Map(),sources:UTxO.UTxO[]=[],witnesses:AuthenticatedDatum[]=[];
 const resolve=async(expected:{utxo:{txHash:string;index:number};marketAddress?:string})=>{
  const r=expected.utxo;if(!/^[a-f0-9]{64}$/.test(r.txHash)||!Number.isSafeInteger(r.index)||r.index<0||r.index>65535)throw new Error("Invalid JPG pair source reference.");
  const rows=await client.getUtxosByOutRef([new TransactionInput.TransactionInput({transactionId:TransactionHash.fromHex(r.txHash),index:BigInt(r.index)})]),u=rows[0];
  if(rows.length!==1||!u||id(u)!==refId(r)||u.scriptRef||Address.toBech32(u.address)!==expected.marketAddress)throw new Error("Original JPG paired full source changed.");
  const witness=u.datumOption?._tag==="DatumHash"&&client.datumByHash?authenticateDatum((await client.datumByHash(DatumHash.toHex(u.datumOption))).cbor,DatumHash.toHex(u.datumOption)):undefined;
  const script=await resolveVenueScript(client,u,cache,"mainnet");if(script._tag!=="PlutusV2"||ScriptHash.toHex(ScriptHash.fromScript(script))!==JPG_V2_HASH)throw new Error("JPG paired exact program changed.");
  sources.push(u);if(witness)witnesses.push(witness);return {u,view:jpgValueSourceFromUtxo(u,witness),script};
 };
 const offer=await resolve(b.offer),ask=await resolve(b.listing),settlement=planJpgPairedValue(ask.view,offer.view,wallet.changeAddress,await client.getProtocolParameters(),selections,wallet.addresses??[]),o=settlement.order;
 let native:Listing["nativePrice"];try{native=parseJpgValueAsk(ask.view).nativePrice;}catch{/* Broader raw Value asks have no scalar native price. */}
 if(!b.offer.marketOrder||marketOrderManifestKey(b.offer.marketOrder)!==marketOrderManifestKey(settlement.manifest)||b.offer.recoveryOnly||b.offer.amountAssets?.length||b.offer.amountLovelace!==o.price.toString()||b.offer.offeror!==o.manifest.refundAddress||b.offer.kind!==o.kind||b.offer.policyId!==o.policyId||(b.offer.assetName??"")!==(o.assetName??"")||b.offer.targetListing||!b.listing.marketOrder||marketOrderManifestKey(b.listing.marketOrder)!==marketOrderManifestKey(settlement.askManifest)||Boolean(b.listing.recoveryOnly)!==Boolean(settlement.ask.recoveryOnly)||b.listing.marketOwnerKey!==settlement.ask.manifest.makerAuthority||b.listing.seller!==settlement.ask.manifest.refundAddress||b.listing.asset.unit!==b.listing.asset.policyId+b.listing.asset.assetName||b.listing.collectionPolicyId!==b.listing.asset.policyId||b.listing.asset.quantity!==ask.view.inputAssets.find(a=>a.unit===b.listing!.asset.unit)?.quantity||JSON.stringify(b.listing.nativePrice)!==JSON.stringify(native)||termsKey(b.listing.marketTerms)!==termsKey(askTerms(ask.view)))throw new Error("JPG paired original manifests, source roles or raw asset review changed.");
 const keys=[wallet.changeAddress,...wallet.addresses??[]].map(jpgValuePaymentKey),authority=release.feeAuthorizationKeyHash;
 if(keys.includes(authority??"")||keys.includes(o.manifest.makerAuthority)||o.manifest.obligations.some(p=>{const key=jpgValuePaymentKey(p.address);return key!==null&&(keys.includes(key)&&((p.exact.assets?.length??0)>0||(p.wildcards?.length??0)>0)||key===authority);})||settlement.outputs.some(p=>p.address===release.serviceAddress))throw new Error("JPG paired actor or payout conflicts with an authority role.");
 const forbidden=approvedFeeAuthorizationKeys("mainnet").map(legacyFeePolicy);
 if(settlement.requestedAssets.some(a=>forbidden.some(p=>a.unit.startsWith(p))))throw new Error("Fee authority receipts cannot fulfill a JPG pair.");
 assertPreparedForeignTerms(b.offer,settlement);
 if(payoutKey(intent.payouts)!==payoutKey(settlement.presentation))throw new Error("JPG pair full receive/pay/refund confirmation changed.");
 let builder=client.newTx().collectFrom({inputs:sources,redeemer:new Data.Constr({index:1n,fields:[]})}).attachScript({script:offer.script}).addSigner({keyHash:KeyHash.fromHex(settlement.requiredSigner)});
 for(const p of settlement.outputs)builder=builder.payToAddress({address:Address.fromBech32(p.address),assets:p.assets,autoMinUtxo:false});
 const required=new Map(settlement.walletAssets.map(a=>[a.unit,BigInt(a.quantity)])),funded=new Map<string,bigint>(),signers=[settlement.requiredSigner],spends=wallet.operationWalletSpends??=new Map();
 for(const u of input.available.filter(u=>ordinary(u,wallet)).sort((a,b)=>id(a).localeCompare(id(b)))){
  if([...required].every(([unit,q])=>(funded.get(unit)??0n)>=q))break;
  const outgoing=[...required].filter(([unit,q])=>(funded.get(unit)??0n)<q&&Assets.getByUnit(u.assets,unit)>0n).map(([unit])=>unit);
  if(!outgoing.length)continue;if(spends.has(id(u)))throw new Error("JPG supplementary source already selected.");
  builder=builder.collectFrom({inputs:[u]});spends.set(id(u),new Set(outgoing));const key=jpgValuePaymentKey(Address.toBech32(u.address))!;signers.push(key);builder=builder.addSigner({keyHash:KeyHash.fromHex(key)});
  for(const unit of required.keys())funded.set(unit,(funded.get(unit)??0n)+Assets.getByUnit(u.assets,unit));
 }
 if([...required].some(([unit,q])=>(funded.get(unit)??0n)<q))throw new Error("Connected wallet lacks the explicit JPG supplemental raw quantities.");
 if(!client.getCurrentTime)throw new Error("Authoritative JPG pair clock unavailable.");
 const now=await client.getCurrentTime(),from=now/1000n*1000n,until=(now+300000n)/1000n*1000n;
 wallet.operationForeign=true;wallet.operationDatums=witnesses;wallet.operationOutputCount=settlement.outputs.length;wallet.operationValidity={from,until};
 const op={sources,settlement,selections,signers:[...new Set(signers)],from,until,session:session(wallet)};
 const built=await input.finish(client,builder,wallet,input.available.filter(u=>ordinary(u,wallet)));
 if(review!==JSON.stringify(intent)||built.hash!==bytesToHex(blake2b(transactionBodyBytes(built.cbor),{dkLen:32})))throw new Error("JPG pair original body or confirmation changed.");
 await assertFinalJpgPairedValue(client,decodeDatumTransaction(built.cbor),wallet,op);
 if(review!==JSON.stringify(intent))throw new Error("JPG paired reviewed selection changed after source readback.");
 return built;
}

type Operation={sources:UTxO.UTxO[];settlement:JpgPairedValueSettlement;selections:MarketPaymentSelection[];signers:string[];from:bigint;until:bigint;session:string};
export async function assertFinalJpgPairedValue(client:ChainClient,tx:Transaction.Transaction,wallet:BuildWallet,op:Operation):Promise<void>{
 if(session(wallet)!==op.session||wallet.feeQuote||wallet.operationLegacy||wallet.operationLegacySettlement||tx.body.mint||tx.witnessSet.nativeScripts?.length||tx.body.referenceInputs?.length||tx.body.validityIntervalStart===undefined||tx.body.ttl===undefined||Time.slotToUnixTime(tx.body.validityIntervalStart,mainnet.slotConfig)!==op.from||Time.slotToUnixTime(tx.body.ttl,mainnet.slotConfig)!==op.until)throw new Error("JPG pair final session, mint, reference or validity changed.");
 const signers=tx.body.requiredSigners?.map(k=>KeyHash.toHex(k))??[];
 if(signers.length!==op.signers.length||signers.some(k=>!op.signers.includes(k)))throw new Error("JPG pair signer roles changed.");
 const refs=[...new Map([...tx.body.inputs,...tx.body.collateralInputs??[]].map(r=>[id(r),r])).values()],live=await client.getUtxosByOutRef(refs);
 if(live.length!==refs.length||new Set(live.map(id)).size!==refs.length||new Set(tx.body.inputs.map(id)).size!==tx.body.inputs.length||live.some(u=>!refs.some(r=>id(r)===id(u))))throw new Error("JPG pair final source/funding resolution changed.");
 const fresh=[];for(const original of op.sources){
  const u=live.find(u=>id(u)===id(original));if(!u||!tx.body.inputs.some(r=>id(r)===id(u))||tx.body.collateralInputs?.some(r=>id(r)===id(u))||u.scriptRef||Address.toBech32(u.address)!==Address.toBech32(original.address)||valueKey(u.assets)!==valueKey(original.assets))throw new Error("JPG paired original complete Value changed.");
  const witness=u.datumOption?._tag==="DatumHash"&&client.datumByHash?authenticateDatum((await client.datumByHash(DatumHash.toHex(u.datumOption))).cbor,DatumHash.toHex(u.datumOption)):undefined;
  fresh.push(jpgValueSourceFromUtxo(u,witness));
 }
 for(const [index,old]of [op.settlement.order.source,op.settlement.ask.source].entries()){const f=fresh[index]!;if(f.datumType!==old.datumType||f.datumCbor!==old.datumCbor||f.datumHash!==old.datumHash)throw new Error("Original paired JPG datum changed.");}
 const expected=planJpgPairedValue(fresh[1]!,fresh[0]!,wallet.changeAddress,await client.getProtocolParameters(),op.selections,wallet.addresses??[]);
 if(marketOrderManifestKey(expected.askManifest)!==marketOrderManifestKey(op.settlement.askManifest)||marketOrderManifestKey(expected.manifest)!==marketOrderManifestKey(op.settlement.manifest))throw new Error("JPG source/funding allocation changed.");
 for(const[index,p]of expected.outputs.entries()){const actual=tx.body.outputs[index];if(!actual||Address.toBech32(actual.address)!==p.address||valueKey(actual.assets)!==valueKey(p.assets)||actual.scriptRef||actual.datumOption)throw new Error("JPG paired requested raw Values, residual, refund or minimum changed.");}
 if(tx.body.outputs.slice(expected.outputs.length).some(p=>Address.toBech32(p.address)!==wallet.changeAddress||p.datumOption||p.scriptRef))throw new Error("JPG unused funding must return to ordinary active-wallet change.");
 for(const r of [...tx.body.inputs,...tx.body.collateralInputs??[]]){const u=live.find(u=>id(u)===id(r));if(!u||!op.sources.some(s=>id(s)===id(u))&&!ordinary(u,wallet))throw new Error("JPG pair supplemental funding is not ordinary connected-wallet Value.");}
 const redeemers=transactionRedeemers(tx);
 if(redeemers.length!==2||op.sources.some(source=>{const r=redeemers.find(r=>r.tag==="spend"&&r.index===BigInt(tx.body.inputs.findIndex(i=>id(i)===id(source))));return !r||!(r.data instanceof Data.Constr)||r.data.index!==1n||r.data.fields.length!==0;})||tx.witnessSet.plutusV1Scripts?.length||tx.witnessSet.plutusV3Scripts?.length||tx.witnessSet.plutusV2Scripts?.length!==1||ScriptHash.toHex(ScriptHash.fromScript(tx.witnessSet.plutusV2Scripts[0]!))!==JPG_V2_HASH)throw new Error("JPG paired exact C1 programs or indices changed.");
 const wanted=[...new Set(fresh.filter(s=>s.datumType==="hash").map(s=>s.datumCbor))].sort(),actual=datumWitnessPreimages(serializeDatumTransaction(tx)).sort();
 if(JSON.stringify(wanted)!==JSON.stringify(actual))throw new Error("JPG pair original wire datum witnesses changed.");
 const balance=new Map<string,bigint>(),add=(v:Assets.Assets,s:bigint)=>{for(const u of Assets.getUnits(v))balance.set(u,(balance.get(u)??0n)+s*Assets.getByUnit(v,u));};
 for(const r of tx.body.inputs)add(live.find(u=>id(u)===id(r))!.assets,1n);for(const p of tx.body.outputs)add(p.assets,-1n);balance.set("lovelace",(balance.get("lovelace")??0n)-tx.body.fee);
 if([...balance.values()].some(q=>q!==0n))throw new Error("JPG paired complete ADA/native Value is not conserved.");
}

/** Refresh the full source before selection, including specialized singleton
 * listings whose older public projection has no generic manifest. */
export async function loadJpgPairedListing(client:ChainClient,listing:Listing):Promise<Listing>{
 if(listing.venue!=="jpg-v2"||listing.marketProfile!=="jpg-v2-swap")throw new Error("Choose a JPG V2 owner source.");
 const rows=await client.getUtxosByOutRef([new TransactionInput.TransactionInput({transactionId:TransactionHash.fromHex(listing.utxo.txHash),index:BigInt(listing.utxo.index)})]),u=rows[0];
 if(rows.length!==1||!u||id(u)!==refId(listing.utxo)||u.scriptRef||Address.toBech32(u.address)!==listing.marketAddress)throw new Error("Original listed JPG source is unavailable.");
 const witness=u.datumOption?._tag==="DatumHash"&&client.datumByHash?authenticateDatum((await client.datumByHash(DatumHash.toHex(u.datumOption))).cbor,DatumHash.toHex(u.datumOption)):undefined;
 const source=jpgValueSourceFromUtxo(u,witness),ask=(await import("./jpg-paired-value.ts")).parseJpgPairedSource(source);
 if(listing.marketOwnerKey!==ask.manifest.makerAuthority||listing.seller!==ask.manifest.refundAddress||listing.asset.quantity!==source.inputAssets.find(a=>a.unit===listing.asset.unit)?.quantity||Boolean(listing.recoveryOnly)!==Boolean(ask.recoveryOnly))throw new Error("Listed JPG owner, complete source or recovery terms changed.");
 return {...listing,marketOrder:ask.manifest};
}
