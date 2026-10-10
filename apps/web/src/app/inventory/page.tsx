"use client";

import { useEffect } from "react";
import { useRouter } from "next/navigation";
import { PageIntro } from "@/components/page-intro";
import { useWalletSession } from "@/components/wallet-session";
import { ChainBadge } from "@/components/venue-badge";
import { walletPath } from "@/lib/address";

export default function InventoryRedirectPage() {
  const session = useWalletSession();
  const router = useRouter();
  const deskChain = session.connectedChain ?? session.connectTarget;

  useEffect(() => {
    const identity = session.stakeAddress ?? session.address;
    if (identity) router.replace(walletPath(identity));
  }, [router, session.address, session.stakeAddress]);

  return (
    <div className="space-y-5">
      <PageIntro
        kicker="Wallet"
        title="Inventory"
        badge={<ChainBadge chain={deskChain} />}
      >
        Connect a Cardano wallet to open its listed and unlisted assets.
      </PageIntro>
      {session.isConnected ? (
        <p className="text-sm text-muted">Opening wallet…</p>
      ) : (
        <button type="button" className="btn-primary px-4 py-2 text-sm" onClick={() => session.openConnect()}>
          Connect
        </button>
      )}
    </div>
  );
}
