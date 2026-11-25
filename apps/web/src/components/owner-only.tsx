"use client";

import type { ReactNode } from "react";
import { useWalletSession } from "@/components/wallet-session";
import { isCollectionOwner } from "@/lib/owner";
import { sessionIdentity } from "@/lib/cardano-address";

/**
 * Presentation only: owner tools stay out of a guest's view. Server routes still
 * verify the wallet signature, and the settings drawer re-reads live ownership.
 */
export function OwnerOnly({ ownerStakeKey, children }: { ownerStakeKey: string; children: ReactNode }) {
  const session = useWalletSession();
  return isCollectionOwner(sessionIdentity(session), ownerStakeKey) ? <>{children}</> : null;
}
