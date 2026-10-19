"use client";

import { PackageMinus } from "lucide-react";
import Link from "next/link";
import type { Listing } from "@aggro/types";
import { assetPath, listingHasAsk } from "@aggro/types";
import { formatAda, formatAgo } from "@aggro/tx";
import { Badge } from "@/components/badge";
import { AssetKindBadge, ChainBadge, ListingBadges } from "@/components/venue-badge";
import { AddToCart } from "@/lib/cart";
import { MediaWell, NftMedia } from "@/components/nft-media";
import { listingAccessForSession } from "@/lib/listing-access";
import { useListingSpent } from "@/lib/spent-listings";
import { useWalletSession } from "@/components/wallet-session";

export function ListingCard({
  listing,
  showMigrate = false,
  showChain = true,
  onBuy,
}: {
  listing: Listing;
  showMigrate?: boolean;
  showChain?: boolean;
  index?: number;
  onBuy?: (listing: Listing) => void;
}) {
  const spent = useListingSpent(listing.id);
  const listed = listingHasAsk(listing);
  const listedAt = listing.listedAt ? Date.parse(listing.listedAt) : NaN;
  const listedAgo = listed && Number.isFinite(listedAt) ? formatAgo(listedAt) : undefined;
  const href = assetPath(listing.asset.unit, listing.chain);
  if (spent) return null;

  return (
    <article data-testid="listing-card" className="card-hover group glass market-card flex h-full flex-col overflow-hidden rounded-2xl">
      <Link href={href} className="relative block">
        <MediaWell>
          <NftMedia seed={listing.asset.unit} name={listing.name} image={listing.image} sizes="(max-width: 639px) 50vw, (max-width: 1023px) 33vw, 25vw" />
        </MediaWell>
        <div className="absolute right-2 top-2 z-10">
          {listed ? (
            <ListingBadges
              venue={listing.venue}
              quantity={listing.asset.quantity}
              decimals={listing.asset.decimals}
              chain={listing.chain}
              stacked
            />
          ) : (
            <div className="flex flex-col items-end gap-1.5" data-testid="listing-badges" data-stacked="true">
              {showChain ? <ChainBadge chain={listing.chain} /> : null}
              <Badge size="s" variant="down" icon={<PackageMinus className="size-3.5" />} data-testid="unlisted-badge">
                Unlisted
              </Badge>
              <AssetKindBadge quantity={listing.asset.quantity} decimals={listing.asset.decimals} />
            </div>
          )}
        </div>
      </Link>
      <div className="flex flex-1 flex-col gap-2 p-3">
        <Link href={href} className="truncate text-sm font-semibold tracking-tight">
          {listing.name}
        </Link>
        {listed ? (
          <div className="flex items-baseline justify-between gap-2">
            <p className="tabular text-base font-semibold">{formatAda(listing.priceLovelace, listing.chain)}</p>
            {listedAgo ? (
              <p className="shrink-0 text-[11px] text-muted" data-testid="listed-ago">
                {listedAgo}
              </p>
            ) : null}
          </div>
        ) : null}
        <ListingCardActions listing={listing} showMigrate={showMigrate} onBuy={onBuy} />
      </div>
    </article>
  );
}

/** The same eligibility and navigation actions serve cards and compact feeds. */
export function ListingCardActions({ listing, showMigrate = false, onBuy, compact = false }: {
  listing: Listing; showMigrate?: boolean; onBuy?: (listing: Listing) => void; compact?: boolean;
}) {
  const session = useWalletSession();
  const access = listingAccessForSession(listing, session);
  const listed = listingHasAsk(listing);
  const href = assetPath(listing.asset.unit, listing.chain);
  const migrateHref = assetPath(listing.asset.unit, listing.chain, { migrate: true });
  const showBuy = listed && access.reason !== "seller" && access.reason !== "soon" && access.reason !== "wrong-chain";
  return (
        <div className={`relative z-[1] mt-auto flex ${compact ? "flex-nowrap" : "flex-wrap"} gap-1.5 text-sm`}>
          {showBuy ? (
            <>
              {onBuy ? (
                <button
                  type="button"
                  className="btn-primary px-2.5 py-1 text-xs"
                  onClick={() => onBuy(listing)}
                  disabled={!access.canBuy}
                  title={access.buyDisabledReason}
                >
                  Buy
                </button>
              ) : access.canBuy ? (
                <Link href={href} className="btn-primary px-2.5 py-1 text-xs">
                  Buy
                </Link>
              ) : (
                <button
                  type="button"
                  className="btn-primary px-2.5 py-1 text-xs"
                  disabled
                  title={access.buyDisabledReason}
                >
                  Buy
                </button>
              )}
              <AddToCart listing={listing} disabled={!access.canCart} iconOnly={compact} />
            </>
          ) : null}
          {access.reason === "soon" ? (
            <button type="button" className="btn-ghost px-2.5 py-1 text-xs" disabled>
              Soon
            </button>
          ) : null}
          {access.canList ? (
            <Link href={href} className="btn-primary px-2.5 py-1 text-xs" title="This wallet holds this asset">
              List
            </Link>
          ) : null}
          {listed && access.canUnlist ? (
            <Link href={href} className="btn-primary px-2.5 py-1 text-xs">
              Unlist
            </Link>
          ) : null}
          {access.reason === "wrong-chain" ? (
            <Link href={href} className="btn-ghost px-2.5 py-1 text-xs">
              View
            </Link>
          ) : null}
          {listed && showMigrate && access.canMigrate ? (
            <Link href={migrateHref} className="btn-ghost px-2.5 py-1 text-xs">
              Migrate
            </Link>
          ) : null}
        </div>
  );
}
