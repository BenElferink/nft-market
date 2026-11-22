"use client";

import { GuestFeeTiers, LoyaltyFees } from "@/components/loyalty-fees";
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
        <GuestFeeTiers />
      )}
    </div>
  );
}
