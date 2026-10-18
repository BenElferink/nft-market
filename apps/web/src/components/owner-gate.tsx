"use client";

import { Button } from "@/components/ui/button";
import { LockKeyhole } from "lucide-react";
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
      <div data-testid="owner-gate" className="glass space-y-3 p-3 text-sm sm:p-4">
        <div className="flex items-start gap-3">
          <LockKeyhole aria-hidden="true" className="mt-0.5 h-5 w-5 shrink-0 text-muted" />
          <div><h2 className="font-semibold">Collection owner access</h2><p className="mt-1 text-muted">Only the collection owner can change settings.</p></div>
        </div>
        <div className="flex flex-wrap gap-2">
        {!session.isConnected ? <Button variant="primary" type="button" className="px-4 py-2 text-sm" onClick={() => session.openConnect({ chain: "cardano" })}>Connect owner wallet</Button> : null}
        <a
          data-testid="owner-x-link"
          className="btn-ghost inline-flex px-3 py-2 text-sm"
          href={href}
          target="_blank"
          rel="noreferrer"
        >
          Message the owner on X
        </a>
        </div>
      </div>
    );
  }

  return <>{children}</>;
}
