"use client";

import { useEffect, useState } from "react";
import { assetKindFromQuantity, walletHoldingsApiPath, type ChainId } from "@aggro/types";
import { useWalletSession } from "@/components/wallet-session";
import type { WalletHolding, WalletHoldingsResponse } from "@/lib/wallet-inventory";

export function useSessionHoldings(chain?: ChainId): WalletHolding[] {
  const session = useWalletSession();
  const key =
    session.isConnected && session.address
      ? `${session.address}:${chain ?? session.connectedChain ?? ""}`
      : "";
  const [assets, setAssets] = useState<WalletHolding[]>([]);
  const [activeKey, setActiveKey] = useState(key);
  if (activeKey !== key) {
    setActiveKey(key);
    setAssets([]);
  }

  useEffect(() => {
    if (!key) return;
    let cancelled = false;
    const desk = chain ?? session.connectedChain ?? undefined;
    void fetch(walletHoldingsApiPath(session.address!, desk))
      .then(async (res) => {
        const json = (await res.json()) as WalletHoldingsResponse;
        if (!cancelled) setAssets(json.assets ?? []);
      })
      .catch(() => {
        if (!cancelled) setAssets([]);
      });
    return () => {
      cancelled = true;
    };
  }, [key, chain, session.address, session.connectedChain]);

  return key ? assets : [];
}

function holdingIsNft(holding: WalletHolding): boolean {
  return assetKindFromQuantity(holding.quantity) === "nft";
}

export function sessionHoldsAsset(assets: readonly WalletHolding[], unit: string): boolean {
  return assets.some((item) => item.unit === unit && holdingIsNft(item));
}

export function sessionHoldsPolicyNft(assets: readonly WalletHolding[], policyId: string): boolean {
  return assets.some((item) => item.policyId === policyId && holdingIsNft(item));
}
