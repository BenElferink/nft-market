import type { Listing } from "@aggro/types";
import { isVenueScriptAddress } from "@aggro/types";
import { paymentCredentialIsScript } from "@/lib/cardano-address";

/**
 * Wallet that owns the NFT. The UTxO may sit at an Ask/venue script while
 * listed - that contract address is the lock, not the owner.
 */
export function walletOwnerAddress(
  address?: string | null,
): string | undefined {
  const value = address?.trim();
  if (!value || value === "unknown") return undefined;
  if (isVenueScriptAddress(value) || paymentCredentialIsScript(value))
    return undefined;
  return value;
}

/** Datum seller while listed. Never a marketplace script address. */
export function assetOwnerAddress(
  listing: Pick<Listing, "seller">,
): string | undefined {
  return walletOwnerAddress(listing.seller);
}
