"use client";

import type { ReactNode } from "react";
import { brandDesk } from "@/components/brand-orbs";
import { useWalletSession } from "@/components/wallet-session";

export function HeroBand({ children }: { children: ReactNode }) {
  const { isConnected, connectedChain } = useWalletSession();
  const desk = brandDesk(isConnected, connectedChain);

  return (
    <section
      className="hero-band relative isolate"
      data-desk={desk}
      suppressHydrationWarning
    >
      {children}
    </section>
  );
}
