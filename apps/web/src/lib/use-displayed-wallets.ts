"use client";

import { useSyncExternalStore } from "react";
import { SUPPORTED_WALLETS } from "@ada-anvil/weld";
import type { CatalogWallet } from "@aggro/types";

/** Weld + `window.cardano` CIP-30 rows. Do not mix PSBT wallets in here. */

export type DisplayedWallet = CatalogWallet & {
  icon?: string;
  present: boolean;
};

type CardanoWindow = Window & {
  cardano?: Record<string, { icon?: string; name?: string; website?: string }>;
};

function weldWallets(cardanoInstalled: Set<string>): DisplayedWallet[] {
  return SUPPORTED_WALLETS.map((info) => ({
    key: info.key,
    displayName: info.displayName,
    website: info.website ?? "https://www.cardano.org/what-is-ada/",
    chain: "cardano" as const,
    connector: "cip30" as const,
    live: true,
    icon: info.icon,
    present: cardanoInstalled.has(info.key),
  }));
}

function extraCardanoKeys(): string {
  return Object.keys((window as CardanoWindow).cardano ?? {}).sort().join(",");
}

function subscribeCardanoKeys() {
  return () => {};
}

function extraWallets(fromWeld: DisplayedWallet[], keysCsv: string): DisplayedWallet[] {
  if (!keysCsv) return [];
  return keysCsv
    .split(",")
    .filter((key) => key && !fromWeld.some((wallet) => wallet.key === key))
    .map((key) => {
      const api = (window as CardanoWindow).cardano?.[key];
      return {
        key,
        displayName: api?.name ?? key,
        website: api?.website ?? "https://www.cardano.org/what-is-ada/",
        chain: "cardano" as const,
        connector: "cip30" as const,
        live: true,
        icon: api?.icon,
        present: true,
      };
    });
}

export function useDisplayedWallets(cardanoInstalled: Set<string>): DisplayedWallet[] {
  const fromWeld = weldWallets(cardanoInstalled);
  const extraKeys = useSyncExternalStore(subscribeCardanoKeys, extraCardanoKeys, () => "");
  return [...fromWeld, ...extraWallets(fromWeld, extraKeys)];
}
