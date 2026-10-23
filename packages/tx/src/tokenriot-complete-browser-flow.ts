import { tokenRiotRawPeerView } from "./tokenriot-raw-peer.ts";
import { blake2b } from "@noble/hashes/blake2.js";
import { bytesToHex } from "./hex.ts";
import { transactionBodyBytes } from "./cbor-slices.ts";
import { Address, Assets, Data, InlineDatum, KeyHash, ScriptHash, Time, Transaction, TransactionHash, TransactionInput, mainnet, type UTxO } from "@evolution-sdk/evolution";
import { marketProfileByHash, marketProfileCan, type Listing, type Offer, type Payout, type TxBuildSpec, type TxIntent } from "@aggro/types";
import type { BuildWallet, BuiltTx, finishTransaction } from "./build-tx.ts";
import type { ChainClient } from "./evolution.ts";
import type { NetworkId } from "./network.ts";
import { paymentKeyHashHex } from "./address.ts";
import { transactionRedeemers } from "./datum-witness.ts";
import { serviceTag } from "./plutus-data.ts";
import { approvedFeeAuthorizationKeys } from "./approved-release.ts";
import { legacyFeePolicy } from "./legacy-fee-authorization.ts";
import { paymentScriptHash, resolveTokenRiotConfiguration, resolveVenueScript, tokenRiotInputFromUtxo } from "./venue-spend.ts";
import { TOKENRIOT_MARKET_HASH, assertTokenRiotInputComposition, tokenRiotOutsideTimeLock, tokenRiotPayToAddress } from "./tokenriot-market.ts";
import { marketOrderManifestKey } from "./market-order-manifest.ts";
import { authenticateTokenRiotCompleteOrder, tokenRiotCommercialPrice, parseTokenRiotValueOrder, planTokenRiotCompleteBuy, planTokenRiotCompleteOffer, planTokenRiotCompleteRemove, tokenRiotCompletePaymentUnit, tokenRiotCompleteView, type TokenRiotCompletePlan } from "./tokenriot-complete-value.ts";
import type { ForeignTerms } from "./foreign-settlement.ts";
import { transactionValidityDeadline } from "./transaction-validity.ts";
const id = (r: {transactionId:TransactionHash.TransactionHash;index:bigint})=>`${TransactionHash.toHex(r.transactionId)}#${r.index}`;
const refId = (r:{txHash:string;index:number})=>`${r.txHash}#${r.index}`;
const rows=(v:Assets.Assets)=>Assets.getUnits(v).filter(u=>u!=="lovelace").sort().map(unit=>({unit,quantity:Assets.getByUnit(v,unit).toString()}));
const assetKey=(v:readonly{unit:string;quantity:string|bigint}[]|undefined)=>JSON.stringify([...(v??[])].map(a=>({unit:a.unit,quantity:a.quantity.toString()})).sort((a,b)=>a.unit.localeCompare(b.unit)));
const valueKey=(v:Assets.Assets)=>JSON.stringify([Assets.lovelaceOf(v).toString(),assetKey(rows(v))]);
const payoutKey=(v:readonly Payout[])=>JSON.stringify(v.map(p=>({address:p.address,lovelace:p.lovelace,assets:assetKey(p.assets),label:p.label??"",side:p.side??""})));
const termsKey=(t:ForeignTerms|undefined)=>JSON.stringify(t&&{payouts:t.payouts.map(p=>({address:p.address,lovelace:p.lovelace,assets:assetKey(p.assets),label:p.label??""})),seller:t.sellerLovelace,royalty:t.royaltyLovelace,fee:t.venueFeeLovelace,deposit:t.depositLovelace,escrow:t.escrowLovelace,nft:t.nftDepositLovelace});
const sessionKey=(w:BuildWallet)=>JSON.stringify([w.changeAddress,w.addresses,w.feeQuote,w.expectedServiceAddress,w.expectedServiceLovelace?.toString(),w.operationServiceRequired]);
function ordinary(u:UTxO.UTxO,w:BuildWallet):boolean{return u.address.networkId===1 && !u.datumOption && !u.scriptRef && [w.changeAddress,...w.addresses??[]].some(a=>paymentKeyHashHex(a)!==null && paymentKeyHashHex(a)===paymentKeyHashHex(Address.toBech32(u.address)));}
export function isTokenRiotCompleteBuild(spec:TxBuildSpec):boolean{
 if(spec.action==="buy"||spec.action==="unlist")return spec.listings.some(l=>l.marketProfile==="tokenriot-market"&&l.marketOrder?.profile==="tokenriot-market");
 return (spec.action==="accept-offer"||spec.action==="cancel-offer") && (spec.offer.marketOrder?.profile==="tokenriot-market" || spec.action==="accept-offer"&&spec.listing?.marketOrder?.profile==="tokenriot-market");
}
export async function buildTokenRiotCompleteOperation(opts:{client:ChainClient;network:NetworkId;wallet:BuildWallet;available:UTxO.UTxO[];intent:TxIntent;finish:typeof finishTransaction}):Promise<BuiltTx>{
 const {client,wallet,intent}=opts,spec=intent.build;
 if(opts.network!=="mainnet"||!spec||!isTokenRiotCompleteBuild(spec)||!client.getCurrentTime)throw new Error("Token Riot complete Value requires its exact mainnet action and clock.");
 if(spec.action!=="buy"&&spec.action!=="unlist"&&spec.action!=="accept-offer"&&spec.action!=="cancel-offer")throw new Error("Unsupported complete Value action.");
 const originalReview=JSON.stringify(intent),session=sessionKey(wallet),action=spec.action;
 const now=await client.getCurrentTime(),expiry=transactionValidityDeadline(now,wallet.feeQuote,opts.network),validity={from:now/1000n*1000n,until:expiry/1000n*1000n};
 if(validity.until<=now)throw new Error("Token Riot validity expired.");
 const cache=new Map(),sources:UTxO.UTxO[]=[];
 const resolve=async(expected:Pick<Listing|Offer,"utxo"|"venue"|"marketProfile"|"marketAddress">,operation:"buy"|"unlist"|"acceptOffer"|"cancelOffer")=>{
  const found=await client.getUtxosByOutRef([new TransactionInput.TransactionInput({transactionId:TransactionHash.fromHex(expected.utxo.txHash),index:BigInt(expected.utxo.index)})]);
  const u=found[0];if(found.length!==1||!u||id(u)!==refId(expected.utxo)||u.scriptRef)throw new Error("Token Riot original complete source changed or is no longer live.");
  const script=await resolveVenueScript(client,u,cache,"mainnet"),profile=marketProfileByHash(paymentScriptHash(u),script._tag,"mainnet");
  if(!profile||profile.id!=="tokenriot-market"||expected.venue!=="tokenriot"||expected.marketProfile!==profile.id||expected.marketAddress!==Address.toBech32(u.address)||!marketProfileCan(profile.id,operation))throw new Error("Token Riot source profile or action changed.");
  const source=tokenRiotInputFromUtxo(u),auth=authenticateTokenRiotCompleteOrder(source);sources.push(u);return {u,script,source,auth};
 };
 const ownerWallet=(key:string)=>{const found=[wallet.changeAddress,...wallet.addresses??[]].find(a=>paymentKeyHashHex(a)===key);if(!found)throw new Error("Token Riot requires its datum owner payment key.");return found;};
 let configuration:Awaited<ReturnType<typeof resolveTokenRiotConfiguration>>|undefined;
 const config=async()=>configuration??=await resolveTokenRiotConfiguration(client,"mainnet",cache);
 const checkListing=(listing:Listing,source:ReturnType<typeof tokenRiotInputFromUtxo>)=>{
  const o=parseTokenRiotValueOrder(source),given=listing.marketOrder?structuredClone(listing.marketOrder):undefined;
  if(!given)throw new Error("Complete Token Riot source manifest is required.");
  delete given.sourceAllocations;delete given.walletFunding;if(action==="unlist")given.offered=o.manifest.offered;
  const member=o.manifest.offered.find(a=>a.unit===listing.asset.unit),d=o.datum;
  const native=d.kind==="ask"&&tokenRiotCommercialPrice(d)&&d.payment.policyId?{policyId:d.payment.policyId,assetName:d.payment.assetName,quantity:d.payment.amount.toString(),anyToken:d.payment.anyToken!==0n}:undefined;
  if(marketOrderManifestKey(given)!==marketOrderManifestKey(o.manifest)||Boolean(listing.recoveryOnly)!==(d.kind==="ask"&&!tokenRiotCommercialPrice(d))||action==="buy"&&listing.recoveryOnly||listing.seller!==o.manifest.refundAddress||listing.marketOwnerKey!==o.manifest.makerAuthority||!member||listing.asset.policyId+listing.asset.assetName!==member.unit||listing.asset.quantity!==member.quantity||listing.collectionPolicyId!==member.unit.slice(0,56)||JSON.stringify(listing.nativePrice)!==JSON.stringify(native))throw new Error("Token Riot complete source or focused raw member changed.");
  return o;
 };
 let rawPeer=false;
 let complete:TokenRiotCompletePlan,review:Listing|Offer,script:Awaited<ReturnType<typeof resolveVenueScript>>;
 if(spec.action==="buy"||spec.action==="unlist"){
  if(spec.listings.length!==1)throw new Error("Token Riot complete source requires one operation.");
  const listing=spec.listings[0]!,r=await resolve(listing,spec.action),o=checkListing(listing,r.source);review=listing;script=r.script;
  if(spec.action==="buy"){
   const choice=tokenRiotCompletePaymentUnit(o,spec.selectedPayments??[],spec.selectedPaymentUnit);
   if(spec.selectedReceives?.length&&assetKey(spec.selectedReceives)!==assetKey(o.manifest.offered))throw new Error("Token Riot delivers every reviewed source native unit.");
   complete=planTokenRiotCompleteBuy({order:r.source,configuration:(await config()).authenticated.input,buyerAddress:wallet.changeAddress,selectedPaymentUnit:choice,validity});
  }else{
   if(o.datum.kind!=="ask")throw new Error("Expected Swappable source.");
   complete=planTokenRiotCompleteRemove({order:r.source,configuration:tokenRiotOutsideTimeLock(o.datum.time,validity)?undefined:(await config()).authenticated.input,walletAddress:ownerWallet(o.datum.owner.payment),validity});
  }
  if(!listing.marketOrder||marketOrderManifestKey(listing.marketOrder)!==marketOrderManifestKey(complete.manifest))throw new Error("Token Riot prepared complete source allocation changed.");
 }else{
  const offer=spec.offer,r=await resolve(offer,spec.action==="accept-offer"?"acceptOffer":"cancelOffer"),d=r.auth.datum;review=offer;script=r.script;
  if(d.kind!=="offer"||offer.kind!=="asset"||offer.offeror!==tokenRiotPayToAddress(d.owner)||offer.amountLovelace!==r.source.lovelace.toString()||assetKey(offer.amountAssets)!==assetKey(r.source.assets)||!offer.targetListing||refId(offer.targetListing)!==refId(d.target)||!offer.marketOrder)throw new Error("Token Riot complete offered Value or bound target changed.");
  if(spec.action==="cancel-offer"){
   complete=planTokenRiotCompleteRemove({order:r.source,walletAddress:ownerWallet(d.owner.payment),validity});
  }else if(spec.sourceOrder){
   const peer=spec.sourceOrder;
   if(spec.listing||spec.assetUnit||spec.selectedPayments?.length||spec.selectedReceives!==undefined||!offer.targetSourceOrder||offer.recoveryOnly||refId(peer.source.ref)!==refId(d.target))throw new Error("Token Riot raw peer requires the exact original ADA-only source without an NFT or partial selection.");
   const a=await resolve({utxo:peer.source.ref,venue:"tokenriot",marketProfile:peer.profile,marketAddress:peer.source.address},"acceptOffer"),o=parseTokenRiotValueOrder(a.source);
   const original=(m:typeof peer)=>{const copy=structuredClone(m);delete copy.sourceAllocations;delete copy.walletFunding;return marketOrderManifestKey(copy)===marketOrderManifestKey(o.manifest);};
   if(o.datum.kind!=="ask"||a.source.assets.length||!r.source.assets.length||!r.source.assets.some(a=>a.unit===offer.policyId+(offer.assetName??""))||!original(peer)||!original(offer.targetSourceOrder))throw new Error("Token Riot original raw peer Value, datum, owner or offered member changed.");
   complete=planTokenRiotCompleteOffer({ask:a.source,offer:r.source,configuration:(await config()).authenticated.input,walletAddress:ownerWallet(o.datum.owner.payment),validity});
   if(!complete.targetManifest||marketOrderManifestKey(peer)!==marketOrderManifestKey(complete.targetManifest))throw new Error("Token Riot prepared raw peer allocation changed.");
   rawPeer=true;
  }else{
   const listing=spec.listing;if(!listing||refId(listing.utxo)!==refId(d.target))throw new Error("Token Riot fill requires its exact live original ask.");
   const a=await resolve(listing,"acceptOffer"),o=checkListing(listing,a.source);
   if(o.datum.kind!=="ask"||!a.source.assets.some(x=>x.unit===offer.policyId+offer.assetName)||spec.assetUnit&&!a.source.assets.some(x=>x.unit===spec.assetUnit))throw new Error("Focused target is absent from the complete original source.");
   complete=planTokenRiotCompleteOffer({ask:a.source,offer:r.source,configuration:(await config()).authenticated.input,walletAddress:ownerWallet(o.datum.owner.payment),validity});
   if(!complete.targetManifest||!listing.marketOrder||marketOrderManifestKey(listing.marketOrder)!==marketOrderManifestKey(complete.targetManifest))throw new Error("Token Riot prepared target source allocation changed.");
   const zero:ForeignTerms={payouts:[],sellerLovelace:"0",royaltyLovelace:"0",venueFeeLovelace:"0",depositLovelace:a.source.lovelace.toString(),escrowLovelace:a.source.lovelace.toString(),nftDepositLovelace:"0"};
   if(termsKey(listing.marketTerms)!==termsKey(zero))throw new Error("Token Riot target escrow was counted as a second price.");
  }
  if(marketOrderManifestKey(offer.marketOrder)!==marketOrderManifestKey(complete.manifest))throw new Error("Token Riot prepared offered source allocation changed.");
 }
 const protocol=await client.getProtocolParameters(),view=rawPeer?tokenRiotRawPeerView(complete,protocol,wallet.changeAddress,tokenRiotInputFromUtxo(sources[0]!)):tokenRiotCompleteView(complete,protocol,wallet.changeAddress,action,tokenRiotInputFromUtxo(sources[0]!));
 if(termsKey(review.marketTerms)!==termsKey(view.terms)||payoutKey(intent.payouts.filter(p=>p.label!=="Aggro service fee"))!==payoutKey(view.payouts))throw new Error("Token Riot full Value confirmation or economic/minimum terms changed.");
 if(spec.action==="buy"&&(spec.listings[0]!.priceLovelace!==(complete.price+complete.royaltyLovelace+complete.venueFeeLovelace).toString()||assetKey(spec.listings[0]!.priceAssets)!==assetKey(complete.priceAssets)))throw new Error("Token Riot raw economic price changed.");
 const forbidden=approvedFeeAuthorizationKeys("mainnet").map(legacyFeePolicy);
 if(action==="buy"||action==="accept-offer"){
  if(sources.some(u=>rows(u.assets).some(a=>forbidden.some(p=>a.unit.startsWith(p))))||complete.priceAssets.some(a=>forbidden.some(p=>a.unit.startsWith(p))))throw new Error("Fee authorization receipts cannot be traded as Token Riot source or price.");
 }
 let builder=client.newTx().attachScript({script}).addSigner({keyHash:KeyHash.fromHex(complete.requiredSigner)});
 for(const spend of complete.spends){const u=sources.find(u=>id(u)===refId(spend.ref));if(!u)throw new Error("Token Riot source is missing.");builder=builder.collectFrom({inputs:[u],redeemer:spend.redeemer});}
 if(configuration)builder=builder.readFrom({referenceInputs:[configuration.utxo]});
 for(const output of view.outputs)builder=builder.payToAddress({address:Address.fromBech32(output.address),assets:output.assets,autoMinUtxo:false});
 const service=wallet.expectedServiceLovelace??0n;
 if(action==="buy"&&!wallet.operationServiceRequired||action!=="buy"&&service!==0n)throw new Error("Token Riot service mode changed.");
 if(service>0n){if(!wallet.expectedServiceAddress)throw new Error("Aggro service recipient unavailable.");builder=builder.payToAddress({address:Address.fromBech32(wallet.expectedServiceAddress),assets:Assets.fromLovelace(service),datum:new InlineDatum.InlineDatum({data:serviceTag()}),autoMinUtxo:false});}
 const required=new Map(action==="buy"?complete.priceAssets.map(a=>[a.unit,BigInt(a.quantity)] as const):[]),funded=new Map<string,bigint>(),spends=wallet.operationWalletSpends??=new Map<string,Set<string>>();
 for(const u of opts.available.filter(u=>ordinary(u,wallet)).sort((a,b)=>id(a).localeCompare(id(b)))){
  if([...required].every(([unit,q])=>(funded.get(unit)??0n)>=q))break;
  const debit=[...required].filter(([unit,q])=>(funded.get(unit)??0n)<q&&Assets.getByUnit(u.assets,unit)>0n).map(([unit])=>unit);if(!debit.length)continue;
  if(spends.has(id(u)))throw new Error("Native funding source already selected.");builder=builder.collectFrom({inputs:[u]});spends.set(id(u),new Set(debit));for(const unit of required.keys())funded.set(unit,(funded.get(unit)??0n)+Assets.getByUnit(u.assets,unit));
 }
 if([...required].some(([unit,q])=>(funded.get(unit)??0n)<q))throw new Error("Connected wallet lacks the complete native Token Riot price.");
 wallet.operationForeign=true;wallet.operationValidity=validity;wallet.operationOutputCount=view.outputs.length+(service>0n?1:0);
 const check=(tx:Transaction.Transaction)=>{
  if(sessionKey(wallet)!==session||JSON.stringify(intent)!==originalReview||tx.body.mint)throw new Error("Token Riot session, selection or reviewed source changed during construction.");
  const expectedSigners = new Set([complete.requiredSigner, ...(action === "buy" ? [wallet.feeQuote?.feeAuthorizationKeyHash ?? "", ...(wallet.feeQuote?.holderEvidence ?? []).map(e=>e.holderPaymentKey)] : [])]);
  const signers = tx.body.requiredSigners?.map(k=>KeyHash.toHex(k)) ?? [];
  if (expectedSigners.has("") || signers.length !== expectedSigners.size || signers.some(key=>!expectedSigners.has(key))) throw new Error("Token Riot final signer authority changed.");
  for(const [i,wanted]of view.outputs.entries()){const out=tx.body.outputs[i];if(!out||Address.toBech32(out.address)!==wanted.address||out.datumOption||out.scriptRef||valueKey(out.assets)!==valueKey(wanted.assets))throw new Error("Token Riot final complete recipient Value changed.");}
  const count=view.outputs.length+(service>0n?1:0);if(tx.body.outputs.slice(count).some(o=>Address.toBech32(o.address)!==wallet.changeAddress||o.datumOption||o.scriptRef))throw new Error("Unused native funding must return as ordinary active-wallet change.");
  if(tx.body.validityIntervalStart==null||tx.body.ttl==null||Time.slotToUnixTime(tx.body.validityIntervalStart,mainnet.slotConfig)!==validity.from||Time.slotToUnixTime(tx.body.ttl,mainnet.slotConfig)!==validity.until)throw new Error("Token Riot final validity changed.");
  const inputs=[...tx.body.inputs].sort((a,b)=>TransactionHash.toHex(a.transactionId).localeCompare(TransactionHash.toHex(b.transactionId))||Number(a.index-b.index)),reds=transactionRedeemers(tx);
  if(reds.length!==complete.spends.length)throw new Error("Token Riot spending action count changed.");
  for(const spend of complete.spends){const index=inputs.findIndex(r=>id(r)===refId(spend.ref)),red=reds.find(r=>r.tag==="spend"&&r.index===BigInt(index));if(!red||Data.toCBORHex(red.data)!==Data.toCBORHex(spend.redeemer))throw new Error("Token Riot final coupled redeemer changed.");}
  if(tx.witnessSet.plutusV2Scripts?.length!==1||ScriptHash.toHex(ScriptHash.fromScript(tx.witnessSet.plutusV2Scripts[0]!))!==TOKENRIOT_MARKET_HASH||tx.witnessSet.plutusV1Scripts?.length||tx.witnessSet.plutusV3Scripts?.length||tx.witnessSet.nativeScripts?.length)throw new Error("Token Riot final pinned program changed.");
 };
 const built=await opts.finish(client,builder,wallet,opts.available.filter(u=>ordinary(u,wallet)),check),tx=Transaction.fromCBORHex(built.cbor);check(tx);
 if (built.hash !== bytesToHex(blake2b(transactionBodyBytes(built.cbor), {dkLen:32}))) throw new Error("Token Riot original final body hash changed.");
 const references=[...new Map([...tx.body.inputs,...tx.body.referenceInputs??[],...tx.body.collateralInputs??[]].map(r=>[id(r),r])).values()],live=await client.getUtxosByOutRef(references);
 if(live.length!==references.length||new Set(live.map(id)).size!==live.length||live.some(u=>!references.some(r=>id(r)===id(u))))throw new Error("Token Riot input liveness changed before signing.");
 for(const source of sources){const current=live.find(u=>id(u)===id(source));if(!current||!tx.body.inputs.some(r=>id(r)===id(source))||Address.toBech32(current.address)!==Address.toBech32(source.address)||valueKey(current.assets)!==valueKey(source.assets)||authenticateTokenRiotCompleteOrder(tokenRiotInputFromUtxo(current)).datumCbor!==authenticateTokenRiotCompleteOrder(tokenRiotInputFromUtxo(source)).datumCbor||current.scriptRef)throw new Error("Token Riot original full Value or datum changed before signing.");}
 for(const r of [...tx.body.inputs,...tx.body.collateralInputs??[]]){const u=live.find(u=>id(u)===id(r))!;if(!sources.some(s=>id(s)===id(u))&&!ordinary(u,wallet))throw new Error("Token Riot funding/collateral is not ordinary connected-wallet Value.");}
 assertTokenRiotInputComposition(tx.body.inputs.map(r=>{const u=live.find(u=>id(u)===id(r))!;return {address:Address.toBech32(u.address),datumType:u.datumOption?._tag==="InlineDatum"?"inline":"other"};}),Address.toBech32(sources[0]!.address),sources.length===2?2:1);
 if(configuration){const fresh=await resolveTokenRiotConfiguration(client,"mainnet",cache);if(id(fresh.utxo)!==id(configuration.utxo)||fresh.authenticated.datumCbor!==configuration.authenticated.datumCbor||valueKey(fresh.utxo.assets)!==valueKey(configuration.utxo.assets)||!tx.body.referenceInputs?.some(r=>id(r)===id(fresh.utxo))||tx.body.inputs.some(r=>id(r)===id(fresh.utxo)))throw new Error("Token Riot current configuration changed before signing.");}
 for(const r of tx.body.referenceInputs??[]){if(configuration&&id(r)===id(configuration.utxo))continue;if(!wallet.feeQuote?.holderEvidence?.some(e=>refId(e.outRef)===id(r)))throw new Error("Unrelated Token Riot reference input.");}
 const balance=new Map<string,bigint>(),add=(assets:Assets.Assets,sign:bigint)=>{for(const unit of Assets.getUnits(assets))balance.set(unit,(balance.get(unit)??0n)+sign*Assets.getByUnit(assets,unit));};for(const r of tx.body.inputs)add(live.find(u=>id(u)===id(r))!.assets,1n);for(const o of tx.body.outputs)add(o.assets,-1n);balance.set("lovelace",(balance.get("lovelace")??0n)-tx.body.fee);if([...balance.values()].some(q=>q!==0n))throw new Error("Token Riot final source and ordinary funding do not conserve Value.");
 check(tx);return built;
}
