import type { Listing } from "@aggro/types";
import { fetchMatches, type KupoConfig } from "./kupo.ts";
import { deleteListings } from "./db/index.ts";
import type { ChainId } from "@aggro/types";

/** Returns listings whose home UTXO is no longer unspent on chain (safe to GC). */
export async function listingsAbsentOnChain(
  cfg: KupoConfig,
  listings: Listing[],
  concurrency = 4,
): Promise<Listing[]> {
  if (!listings.length) return [];
  const absent: Listing[] = [];
  let index = 0;
  const workers = Array.from({ length: Math.min(concurrency, listings.length) }, async () => {
    for (;;) {
      const i = index;
      index += 1;
      if (i >= listings.length) return;
      const listing = listings[i]!;
      const pattern = `${listing.utxo.txHash}#${listing.utxo.index}`;
      try {
        const page = await fetchMatches(cfg, pattern, { unspent: true });
        const alive = page.matches.some(
          (row) =>
            row.transaction_id === listing.utxo.txHash && row.output_index === listing.utxo.index,
        );
        if (!alive) absent.push(listing);
      } catch {
        // Kupo error — keep listing rather than risk deleting a live ask.
      }
    }
  });
  await Promise.all(workers);
  return absent;
}

/** Delete stale-run listings only when their UTXO is gone from chain. */
export async function deleteStaleListingsIfAbsent(
  cfg: KupoConfig,
  listings: Listing[],
  chain?: ChainId,
): Promise<number> {
  const absent = await listingsAbsentOnChain(cfg, listings);
  if (!absent.length) return 0;
  await deleteListings(
    absent.map((listing) => listing.id),
    chain,
  );
  return absent.length;
}
