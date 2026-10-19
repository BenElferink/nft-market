"use client";

import { Badge } from "@/components/badge";
import type { ChainId } from "@aggro/types";
import { useWalletSession } from "@/components/wallet-session";

export function proTone(
  isConnected: boolean,
  chain: ChainId | null,
): "accent" | ChainId {
  return isConnected && chain ? chain : "accent";
}

function useProTone() {
  const { isConnected, connectedChain } = useWalletSession();
  return proTone(isConnected, connectedChain);
}

export function ProTag() {
  const tone = useProTone();
  return (
    <Badge size="s" variant="accent" className="pro-tag" data-testid="pro-tag" data-tone={tone} suppressHydrationWarning>
      PRO
    </Badge>
  );
}

export function FooterPro() {
  const tone = useProTone();
  return (
    <span className="footer-pro" data-testid="footer-pro" data-tone={tone} suppressHydrationWarning>
      .pro
    </span>
  );
}
