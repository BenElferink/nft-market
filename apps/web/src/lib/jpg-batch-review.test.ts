import { describe, expect, it } from "vitest";
import { unlistIntent } from "@aggro/tx";
import { valueListing, actor, alternate } from "../../../../packages/tx/test-fixtures/value-offer-ui";
import { assertPreparedOrderReview } from "./order-review";
function fixture() {
  const rows = [1,2].map(index => { const row = structuredClone(valueListing()); row.id = `jpg-${index}`; row.utxo.index = index; row.marketOrder!.source.ref.index = index; row.marketOrder!.orderId = `jpg-v2-swap:${row.utxo.txHash}#${index}`; return row; });
  const draft = unlistIntent(rows), prepared = structuredClone(draft);
  if (prepared.build?.action !== "unlist") throw new Error("fixture");
  for (const row of prepared.build.listings) { const m = row.marketOrder!; m.refundAddress = actor; m.offered = []; m.obligations = []; m.sourceAllocations = [{ role:"maker", address:actor, value:structuredClone(m.source.value) }]; row.marketTerms = { payouts:[], sellerLovelace:"0", royaltyLovelace:"0", venueFeeLovelace:"0", depositLovelace:m.source.value.lovelace, escrowLovelace:m.source.value.lovelace, nftDepositLovelace:"0" }; }
  return { draft, prepared };
}
describe("JPG C0 complete-source review", () => {
  it("binds resolved full owner returns to the active review wallet", () => { const {draft,prepared}=fixture(); expect(()=>assertPreparedOrderReview(draft,prepared,actor)).not.toThrow(); expect(()=>assertPreparedOrderReview(draft,prepared,alternate)).toThrow(/returns changed/); });
  it.each(["source","datum","authority","partition","recipient","extra-payment","offered","service","source-order"])("rejects changed %s",kind=>{
    const {draft,prepared}=fixture(); if(prepared.build?.action!=="unlist")throw new Error("fixture"); const row=prepared.build.listings[0]!,m=row.marketOrder!;
    if(kind==="source")m.source.value.lovelace="1";
    if(kind==="datum")m.source.datumHash="00".repeat(32);
    if(kind==="authority")m.makerAuthority="11".repeat(28);
    if(kind==="partition")m.sourceAllocations![0]!.value.assets=[];
    if(kind==="recipient") {m.refundAddress=alternate;m.sourceAllocations![0]!.address=alternate;}
    if(kind==="extra-payment")m.obligations=draft.build?.action==="unlist"?draft.build.listings[0]!.marketOrder!.obligations:[];
    if(kind==="offered")m.offered=m.source.value.assets!;
    if(kind==="service")prepared.aggroService=true;
    if(kind==="source-order")prepared.build.listings.reverse();
    expect(()=>assertPreparedOrderReview(draft,prepared,actor)).toThrow(/changed/);
  });
  it("requires wallet context for this recovery exception",()=>{const {draft,prepared}=fixture();expect(()=>assertPreparedOrderReview(draft,prepared)).toThrow(/returns changed/);});
});
