"use client";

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
        <div className="glass space-y-3 rounded-2xl p-4 sm:p-5">
          <p className="text-sm text-muted">Connect your wallet to see your fee breakdown and earned discounts.</p>
          <button type="button" className="btn-primary rounded-full px-4 py-2 text-sm" onClick={() => session.openConnect({ chain: "cardano" })}>
            Connect to see your discounts
          </button>
        </div>
      )}
    </div>
  );
}
