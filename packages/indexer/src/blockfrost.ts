import { adapters, type RawUtxo } from "@aggro/adapters";
import { defaultWatchAddresses, venueFromAddress, type Venue } from "@aggro/types";
import { getCatalog, saveChainSnapshot } from "./store.ts";

export type BlockfrostConfig = {
  projectId: string;
  baseUrl: string;
  extraAddresses?: string[];
  extraVenueMap?: Partial<Record<Venue, string[]>>;
};

async function bf<T>(cfg: BlockfrostConfig, path: string): Promise<T> {
  const res = await fetch(`${cfg.baseUrl}${path}`, {
    headers: { project_id: cfg.projectId },
    cache: "no-store",
  });
  if (!res.ok) {
    throw new Error(`Blockfrost ${path} ${res.status}`);
  }
  return res.json() as Promise<T>;
}

type BfUtxo = {
  tx_hash: string;
  output_index: number;
  address: string;
  amount: Array<{ unit: string; quantity: string }>;
  inline_datum?: string;
  data_hash?: string;
};

function toRaw(u: BfUtxo): RawUtxo {
  const lovelace = u.amount.find((a) => a.unit === "lovelace")?.quantity ?? "0";
  return {
    address: u.address,
    txHash: u.tx_hash,
    index: u.output_index,
    lovelace,
    assets: u.amount.filter((a) => a.unit !== "lovelace"),
    datum: u.inline_datum,
  };
}

/** Pull UTxOs at marketplace scripts and merge into the in-process catalog. */
export async function indexOnce(cfg: BlockfrostConfig): Promise<{ scanned: number; listings: number }> {
  const addresses = defaultWatchAddresses(cfg.extraAddresses);
  const catalog = getCatalog();
  let scanned = 0;

  for (const address of addresses) {
    let page = 1;
    for (;;) {
      const batch = await bf<BfUtxo[]>(
        cfg,
        `/addresses/${address}/utxos?count=100&page=${page}`,
      );
      if (batch.length === 0) break;
      for (const u of batch) {
        scanned += 1;
        const raw = toRaw(u);
        const venue = venueFromAddress(address, cfg.extraVenueMap);
        const adapter = venue ? adapters[venue] : adapters.aggro;
        const listing = adapter.decodeListing(raw);
        if (listing) {
          const i = catalog.listings.findIndex((l) => l.id === listing.id);
          if (i >= 0) {
            const prev = catalog.listings[i];
            catalog.listings[i] = { ...listing, listedAt: prev?.listedAt ?? listing.listedAt };
          } else {
            catalog.listings.push({
              ...listing,
              listedAt: listing.listedAt ?? new Date().toISOString(),
            });
          }
        }
        const offer = adapter.decodeOffer(raw);
        if (offer && offer.policyId) {
          const i = catalog.offers.findIndex((o) => o.id === offer.id);
          if (i >= 0) catalog.offers[i] = offer;
          else catalog.offers.push(offer);
        }
      }
      if (batch.length < 100) break;
      page += 1;
    }
  }

  await saveChainSnapshot(catalog);
  return { scanned, listings: catalog.listings.length };
}
