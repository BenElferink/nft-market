"use client";

import type { ChainId } from "@aggro/types";
import { useWalletSession } from "@/components/wallet-session";

export function brandDesk(
  isConnected: boolean,
  chain: ChainId | null,
): "guest" | ChainId {
  return isConnected && chain ? chain : "guest";
}

export function BrandOrbs() {
  const { isConnected, connectedChain } = useWalletSession();
  const desk = brandDesk(isConnected, connectedChain);
  const guest = desk === "guest";

  return (
    <div
      className="brand-orbs"
      data-desk={desk}
      data-testid="brand-orbs"
      aria-hidden="true"
      suppressHydrationWarning
    >
      <span className="brand-orb" data-orb="1" />
      <span className="brand-orb" data-orb="2" />
      <span className="brand-orb" data-orb="3" />
      <span className="brand-orb" data-orb="4" />
      {!guest ? (
        <>
          <span className="brand-orb-mark" data-mark="1" />
          <span className="brand-orb-mark" data-mark="2" />
          <span className="brand-orb-mark" data-mark="3" />
          <span className="brand-orb-mark" data-mark="4" />
        </>
      ) : null}
    </div>
  );
}
