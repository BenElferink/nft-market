"use client";

import type { ChainId } from "@aggro/types";
import { useWalletSession } from "@/components/wallet-session";
import { AmbientField } from "@/components/ambient-field";

export function brandDesk(
  isConnected: boolean,
  chain: ChainId | null,
): "guest" | ChainId {
  return isConnected && chain ? chain : "guest";
}

export function BrandOrbs() {
  const { isConnected, connectedChain } = useWalletSession();
  const desk = brandDesk(isConnected, connectedChain);

  return (
    <div
      className="brand-orbs"
      data-desk={desk}
      data-testid="brand-orbs"
      aria-hidden="true"
      suppressHydrationWarning
    >
      <AmbientField />
    </div>
  );
}
