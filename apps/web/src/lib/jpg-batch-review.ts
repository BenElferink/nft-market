import type { TxIntent } from "@aggro/types";

/** C0 discards sale terms, but binds each complete source return to the current
 * review wallet. Original source/datum/authority identity is checked separately. */
export function assertJpgBatchCancellationReview(draft: TxIntent, prepared: TxIntent, changeAddress?: string): boolean {
  const before = draft.build, after = prepared.build;
  if (before?.action !== "unlist" || before.listings.length !== 2 || !before.listings.every(l => l.marketProfile === "jpg-v2-swap" && l.marketOrder?.profile === "jpg-v2-swap")) return false;
  const fail = () => { throw new Error("The complete JPG owner returns changed. Open a fresh recovery review."); };
  if (after?.action !== "unlist" || after.listings.length !== 2 || !changeAddress || prepared.aggroService) return fail();
  const owners = new Set(before.listings.map(l => l.marketOrder!.makerAuthority));
  if (owners.size !== 1) return fail();
  const value = (v: NonNullable<typeof before.listings[number]["marketOrder"]>["source"]["value"]) => JSON.stringify([v.lovelace, (v.assets ?? []).map(a => [a.unit, a.quantity])]);
  for (const listing of after.listings) {
    const m = listing.marketOrder, allocation = m?.sourceAllocations;
    if (!m || m.offered.length || m.obligations.length || m.walletFunding?.length || m.refundAddress !== changeAddress || allocation?.length !== 1 || allocation[0]!.role !== "maker" || allocation[0]!.address !== changeAddress || value(allocation[0]!.value) !== value(m.source.value)) return fail();
  }
  return true;
}
