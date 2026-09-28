"use client";

import { useMemo, type CSSProperties } from "react";
import type { ChainId } from "@aggro/types";
import { useWalletSession } from "@/components/wallet-session";
import { buildGuestSpecks } from "@/lib/brand-orbs-guest";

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
  const specks = useMemo(() => (guest ? buildGuestSpecks() : []), [guest]);

  return (
    <div
      className="brand-orbs"
      data-desk={desk}
      data-testid="brand-orbs"
      aria-hidden="true"
      suppressHydrationWarning
    >
      {guest
        ? specks.map((speck) => (
            <span
              key={speck.id}
              className="brand-orb-speck"
              data-testid="brand-orb-speck"
              style={
                {
                  "--speck-x": `${speck.x}%`,
                  "--speck-y": `${speck.y}%`,
                  "--speck-size": `${speck.size}px`,
                  "--speck-opacity": speck.opacity,
                  "--speck-blur": `${speck.blur}px`,
                  "--speck-duration": `${speck.duration}s`,
                  "--speck-delay": `${speck.delay}s`,
                  "--speck-dx": `${speck.dx}vw`,
                  "--speck-dy": `${speck.dy}vh`,
                } as CSSProperties
              }
            />
          ))
        : null}
      {!guest ? (
        <>
          <span className="brand-orb" data-orb="1" />
          <span className="brand-orb" data-orb="2" />
          <span className="brand-orb" data-orb="3" />
          <span className="brand-orb" data-orb="4" />
          <span className="brand-orb-mark" data-mark="1" />
          <span className="brand-orb-mark" data-mark="2" />
          <span className="brand-orb-mark" data-mark="3" />
          <span className="brand-orb-mark" data-mark="4" />
        </>
      ) : null}
    </div>
  );
}
