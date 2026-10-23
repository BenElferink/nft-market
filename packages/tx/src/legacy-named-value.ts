import { Assets, type UTxO } from "@evolution-sdk/evolution";
import type { MarketOrderManifest } from "@aggro/types";
import { planLegacyBuy, type LegacyMarketDatum } from "./legacy-market.ts";
import { assertMarketOrderManifest, canonicalMarketOrderId, marketOrderSource } from "./market-order-manifest.ts";
import { addressFromPaymentStake } from "./scripts.ts";

/** Source metadata preserves all original quantities; only the named NFT trades. */
export function legacyNamedOrder(source: UTxO.UTxO, rawDatum: string, datum: LegacyMarketDatum): {manifest:MarketOrderManifest;recoveryOnly:boolean} {
 if(!datum.sale) throw new Error("Legacy source has no authenticated named NFT.");
 const inputAssets=Assets.getUnits(source.assets).filter(u=>u!=="lovelace").map(unit=>({unit,quantity:Assets.getByUnit(source.assets,unit).toString()}));
 const unit=datum.sale.policyId+datum.sale.assetName;
 if(Assets.getByUnit(source.assets,unit)!==1n)throw new Error("Legacy named NFT is absent from complete source.");
 let plan:ReturnType<typeof planLegacyBuy>|undefined;
 try{plan=planLegacyBuy({datum,inputLovelace:Assets.lovelaceOf(source.assets),inputAssets});}catch(error){if(inputAssets.length<=1)throw error;}
 const original=marketOrderSource(source,rawDatum);
 const manifest: MarketOrderManifest={version:1,orderId:canonicalMarketOrderId(datum.profile,original.ref),network:"mainnet",profile:datum.profile,source:original,makerAuthority:datum.owner,refundAddress:addressFromPaymentStake(datum.owner,null,"mainnet"),offered:plan?[{unit,quantity:"1"}]:[],obligations:plan?plan.payouts.filter(p=>p.label!=="Source escrow returned to owner").map((p,payoutIndex)=>({payoutIndex,address:p.address,exact:{lovelace:p.lovelace.toString()}})):[]};
 assertMarketOrderManifest(manifest);return {manifest,recoveryOnly:plan===undefined};
}
export function legacyNamedManifest(source:UTxO.UTxO,rawDatum:string,datum:LegacyMarketDatum):MarketOrderManifest{return legacyNamedOrder(source,rawDatum,datum).manifest;}
