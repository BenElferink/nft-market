"use client";

import { Button } from "@/components/ui/button";
import { BadgePercent } from "lucide-react";
import { EmptyState } from "@/components/ui/empty-state";
import { LoyaltyFees } from "@/components/loyalty-fees";
import { PageIntro } from "@/components/page-intro";
import { useWalletSession } from "@/components/wallet-session";
import { loyaltyKey } from "@/lib/loyalty";

export function DiscountsDesk() {
  const session = useWalletSession();

  return (
    <div className="mx-auto min-h-[calc(100svh-8rem)] max-w-3xl space-y-4" data-testid="discounts-desk">
      <PageIntro title="Discounts" />
      {session.isConnected ? (
        <LoyaltyFees key={loyaltyKey(session)} />
      ) : (
        <EmptyState icon={<BadgePercent className="h-5 w-5" />} title="Connect to view discounts" action={
          <Button variant="primary" type="button" className="px-4 py-2 text-sm" onClick={() => session.openConnect({ chain: "cardano" })}>
            Connect to see your discounts
          </Button>
        }>
          Connect your wallet to see your fee breakdown and earned discounts.
        </EmptyState>
      )}
    </div>
  );
}
