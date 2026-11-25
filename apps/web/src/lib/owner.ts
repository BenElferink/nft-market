import { SERVICE_STAKE_KEY } from "@aggro/types";
import {
  identityFromAddresses,
  identitySameAccount,
  type WalletIdentity,
} from "@/lib/cardano-address";

export function isCollectionOwner(
  connected: string | null | undefined | WalletIdentity,
  ownerStakeKey: string,
): boolean {
  if (!connected) return false;
  const identity = typeof connected === "string" ? identityFromAddresses({ address: connected }) : connected;
  return identitySameAccount(identity, ownerStakeKey);
}

/** The identity the collection page was indexed with; empty when no owner is on record. */
export function collectionOwnerKey(collection: { ownerStakeKey?: string; ownerAddress?: string }): string {
  return collection.ownerStakeKey || collection.ownerAddress || "";
}

export function ownerHint(ownerStakeKey: string = SERVICE_STAKE_KEY): string {
  return `Only ${ownerStakeKey.slice(0, 10)}…${ownerStakeKey.slice(-6)} can submit this form.`;
}
