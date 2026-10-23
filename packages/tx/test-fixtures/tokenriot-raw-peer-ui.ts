import type { Listing, Offer } from "@aggro/types";
import { completePair, actor, maker, alternate, walletRow, second } from "./tokenriot-complete-ui.ts";
export {actor,maker,alternate,walletRow};
export const unit=second;
export function rawPeerOffer():Offer{
 const pair=completePair(),peer=structuredClone(pair.listing.marketOrder!),m=structuredClone(pair.offer.marketOrder!);
 peer.source.value={lovelace:"60000000"};peer.offered=[];
 m.obligations=[{payoutIndex:0,address:maker,exact:{lovelace:peer.source.value.lovelace}}];
 return {...pair.offer,policyId:unit.slice(0,56),assetName:unit.slice(56),marketOrder:m,targetSourceOrder:peer};
}
export function rawPeerStub():Listing{return {id:"asset:"+unit,venue:"aggro",chain:"cardano",utxo:{txHash:"00".repeat(32),index:0},seller:"",priceLovelace:"0",name:"Native Offering",image:"",asset:{unit,policyId:unit.slice(0,56),assetName:unit.slice(56)},collectionPolicyId:unit.slice(0,56)};}
