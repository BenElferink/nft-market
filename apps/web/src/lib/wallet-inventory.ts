import type { Listing } from "@aggro/types";
import { assetKindFromQuantity, isCatalogNft, parseAssetQuantity } from "@aggro/types";
import { cardanoBech32ToHex } from "@aggro/tx/address";
import { orderSourceKey } from "@/lib/order-source";
import { isAggroFeeReceiptUnit } from "@/lib/fee-receipts";
import {
  identityFromAddresses,
  identitySameAccount,
  type WalletIdentity,
} from "@/lib/cardano-address";

import type { components } from "@aggro/api/schema";
export type WalletHolding = components["schemas"]["WalletHolding"];
export type WalletHoldingsResponse = components["schemas"]["WalletHoldings"];

export type InventoryItem =
  | { status: "listed"; listing: Listing }
  | { status: "unlisted"; holding: WalletHolding };

export function hexAssetLabel(hex: string): string {
  const raw = hex.trim();
  if (!raw || raw.length % 2 !== 0 || !/^[0-9a-fA-F]+$/.test(raw)) return raw || "Asset";
  try {
    const bytes = new Uint8Array(raw.match(/.{2}/g)!.map((pair) => Number.parseInt(pair, 16)));
    const text = new TextDecoder().decode(bytes);
    if (/^[\x20-\x7e]+$/.test(text) && text.trim()) return text;
  } catch {
    // Keep the hex slice below.
  }
  return raw.slice(0, 16);
}

export function holdingFromUnit(unit: string, image?: string, quantity?: string): WalletHolding {
  const policyId = unit.slice(0, 56);
  const assetName = unit.slice(56);
  return {
    unit,
    policyId,
    assetName,
    name: hexAssetLabel(assetName),
    image,
    quantity,
  };
}

export function collectNativeHolding(
  assets: Map<string, WalletHolding>,
  unit: string,
  quantity: string,
): void {
  if (unit === "lovelace" || unit.length < 56) return;
  if (assetKindFromQuantity(quantity) === "burned") return;
  const prev = assets.get(unit);
  if (!prev) {
    assets.set(unit, holdingFromUnit(unit, undefined, quantity));
    return;
  }
  assets.set(unit, {
    ...prev,
    quantity: (parseAssetQuantity(prev.quantity) + parseAssetQuantity(quantity)).toString(),
  });
}

export const WALLET_DISCOVERY_ADDRESS_CAP = 200;

/** A bounded public lookup set; never use these addresses as signing authority. */
export function walletDiscoveryAddresses(values: Iterable<string>, network: 0 | 1): { addresses: string[]; truncated: boolean } {
  const addresses: string[] = [], seen = new Set<string>();
  let truncated = false;
  for (const value of values) {
    try {
      const address = value.toLowerCase(), raw = cardanoBech32ToHex(address);
      const header = Number.parseInt(raw.slice(0, 2), 16), kind = header >> 4;
      if ((header & 15) !== network || ![0, 2, 4, 6].includes(kind) ||
          (kind === 6 ? raw.length !== 58 : kind === 4 ? raw.length < 64 || raw.length > 80 : raw.length !== 114) || seen.has(address)) continue;
      seen.add(address);
      if (addresses.length === WALLET_DISCOVERY_ADDRESS_CAP) { truncated = true; break; }
      addresses.push(address);
    } catch { /* Public/provider hints can be malformed; the API validates again. */ }
  }
  return { addresses, truncated };
}

export function mergeWalletListings(initial: readonly Listing[], fresh: readonly Listing[]): Listing[] {
  const rows = new Map<string, Listing>();
  for (const row of [...initial, ...fresh]) rows.set(orderSourceKey(row), row);
  return [...rows.values()];
}

export function walletInventoryListing(listing: Listing): boolean {
  return listing.recoveryOnly === true || isCatalogNft(listing.asset);
}

export function splitWalletInventory(
  listings: Listing[],
  wallet: string | null | undefined | Pick<WalletIdentity, "address" | "stakeAddress" | "addresses">,
  holdings: WalletHolding[] = [],
): { listed: InventoryItem[]; unlisted: InventoryItem[] } {
  const identity =
    typeof wallet === "object" && wallet
      ? identityFromAddresses(wallet)
      : identityFromAddresses({ address: wallet });
  if (!identity.address && identity.addresses.length === 0 && !identity.stakeAddress) {
    return { listed: [], unlisted: [] };
  }
  const listed = listings
    .filter((listing) => !isAggroFeeReceiptUnit(listing.asset.unit) && identitySameAccount(identity, listing.seller))
    .map((listing) => ({ status: "listed" as const, listing }));
  const listedUnits = new Set(listed.map((item) => item.listing.asset.unit));
  const unlisted = holdings
    .filter((holding) => holding.unit && !isAggroFeeReceiptUnit(holding.unit) && !listedUnits.has(holding.unit))
    .map((holding) => ({ status: "unlisted" as const, holding }));
  return { listed, unlisted };
}
