import type { MarketOrderManifest, Offer, TxIntent } from "@aggro/types";
import { marketOrderCan } from "@aggro/types";
import { paymentKeyHashHex } from "./address.ts";
import { assertMarketOrderManifest, canonicalMarketOrderId } from "./market-order-manifest.ts";
import { tokenRiotCompleteOfferIntent } from "./tokenriot-complete-intent.ts";
const assets=(value:MarketOrderManifest["source"]["value"])=>JSON.stringify([...(value.assets??[])].sort((a,b)=>a.unit.localeCompare(b.unit)));
/** A published raw peer is not a counterpart Listing or an inferred NFT. */
export function isTokenRiotRawPeerOffer(offer:Offer):boolean{
 try{
  const m=offer.marketOrder,p=offer.targetSourceOrder,r=offer.targetListing;
  if(offer.venue!=="tokenriot"||offer.marketProfile!=="tokenriot-market"||!m||!p||!r||m.profile!=="tokenriot-market"||p.profile!==m.profile||m.network!=="mainnet"||p.network!=="mainnet"||p.source.ref.txHash!==r.txHash||p.source.ref.index!==r.index||m.source.ref.txHash!==offer.utxo.txHash||m.source.ref.index!==offer.utxo.index||m.source.address!==offer.marketAddress||p.source.address!==m.source.address||m.orderId!==canonicalMarketOrderId(m.profile,offer.utxo)||p.orderId!==canonicalMarketOrderId(p.profile,r)||!m.offered.length||p.offered.length||(p.source.value.assets?.length??0)>0||BigInt(p.source.value.lovelace)<=0n||m.source.value.lovelace!==offer.amountLovelace||assets(m.source.value)!==JSON.stringify([...m.offered].sort((a,b)=>a.unit.localeCompare(b.unit))))return false;
  assertMarketOrderManifest(m);assertMarketOrderManifest(p);
  const row=m.obligations[0];
  return m.obligations.length===1&&!!row&&row.address===offer.offeror&&row.exact.lovelace===p.source.value.lovelace&&!row.exact.assets?.length&&!row.wildcards?.length;
 }catch{return false;}
}
export function tokenRiotRawPeerTarget(offer:Offer,wallet:string):MarketOrderManifest{
 if(!isTokenRiotRawPeerOffer(offer)||!offer.targetSourceOrder||!offer.marketOrder||offer.recoveryOnly||!marketOrderCan(offer,"acceptOffer")||paymentKeyHashHex(wallet)!==offer.targetSourceOrder.makerAuthority||paymentKeyHashHex(offer.offeror)!==offer.marketOrder.makerAuthority||offer.marketOrder.makerAuthority===offer.targetSourceOrder.makerAuthority)throw new Error("This exchange requires the exact original ADA peer controlled by this wallet and an existing nonzero-flag Offering.");
 return offer.targetSourceOrder;
}
export function tokenRiotRawPeerIntent(offer:Offer,action:"accept-offer"|"cancel-offer",wallet:string):TxIntent{
 if(action==="cancel-offer")return tokenRiotCompleteOfferIntent(offer,action,wallet);
 const peer=tokenRiotRawPeerTarget(offer,wallet),source=offer.marketOrder!.source;
 return {kind:action,venue:"tokenriot",chain:"cardano",aggroService:false,description:"Exchange the complete native Offering and its original ADA peer",notes:["The complete native Offering and its original ADA go to the peer owner. The complete peer ADA escrow goes to the Offering maker.","Both original sources are consumed. No new Token Riot order is created. Current venue fees, network fees and output funding are reviewed separately; no Aggro service fee applies."],payouts:[{address:peer.refundAddress,lovelace:source.value.lovelace,assets:source.value.assets,label:"Complete native Offering to peer owner",side:"credit"},{address:offer.offeror,lovelace:peer.source.value.lovelace,label:"Original peer ADA to Offering maker",side:"info"}],build:{action,offer,sourceOrder:peer}};
}
