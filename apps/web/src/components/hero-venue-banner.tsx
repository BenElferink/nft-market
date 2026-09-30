"use client";

import { CHAIN_TONE, type ChainId } from "@aggro/types";
import { ChainMark } from "@/components/brand-marks";
import { useWalletSession } from "@/components/wallet-session";
import {
  filterHeroVenueBannerItems,
  HERO_VENUE_BANNER_ITEMS,
  type HeroVenueBannerItem,
} from "@/lib/hero-venues";

function BannerItem({
  label,
  chain,
  soon,
}: {
  label: string;
  chain: ChainId;
  soon?: boolean;
}) {
  return (
    <span
      className={`hero-venue-banner-item chip chip-${CHAIN_TONE[chain]} inline-flex shrink-0 items-center gap-2 ${
        soon ? "hero-venue-banner-item-soon" : ""
      }`}
      data-soon={soon ? "true" : undefined}
    >
      <ChainMark chain={chain} className="h-[1.125rem] w-[1.125rem]" />
      {label}
    </span>
  );
}

function VenueBannerTrack({ items }: { items: HeroVenueBannerItem[] }) {
  const loop = [...items, ...items];

  return (
    <>
      <div className="hero-venue-banner-track" aria-hidden="true">
        {loop.map((item, index) => (
          <BannerItem
            key={`${item.id}-${index}`}
            label={item.label}
            chain={item.chain}
            soon={item.soon}
          />
        ))}
      </div>
      <p className="sr-only">Supported venues: {items.map((item) => item.label).join(", ")}</p>
    </>
  );
}

export function HeroVenueBanner() {
  const { isConnected, connectedChain } = useWalletSession();
  const items = filterHeroVenueBannerItems(
    HERO_VENUE_BANNER_ITEMS,
    isConnected ? connectedChain : null,
  );

  return (
    <div
      className="hero-venue-banner -mx-4 mt-3 w-[calc(100%+2rem)] sm:mx-0 sm:w-full"
      data-testid="hero-venue-banner"
      data-desk={isConnected && connectedChain ? connectedChain : "guest"}
      suppressHydrationWarning
    >
      <VenueBannerTrack items={items} />
    </div>
  );
}
