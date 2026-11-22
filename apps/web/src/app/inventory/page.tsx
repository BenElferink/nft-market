"use client";

import { Button } from "@/components/ui/button";
import { Wallet } from "lucide-react";
import { EmptyState } from "@/components/ui/empty-state";
import { useEffect } from "react";
import { useRouter } from "next/navigation";
import { PageIntro } from "@/components/page-intro";
import { PageShell } from "@/components/page-shell";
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
    <PageShell data-testid="inventory-desk">
      <PageIntro
        title="Inventory"
        badge={<ChainBadge chain={deskChain} />}
      />
      {session.isConnected ? (
        <p role="status" className="text-sm text-muted">Opening wallet…</p>
      ) : (
        <EmptyState icon={<Wallet className="h-5 w-5" />} title="Connect to view inventory" action={
          <Button variant="primary" type="button" className="px-4 py-2 text-sm" onClick={() => session.openConnect()}>Connect</Button>
        }>View your NFTs, manage active listings, and choose what to list next.</EmptyState>
      )}
    </PageShell>
  );
}
