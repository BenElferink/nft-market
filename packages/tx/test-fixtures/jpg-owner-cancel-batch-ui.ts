import type { Offer } from "@aggro/types";
import { offer, maker } from "./value-offer-ui.ts";
import { jpgGeneralBatchUIFixture } from "./jpg-general-batch-ui.ts";
export { maker, actor, alternate } from "./value-offer-ui.ts";

/** Existing ADA escrow offers retain requested targets as obligations only. */
export function jpgOwnerCancelBatchUIFixture() {
  const offers: Offer[] = [1, 2].map(index => {
    const row = structuredClone(offer()), ref = { txHash: "78".repeat(32), index };
    row.utxo = ref; row.id = `jpg-owner-offer:${index}`;
    row.marketOrder!.source.ref = ref; row.marketOrder!.orderId = `jpg-v2-swap:${ref.txHash}#${index}`;
    return row;
  });
  return { offers, listings: [jpgGeneralBatchUIFixture()[0]!], owner: maker };
}
