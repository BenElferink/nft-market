import { isTokenRiotRawPeerOffer } from "@aggro/tx";
import type { Offer } from "@aggro/types";
import {marketOrderCan} from "@aggro/types";

function valueOfferTargets(offer:Offer,policy:string,unit?:string):boolean{
 const m=offer.marketOrder;
 if(isTokenRiotRawPeerOffer(offer)&&m?.offered.some(a=>unit?a.unit===unit:a.unit.slice(0,56)===policy))return true;
 return !!m&&m.profile===offer.marketProfile&&m.source.ref.txHash===offer.utxo.txHash&&m.source.ref.index===offer.utxo.index&&(marketOrderCan(offer,"acceptOffer")||marketOrderCan(offer,"cancelOffer"))&&m.obligations.some(row=>row.exact.assets?.some(a=>unit?a.unit===unit:a.unit.slice(0,56)===policy)||row.wildcards?.some(w=>w.policyId===policy));
}
function distinctOrders(offers:Offer[]):Offer[]{
 return [...new Map(offers.map(offer=>[offer.marketOrder?`${offer.marketProfile}:${offer.utxo.txHash}#${offer.utxo.index}`:offer.id,offer])).values()];
}

export function assetOfferMatches(
  offer: Offer,
  asset: { policyId: string; assetName: string },
): boolean {
  return (
    offer.kind === "asset" &&
    offer.policyId === asset.policyId &&
    offer.assetName === asset.assetName
  );
}

export function assetUnit(policyId: string, assetName: string): string {
  return `${policyId}${assetName}`;
}

function sortOffersHighFirst(left: Offer, right: Offer): number {
  const a = BigInt(left.amountLovelace);
  const b = BigInt(right.amountLovelace);
  if (a === b) return left.id.localeCompare(right.id);
  return a > b ? -1 : 1;
}

export function offersForAsset(
  offers: readonly Offer[],
  asset: { policyId: string; assetName: string },
): Offer[] {
  return distinctOrders([...offers].filter((offer) => assetOfferMatches(offer, asset)||valueOfferTargets(offer,asset.policyId,asset.policyId+asset.assetName))).sort(sortOffersHighFirst);
}

export function offersForCollection(offers: readonly Offer[], policyId: string): Offer[] {
  return distinctOrders([...offers]
    .filter((offer) => offer.kind === "collection" && offer.policyId === policyId||valueOfferTargets(offer,policyId)))
    .sort(sortOffersHighFirst);
}
