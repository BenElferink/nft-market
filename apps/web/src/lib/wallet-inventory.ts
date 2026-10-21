import type { Listing } from "@aggro/types";
import { assetKindFromQuantity, parseAssetQuantity } from "@aggro/types";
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
