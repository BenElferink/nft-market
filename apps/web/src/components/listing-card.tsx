"use client";

import Link from "next/link";
import type { Listing } from "@aggro/types";
import { assetPath } from "@aggro/types";
import { formatAda } from "@aggro/tx";
import { ListingBadges } from "@/components/venue-badge";
import { AddToCart } from "@/lib/cart";
import { MediaWell, NftMedia } from "@/components/nft-media";
import { listingAccessForSession } from "@/lib/listing-access";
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
  const session = useWalletSession();
  const access = listingAccessForSession(listing, session);
  const href = assetPath(listing.asset.unit, listing.chain);
  const migrateHref = assetPath(listing.asset.unit, listing.chain, { migrate: true });

  return (
    <article data-testid="listing-card" className="card-hover group glass flex h-full flex-col overflow-hidden rounded-2xl">
      <Link href={href} className="relative block">
        <MediaWell>
          <NftMedia seed={listing.asset.unit} name={listing.name} image={listing.image} />
        </MediaWell>
        <div className="absolute right-2 top-2 z-10">
          <ListingBadges
            venue={listing.venue}
            quantity={listing.asset.quantity}
            chain={listing.chain}
            stacked
            showChain={showChain}
          />
        </div>
      </Link>
      <div className="flex flex-1 flex-col gap-2 p-3">
        <Link href={href} className="truncate text-sm font-semibold tracking-tight">
          {listing.name}
        </Link>
        <p className="tabular text-base font-semibold">{formatAda(listing.priceLovelace, listing.chain)}</p>
        <div className="relative z-[1] mt-auto flex flex-wrap gap-1.5 text-sm">
          {access.reason !== "seller" && access.reason !== "soon" && access.reason !== "wrong-chain" ? (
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
              <AddToCart listing={listing} disabled={!access.canCart} />
            </>
          ) : null}
          {access.reason === "soon" ? (
            <button type="button" className="btn-ghost px-2.5 py-1 text-xs" disabled>
              Soon
            </button>
          ) : null}
          {access.canUnlist ? (
            <Link href={href} className="btn-primary px-2.5 py-1 text-xs">
              Unlist
            </Link>
          ) : null}
          {access.reason === "wrong-chain" ? (
            <Link href={href} className="btn-ghost px-2.5 py-1 text-xs">
              View
            </Link>
          ) : null}
          {showMigrate && access.canMigrate ? (
            <Link href={migrateHref} className="btn-ghost px-2.5 py-1 text-xs">
              Migrate
            </Link>
          ) : null}
        </div>
      </div>
    </article>
  );
}
