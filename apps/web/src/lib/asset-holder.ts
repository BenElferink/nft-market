import { adapters, type RawUtxo } from "@aggro/adapters";
import {
  fetchMatches,
  kupoConfig,
  loadAssetPage,
  matchesToUtxos,
  unitFromKupoAssetKey,
  usesSeedCatalog,
  type KupoMatch,
} from "@aggro/indexer";
import { venueFromAddress, type ChainId } from "@aggro/types";
import { blockfrostBaseUrl, blockfrostProjectId, readAppNetwork } from "@aggro/tx";
import { stakeAddressFrom } from "@/lib/cardano-address";
import { assetOwnerAddress, walletOwnerAddress } from "@/lib/asset-owner";

export type AssetHolder = {
  address: string;
  stakeAddress: string | null;
};

type AddressRow = { address?: string; quantity?: string };

const UNIT = /^[0-9a-f]{56,120}$/;

export function parseAssetUnit(unit: string): { unit: string; policy: string; name: string } | null {
  const value = unit.trim().toLowerCase();
  if (!UNIT.test(value) || value.length % 2 !== 0) return null;
  return { unit: value, policy: value.slice(0, 56), name: value.slice(56) };
}

function toHolder(address: string): AssetHolder {
  const stake = stakeAddressFrom(address);
  return {
    address,
    stakeAddress: stake && stake.toLowerCase() !== address.toLowerCase() ? stake : null,
  };
}

function qtyOf(unit: string, assets: Array<{ unit: string; quantity: string }>): bigint {
  const want = unit.toLowerCase();
  let total = 0n;
  for (const row of assets) {
    if (row.unit.toLowerCase() !== want) continue;
    try {
      total += BigInt(row.quantity);
    } catch {
      // Skip a malformed quantity.
    }
  }
  return total;
}

/** Largest wallet holder in these UTxOs. Script outputs contribute their datum seller. */
export function holderFromUtxos(unit: string, utxos: RawUtxo[]): AssetHolder | null {
  let best: { address: string; qty: bigint } | null = null;
  for (const utxo of utxos) {
    const qty = qtyOf(unit, utxo.assets);
    if (qty <= 0n) continue;
    const wallet = walletOwnerAddress(utxo.address);
    let address: string | undefined;
    if (wallet) {
      address = wallet;
    } else {
      const venue = venueFromAddress(utxo.address);
      if (!venue) continue;
      const listing = adapters[venue].decodeListing(utxo);
      address = walletOwnerAddress(listing?.seller);
    }
    if (!address) continue;
    if (!best || qty > best.qty) best = { address, qty };
  }
  return best ? toHolder(best.address) : null;
}

/** Unlisted copies sit at a wallet. Prefer that over decoding a marketplace datum. */
export function holderFromWalletMatches(unit: string, matches: KupoMatch[]): AssetHolder | null {
  const want = unit.toLowerCase();
  let best: { address: string; qty: bigint } | null = null;
  for (const match of matches) {
    const address = walletOwnerAddress(match.address);
    if (!address) continue;
    let qty = 0n;
    for (const [key, amount] of Object.entries(match.value.assets ?? {})) {
      if (unitFromKupoAssetKey(key).toLowerCase() !== want) continue;
      try {
        qty += BigInt(String(amount));
      } catch {
        // Skip a malformed quantity.
      }
    }
    if (qty <= 0n) continue;
    if (!best || qty > best.qty) best = { address, qty };
  }
  return best ? toHolder(best.address) : null;
}

export function holderFromAddressRows(rows: AddressRow[]): AssetHolder | null {
  let best: { address: string; qty: bigint } | null = null;
  for (const row of rows) {
    const address = walletOwnerAddress(row.address);
    if (!address) continue;
    let qty = 0n;
    try {
      qty = BigInt(row.quantity ?? "0");
    } catch {
      qty = 0n;
    }
    if (qty <= 0n) continue;
    if (!best || qty > best.qty) best = { address, qty };
  }
  return best ? toHolder(best.address) : null;
}

type ResolvedUtxo = NonNullable<Awaited<ReturnType<typeof matchesToUtxos>>[number]>;

function toRaw(utxo: ResolvedUtxo): RawUtxo {
  const lovelace = utxo.amount.find((row) => row.unit === "lovelace")?.quantity ?? "0";
  return {
    address: utxo.address,
    txHash: utxo.tx_hash,
    index: utxo.output_index,
    lovelace,
    assets: utxo.amount.filter((row) => row.unit !== "lovelace"),
    datum: utxo.inline_datum,
  };
}

async function holderFromBlockfrost(unit: string): Promise<AssetHolder | null> {
  const network = readAppNetwork(process.env.NEXT_PUBLIC_NETWORK);
  const projectId = blockfrostProjectId(network);
  if (!projectId) return null;
  const res = await fetch(`${blockfrostBaseUrl(network)}/assets/${unit}/addresses`, {
    headers: { project_id: projectId },
    cache: "no-store",
    signal: AbortSignal.timeout(8_000),
  });
  if (res.status === 404) return null;
  if (!res.ok) return null;
  const rows = (await res.json()) as AddressRow[];
  if (!Array.isArray(rows)) return null;
  return holderFromAddressRows(rows);
}

/**
 * Current holder of one asset. Not stored. Kupo answers from the asset pattern;
 * Blockfrost address rows are the fallback when that port is down.
 */
export async function loadAssetHolder(chain: ChainId, unit: string): Promise<AssetHolder | null> {
  const parsed = parseAssetUnit(unit);
  if (!parsed || chain !== "cardano") return null;
  if (usesSeedCatalog()) {
    const { resolved } = await loadAssetPage(parsed.unit, chain);
    const address = resolved ? assetOwnerAddress(resolved.listing) : undefined;
    return address ? toHolder(address) : null;
  }

  const kupo = kupoConfig();
  if (kupo && parsed.name) {
    try {
      const page = await fetchMatches(kupo, `${parsed.policy}.${parsed.name}`, { unspent: true });
      const wallet = holderFromWalletMatches(parsed.unit, page.matches);
      if (wallet) return wallet;
      const scripts = page.matches.filter((match) => !walletOwnerAddress(match.address)).slice(0, 8);
      if (scripts.length) {
        const network = readAppNetwork(process.env.NEXT_PUBLIC_NETWORK);
        const projectId = blockfrostProjectId(network);
        const bfCfg = projectId
          ? { projectId, baseUrl: blockfrostBaseUrl(network) }
          : null;
        const utxos = await matchesToUtxos(kupo, scripts, bfCfg);
        const decoded = holderFromUtxos(
          parsed.unit,
          utxos.filter((row): row is NonNullable<typeof row> => row != null).map(toRaw),
        );
        if (decoded) return decoded;
      }
    } catch {
      // A Kupo miss falls through to the address list.
    }
  }
  return holderFromBlockfrost(parsed.unit);
}
