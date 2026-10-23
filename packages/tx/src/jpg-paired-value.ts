import { Address, Assets, ScriptHash } from "@evolution-sdk/evolution";
import type { ProtocolParameters } from "@evolution-sdk/evolution/sdk/provider/Provider";
import type { MarketOrderManifest, MarketPaymentSelection, Payout } from "@aggro/types";
import { parseForeignRecovery } from "./foreign-recovery.ts";
import { authenticateDatum } from "./datum-witness.ts";
import { blake2b } from "@noble/hashes/blake2.js";
import { bytesToHex,hexToBytes } from "./hex.ts";
import { JPG_V2_HASH } from "./jpg-market.ts";
import { parseJpgGeneralValue } from "./jpg-general-value.ts";
import { planJpgValueOffer, type JpgValueOfferSettlement } from "./jpg-value-offer.ts";
import { jpgValuePaymentKey, type JpgValueSource } from "./jpg-value-ask.ts";
import { assertMarketOrderManifest, canonicalMarketOrderId, marketOrderAssets } from "./market-order-manifest.ts";
import { normalizeForeignOutput } from "./foreign-settlement.ts";

export type JpgPairedValueSettlement = JpgValueOfferSettlement & {
 ask: ReturnType<typeof parseJpgPairedSource>;
 askManifest: MarketOrderManifest;
 walletAssets: Array<{unit:string;quantity:string}>;
 refundAssets: Array<{unit:string;quantity:string}>;
};

export function parseJpgPairedSource(source:JpgValueSource):ReturnType<typeof parseJpgGeneralValue>&{recoveryOnly?:true}{
 try{return parseJpgGeneralValue(source);}catch{
  const address=Address.fromBech32(source.sourceAddress),digest=bytesToHex(blake2b(hexToBytes(source.datumCbor),{dkLen:32}));
  if(source.network!=="mainnet"||address.networkId!==1||address.paymentCredential._tag!=="ScriptHash"||ScriptHash.toHex(address.paymentCredential)!==JPG_V2_HASH||source.referenceScript||source.inputAssets.length===0||source.datumType!=="hash"&&source.datumType!=="inline")throw new Error("Unsupported JPG paired owner source.");
  const raw=authenticateDatum(source.datumCbor,source.datumHash??(source.datumType==="inline"?digest:"")).data,owner=parseForeignRecovery(raw,"jpg-v2-swap","mainnet");
  if(!owner?.address)throw new Error("Unsupported typed JPG paired owner source.");
  const manifest:MarketOrderManifest={version:1,orderId:canonicalMarketOrderId("jpg-v2-swap",source.sourceRef),network:"mainnet",profile:"jpg-v2-swap",source:{ref:{...source.sourceRef},address:source.sourceAddress,datumHash:digest,value:{lovelace:source.inputLovelace.toString(),assets:[...source.inputAssets].sort((a,b)=>a.unit.localeCompare(b.unit))}},makerAuthority:owner.owner,refundAddress:owner.address,offered:[...source.inputAssets].sort((a,b)=>a.unit.localeCompare(b.unit)),obligations:[]};
  assertMarketOrderManifest(manifest);return {source,manifest,labels:[],price:0n,recoveryOnly:true};
 }
}

export function planJpgPairedValue(askSource:JpgValueSource,offerSource:JpgValueSource,wallet:string,protocol:ProtocolParameters,selected:readonly MarketPaymentSelection[]=[],walletAddresses:readonly string[]=[]):JpgPairedValueSettlement {
 const ask=parseJpgPairedSource(askSource),base=planJpgValueOffer(offerSource,"accept-offer",wallet,protocol,selected,walletAddresses);
 if(jpgValuePaymentKey(wallet)!==ask.manifest.makerAuthority||askSource.sourceRef.txHash===offerSource.sourceRef.txHash&&askSource.sourceRef.index===offerSource.sourceRef.index)throw new Error("JPG pair requires its distinct original owner-controlled source.");
 const remaining=new Map(askSource.inputAssets.map(a=>[a.unit,BigInt(a.quantity)])),funded=new Map<string,bigint>();
 const askManifest:MarketOrderManifest=structuredClone(ask.manifest);askManifest.sourceAllocations=[];
 for(const payment of base.payments){
  const assets:Array<{unit:string;quantity:string}>=[];
  for(const asset of payment.value.assets??[]){const q=BigInt(asset.quantity),available=remaining.get(asset.unit)??0n,take=available<q?available:q;remaining.set(asset.unit,available-take);if(take)assets.push({unit:asset.unit,quantity:take.toString()});if(q>take)funded.set(asset.unit,(funded.get(asset.unit)??0n)+q-take);}
  if(assets.length)askManifest.sourceAllocations.push({role:"taker",address:payment.address,value:{lovelace:"0",assets}});
 }
 const rows=(values:Map<string,bigint>)=>[...values].filter(([,q])=>q>0n).sort(([a],[b])=>a.localeCompare(b)).map(([unit,q])=>({unit,quantity:q.toString()}));
 const refundAssets=rows(remaining),walletAssets=rows(funded);
 askManifest.offered=structuredClone(base.requestedAssets);
 if(walletAssets.length)askManifest.walletFunding=[{address:wallet,value:{lovelace:"0",assets:walletAssets}}];
 askManifest.sourceAllocations.push({role:"maker",address:askManifest.refundAddress,value:{lovelace:askSource.inputLovelace.toString(),...(refundAssets.length?{assets:refundAssets}:{})}});
 assertMarketOrderManifest(askManifest);
 const refund=normalizeForeignOutput({address:askManifest.refundAddress,assets:marketOrderAssets({lovelace:askSource.inputLovelace.toString(),assets:refundAssets}),label:"Source escrow returned to owner"},protocol);
 const minimumFunding=base.minimumFunding+Assets.lovelaceOf(refund.assets)-askSource.inputLovelace;
 const presentation:Payout[]=base.presentation.filter(p=>p.label!=="Additional output funding");
 presentation.push({address:refund.address,lovelace:askSource.inputLovelace.toString(),...(refundAssets.length?{assets:refundAssets}:{}),label:refund.label,side:"info"});
 if(minimumFunding>0n)presentation.push({address:wallet,lovelace:minimumFunding.toString(),label:"Additional output funding",side:"debit"});
 return {...base,ask,askManifest,walletAssets,refundAssets,minimumFunding,presentation,outputs:[...base.outputs,refund],terms:{...base.terms,payouts:[...base.terms.payouts,{address:refund.address,lovelace:Assets.lovelaceOf(refund.assets).toString(),...(refundAssets.length?{assets:refundAssets}:{}),label:refund.label}]}};
}
