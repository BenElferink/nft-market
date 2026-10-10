"use client";

import { DEFAULT_COLLECTION_TWITTER, xProfileUrl, xUsername } from "@aggro/types";
import { useWalletSession } from "@/components/wallet-session";
import { isCollectionOwner } from "@/lib/owner";
import { sessionIdentity } from "@/lib/cardano-address";

export function OwnerGate({
  ownerStakeKey,
  twitter,
  children,
}: {
  ownerStakeKey: string;
  twitter?: string;
  children: React.ReactNode;
}) {
  const session = useWalletSession();
  const allowed = isCollectionOwner(sessionIdentity(session), ownerStakeKey);
  const href = xProfileUrl(xUsername(twitter) ?? DEFAULT_COLLECTION_TWITTER);

  if (!allowed) {
    return (
      <div data-testid="owner-gate" className="glass space-y-3 rounded-2xl p-4 text-sm">
        <p>Only the collection owner can change settings.</p>
        <a
          data-testid="owner-x-link"
          className="btn-primary inline-flex px-3 py-1.5 text-sm"
          href={href}
          target="_blank"
          rel="noreferrer"
        >
          Message the owner on X
        </a>
      </div>
    );
  }

  return <>{children}</>;
}
