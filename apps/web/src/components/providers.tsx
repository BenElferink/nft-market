"use client";

import type { ReactNode } from "react";
import { ThemeProvider as NextThemes } from "next-themes";
import type { CollectionRecord, Listing } from "@aggro/types";
import type { ActivityEvent } from "@/lib/catalog-types";
import { THEME_STORAGE_KEY } from "@aggro/types";
import { BrandOrbs } from "@/components/brand-orbs";
import { WalletSessionProvider } from "@/components/wallet-session";
import { CartProvider } from "@/lib/cart";
import { ToastProvider } from "@/components/toast";
import { CatalogViewProvider } from "@/lib/catalog-view";
import { ActivityDrawer } from "@/components/activity-drawer";
import { AdaUsdProvider } from "@/components/ada-usd";
import { PointerActionFocus } from "@/components/ui/pointer-action-focus";
import { TradingStatusProvider } from "@/components/trading-status";

function ensureMatchMedia(): void {
  if (typeof window === "undefined") return;
  if (typeof window.matchMedia === "function") return;
  window.matchMedia = (query: string) =>
    ({
      matches: query.includes("prefers-color-scheme: dark"),
      media: query,
      onchange: null,
      addListener: () => {},
      removeListener: () => {},
      addEventListener: () => {},
      removeEventListener: () => {},
      dispatchEvent: () => false,
    }) as MediaQueryList;
}

ensureMatchMedia();

export function Providers({
  children,
  restoreWallet = false,
  nonce,
  collections = [],
  listings = [],
  events = [],
}: {
  children: ReactNode;
  restoreWallet?: boolean;
  nonce?: string;
  collections?: readonly Pick<CollectionRecord, "policyId" | "royaltyBps" | "ownerAddress">[];
  listings?: Listing[];
  events?: ActivityEvent[];
}) {
  return (
    <NextThemes
      nonce={nonce}
      attribute="class"
      defaultTheme="system"
      enableSystem
      storageKey={THEME_STORAGE_KEY}
    >
        <PointerActionFocus />
        <TradingStatusProvider><WalletSessionProvider restoreWallet={restoreWallet}>
          <BrandOrbs />
          <ToastProvider>
            <AdaUsdProvider>
              <CatalogViewProvider
                listings={listings}
                collections={collections as CollectionRecord[]}
                events={events}
              >
                <CartProvider collections={collections}>
                  {children}
                  <ActivityDrawer />
                </CartProvider>
              </CatalogViewProvider>
            </AdaUsdProvider>
          </ToastProvider>
        </WalletSessionProvider></TradingStatusProvider>
    </NextThemes>
  );
}
