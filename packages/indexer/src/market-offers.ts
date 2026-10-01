import type { Offer } from "@aggro/types";
import { fetchMatches, type KupoConfig } from "./kupo.ts";
import { deleteOffers } from "./firebase.ts";
import type { ChainId } from "@aggro/types";

/** Returns offers whose home UTXO is no longer unspent on chain (safe to GC). */
export async function offersAbsentOnChain(
  cfg: KupoConfig,
  offers: Offer[],
  concurrency = 4,
): Promise<Offer[]> {
  if (!offers.length) return [];
  const absent: Offer[] = [];
  let index = 0;
  const workers = Array.from({ length: Math.min(concurrency, offers.length) }, async () => {
    for (;;) {
      const i = index;
      index += 1;
      if (i >= offers.length) return;
      const offer = offers[i]!;
      const pattern = `${offer.utxo.txHash}#${offer.utxo.index}`;
      try {
        const page = await fetchMatches(cfg, pattern, { unspent: true });
        const alive = page.matches.some(
          (row) =>
            row.transaction_id === offer.utxo.txHash && row.output_index === offer.utxo.index,
        );
        if (!alive) absent.push(offer);
      } catch {
        // Kupo error — keep offer rather than risk deleting a live bid.
      }
    }
  });
  await Promise.all(workers);
  return absent;
}

/** Delete stale-run offers only when their UTXO is gone from chain. */
export async function deleteStaleOffersIfAbsent(
  cfg: KupoConfig,
  offers: Offer[],
  chain?: ChainId,
): Promise<number> {
  const absent = await offersAbsentOnChain(cfg, offers);
  if (!absent.length) return 0;
  await deleteOffers(
    absent.map((offer) => offer.id),
    chain,
  );
  return absent.length;
}
