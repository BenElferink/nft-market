import { DEFAULT_COLLECTION_OWNER } from "@aggro/types";
import {
  identityFromAddresses,
  identitySameAccount,
  type WalletIdentity,
} from "@/lib/cardano-address";

export function isCollectionOwner(
  connected: string | null | undefined | WalletIdentity,
  ownerAddress: string,
): boolean {
  if (!connected) return false;
  const identity = typeof connected === "string" ? identityFromAddresses({ address: connected }) : connected;
  return identitySameAccount(identity, ownerAddress);
}

export function ownerHint(ownerAddress: string = DEFAULT_COLLECTION_OWNER): string {
  return `Only ${ownerAddress.slice(0, 10)}…${ownerAddress.slice(-6)} can submit this form.`;
}
