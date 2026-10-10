import { readAppNetwork, blockfrostBaseUrl, blockfrostProjectId } from "@aggro/tx";
import { isCatalogNft } from "@aggro/types";
import { amountFromKupoValue, fetchUnspentMatches, kupoConfig } from "@aggro/indexer";
import { stakeAddressFrom } from "@/lib/cardano-address";
import { collectNativeHolding, type WalletHolding, type WalletHoldingsResponse } from "@/lib/wallet-inventory";

type BfAddressInfo = {
  stake_address?: string | null;
};

type BfUtxo = {
  amount: Array<{ unit: string; quantity: string }>;
};

type BfAsset = {
  unit: string;
  quantity: string;
};

const ADDRESS_PAGES = 10;
const ASSET_PAGES = 20;
const UTXO_PAGES = 20;

export async function loadWalletHoldings(address: string): Promise<WalletHoldingsResponse> {
  const localStake = stakeAddressFrom(address);
  const fallback: WalletHoldingsResponse = {
    assets: [],
    addresses: isStakeAddress(address) ? [] : [address],
    stakeAddress: localStake,
  };
  const kupo = kupoConfig();
  if (kupo) {
    try {
      const stakeAddress = isStakeAddress(address) ? address : localStake;
      const pattern = stakeAddress || address;
      const matches = await fetchUnspentMatches(kupo, pattern);
      const assets = new Map<string, WalletHolding>();
      const addresses = new Set<string>(isStakeAddress(address) ? [] : [address]);
      for (const match of matches) {
        addresses.add(match.address);
        for (const row of amountFromKupoValue(match.value)) {
          collectNativeHolding(assets, row.unit, row.quantity);
        }
      }
      return {
        assets: [...assets.values()].filter((holding) =>
          isCatalogNft({ quantity: holding.quantity, assetName: holding.assetName }),
        ),
        addresses: [...addresses],
        stakeAddress,
      };
    } catch {
      return { ...fallback, reason: "lookup-failed", error: "Wallet lookup failed." };
    }
  }

  const network = readAppNetwork(process.env.NEXT_PUBLIC_NETWORK);
  const projectId = blockfrostProjectId(network);
  if (!projectId) return { ...fallback, reason: "no-indexer" };

  const baseUrl = blockfrostBaseUrl(network);
  const headers = { project_id: projectId };

  try {
    let stakeAddress = isStakeAddress(address) ? address : localStake;
    if (!stakeAddress && !isStakeAddress(address)) {
      const info = await getJson<BfAddressInfo>(`${baseUrl}/addresses/${address}`, headers);
      if (info.ok) stakeAddress = info.data.stake_address ?? localStake;
    }

    const addresses = new Set<string>(isStakeAddress(address) ? [] : [address]);
    const assets = new Map<string, WalletHolding>();

    if (stakeAddress) {
      await collectPages(`${baseUrl}/accounts/${stakeAddress}/addresses`, headers, ADDRESS_PAGES, (batch: string[]) => {
        for (const item of batch) addresses.add(item);
      });
      await collectPages(
        `${baseUrl}/accounts/${stakeAddress}/addresses/assets`,
        headers,
        ASSET_PAGES,
        (batch: BfAsset[]) => {
          for (const item of batch) {
            collectNativeHolding(assets, item.unit, item.quantity);
          }
        },
      );
    } else {
      await collectPages(`${baseUrl}/addresses/${address}/utxos`, headers, UTXO_PAGES, (batch: BfUtxo[]) => {
        for (const utxo of batch) {
          for (const amount of utxo.amount) {
            collectNativeHolding(assets, amount.unit, amount.quantity);
          }
        }
      });
    }

    return {
      assets: [...assets.values()].filter((holding) =>
        isCatalogNft({ quantity: holding.quantity, assetName: holding.assetName }),
      ),
      addresses: [...addresses],
      stakeAddress,
    };
  } catch {
    return { ...fallback, reason: "lookup-failed", error: "Wallet lookup failed." };
  }
}

function isStakeAddress(address: string): boolean {
  return address.startsWith("stake1") || address.startsWith("stake_test1");
}

async function getJson<T>(
  url: string,
  headers: Record<string, string>,
): Promise<{ ok: true; data: T } | { ok: false; status: number }> {
  const res = await fetch(url, { headers, cache: "no-store" });
  if (!res.ok) return { ok: false, status: res.status };
  return { ok: true, data: (await res.json()) as T };
}

async function collectPages<T>(
  url: string,
  headers: Record<string, string>,
  maxPages: number,
  consume: (batch: T[]) => void,
): Promise<void> {
  for (let page = 1; page <= maxPages; page += 1) {
    const res = await fetch(`${url}?count=100&page=${page}`, { headers, cache: "no-store" });
    if (res.status === 404) break;
    if (!res.ok) throw new Error(`lookup-failed:${res.status}`);
    const batch = (await res.json()) as T[];
    if (!Array.isArray(batch) || batch.length === 0) break;
    consume(batch);
    if (batch.length < 100) break;
  }
}
