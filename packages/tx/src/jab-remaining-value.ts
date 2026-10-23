import type { MarketOrderManifest } from "@aggro/types";
import type { UTxO } from "@evolution-sdk/evolution";
import type { JabLegacyBuyPlan } from "./jab-legacy.ts";
import { assertMarketOrderManifest,canonicalMarketOrderId,marketOrderSource } from "./market-order-manifest.ts";
export function jabLegacySourceManifest(source:UTxO.UTxO,rawDatum:string,plan:JabLegacyBuyPlan):MarketOrderManifest{
 const original=marketOrderSource(source,rawDatum),obligations=plan.payouts.map(p=>({...p,lovelace:p.lovelace-(p.label==="Seller"?plan.depositLovelace:0n)})).filter(p=>p.lovelace>0n).map((p,payoutIndex)=>({payoutIndex,address:p.address,exact:{lovelace:p.lovelace.toString()}}));
 const manifest:MarketOrderManifest={version:1,orderId:canonicalMarketOrderId("jab-legacy",original.ref),network:"mainnet",profile:"jab-legacy",source:original,makerAuthority:plan.datum.owner,refundAddress:plan.datum.sellerAddress,offered:[{unit:plan.datum.sale.policyId+plan.datum.sale.assetName,quantity:"1"}],obligations};assertMarketOrderManifest(manifest);return manifest;
}
