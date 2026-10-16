import { vi } from "vitest";
import { publicAPI } from "@/lib/public-api";
/** Explicit base-tier API fixture for transaction UI tests. */
export function mockBaseLoyalty() {
  vi.spyOn(publicAPI, "loyaltyQuote").mockImplementation(async ({body}) => {
    const fee = body.intent?.payouts.find(row=>row.label==="Aggro service fee")?.lovelace ?? "5000000";
    return {id:"test-fee-quote",programId:"test-program",network:"mainnet",releaseId:"test-release",changeAddress:body.wallet.changeAddress,action:body.intent?.build?.action??body.operation?.action??"list",assetCount:fee==="25000000"?2:1,confirmedCount:0,tier:0,serviceLovelace:fee,expiresAt:new Date(Date.now()+300000).toISOString(),expiresAtSlot:"999999999",identityVerified:false};
  });
  vi.spyOn(publicAPI,"loyaltySummary").mockResolvedValue({network:"mainnet",programId:"test-program",identityVerified:false,confirmedCount:0,pendingCount:0,tier:0,currentFeeLovelace:"5000000",currentBatchFeeLovelace:"25000000",nextTier:1,nextFeeLovelace:"4000000",nextBatchFeeLovelace:"20000000",remainingToNextTier:100,health:"healthy",stableThroughSlot:"0",stableThroughHash:""});
}
