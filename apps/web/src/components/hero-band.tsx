"use client";

import type { ReactNode } from "react";
import { brandDesk } from "@/components/brand-orbs";
import { useWalletSession } from "@/components/wallet-session";

export function HeroBand({ children }: { children: ReactNode }) {
  const { isConnected, connectedChain } = useWalletSession();
  const desk = brandDesk(isConnected, connectedChain);

  return (
    <section
      className="hero-band relative isolate rounded-[2rem] p-4 sm:p-6 lg:p-8"
      data-desk={desk}
      suppressHydrationWarning
    >
      {children}
    </section>
  );
}
