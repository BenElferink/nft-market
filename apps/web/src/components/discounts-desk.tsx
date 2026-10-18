"use client";

import { BadgePercent } from "lucide-react";
import { EmptyState } from "@/components/ui/empty-state";
import { LoyaltyFees } from "@/components/loyalty-fees";
import { PageIntro } from "@/components/page-intro";
import { useWalletSession } from "@/components/wallet-session";
import { loyaltyKey } from "@/lib/loyalty";

export function DiscountsDesk() {
  const session = useWalletSession();

  return (
    <div className="mx-auto max-w-3xl space-y-5" data-testid="discounts-desk">
      <PageIntro kicker="Wallet" title="Discounts">
        Your connected wallet’s discounts and progress on Aggro.
      </PageIntro>
      {session.isConnected ? (
        <LoyaltyFees key={loyaltyKey(session)} />
      ) : (
        <EmptyState icon={<BadgePercent className="h-5 w-5" />} title="Your collection. Your benefits." action={
          <button type="button" className="btn-primary px-4 py-2 text-sm" onClick={() => session.openConnect({ chain: "cardano" })}>
            Connect to see your discounts
          </button>
        }>
          Connect your wallet to see your fee breakdown and earned discounts.
        </EmptyState>
      )}
    </div>
  );
}
