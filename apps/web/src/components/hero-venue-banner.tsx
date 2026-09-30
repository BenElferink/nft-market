"use client";

import { CHAIN_TONE, type ChainId } from "@aggro/types";
import { Badge, badgeIconClass, type BadgeVariant } from "@/components/badge";
import { ChainMark } from "@/components/brand-marks";
import { useWalletSession } from "@/components/wallet-session";
import {
  filterHeroVenueBannerItems,
  HERO_VENUE_BANNER_ITEMS,
  type HeroVenueBannerItem,
} from "@/lib/hero-venues";

function chainVariant(chain: ChainId): BadgeVariant {
  return CHAIN_TONE[chain] as BadgeVariant;
}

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
    <Badge
      size="m"
      variant={chainVariant(chain)}
      className="shrink-0 gap-2"
      data-soon={soon ? "true" : undefined}
    >
      <ChainMark chain={chain} className={badgeIconClass("m")} />
      {label}
    </Badge>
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
