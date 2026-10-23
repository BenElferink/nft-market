import type { MarketOrderManifest } from "@aggro/types";
import { authenticateFliprNativeOrder, fliprNativeEconomics, type FliprNativeOrderInput } from "./flipr-native.ts";
import { authenticateDatum } from "./datum-witness.ts";
import { assertMarketOrderManifest, canonicalMarketOrderId } from "./market-order-manifest.ts";
import { addressFromPaymentStake } from "./scripts.ts";

/** Advertised price rows exclude the complete maker refund and output minima. */
export function fliprNativeSourceManifest(input: FliprNativeOrderInput): MarketOrderManifest {
  const datum = authenticateFliprNativeOrder(input), {payouts} = fliprNativeEconomics(datum);
  const authenticated = authenticateDatum(input.datumCbor,input.datumHash);
  const manifest: MarketOrderManifest = {
    version:1, orderId:canonicalMarketOrderId("flipr-v2",input.sourceRef), network:"mainnet", profile:"flipr-v2",
    source:{ref:{...input.sourceRef},address:input.sourceAddress,datumHash:authenticated.hash,value:{lovelace:input.inputLovelace.toString(),assets:input.inputAssets.map(a=>({...a})).sort((a,b)=>a.unit.localeCompare(b.unit))}},
    makerAuthority:datum.owner,refundAddress:addressFromPaymentStake(datum.owner,null,"mainnet"),offered:[{unit:datum.policyId+datum.assetName,quantity:"1"}],
    obligations:payouts.map((p,payoutIndex)=>({payoutIndex,address:p.address,exact:{lovelace:"0",assets:p.assets.map(a=>({...a}))}})),
  };
  assertMarketOrderManifest(manifest);
  return manifest;
}
