"use client";

import Link from "next/link";
import type { Listing } from "@aggro/types";
import { assetPath, collectionPath, defaultCollectionTitle, listingHasAsk } from "@aggro/types";
import { formatAgo } from "@aggro/tx";
import { AssetCard, AssetCardPrice } from "@/components/asset-card";
import { ActivityKindBadge } from "@/components/activity-kind-badge";
import { AssetKindBadge, ChainBadge, VenueBadge } from "@/components/venue-badge";
import { AddToCart } from "@/lib/cart";
import { listingAccessForSession, migrateHint } from "@/lib/listing-access";
import { useListingSpent } from "@/lib/spent-listings";
import { useWalletSession } from "@/components/wallet-session";
import { ListingNativeConsideration } from "@/components/native-assets";

export function ListingCard({
  listing,
  showMigrate = false,
  showChain = true,
  onBuy,
  collectionTitle,
}: {
  listing: Listing;
  collectionTitle?: string;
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

  return <AssetCard
    data-testid="listing-card"
    title={listing.name || "Unnamed asset"}
    href={href}
    mediaSeed={listing.asset.unit}
    image={listing.image}
    unit={listing.asset.unit}
    badge={<ActivityKindBadge kind={listed ? "list" : "unlist"} size="s" data-testid={listed ? "listed-badge" : "unlisted-badge"} />}
    cornerBadge={<AssetKindBadge quantity={listing.asset.quantity} decimals={listing.asset.decimals} truncate />}
    subtitle={<Link href={collectionPath(listing.collectionPolicyId, listing.chain)} className="block truncate" title={collectionTitle || defaultCollectionTitle(listing.collectionPolicyId)}>
      {collectionTitle || defaultCollectionTitle(listing.collectionPolicyId)}
    </Link>}
    quote={listing.recoveryOnly ? <p className="text-xs text-muted">Owner recovery</p> : listing.marketOrder || listing.nativePrice || listing.priceAssets?.length ? <ListingNativeConsideration listing={listing} /> : <AssetCardPrice label={listed ? "Current ask" : "No current ask"} amount={listed ? listing.priceLovelace : undefined} chain={listing.chain} amountTestId="listing-card-amount" />}
    metadata={listed ? <><VenueBadge venue={listing.venue} chain={listing.chain} />
      {listedAgo ? <time className="shrink-0 text-[11px] text-muted" data-testid="listed-ago" dateTime={listing.listedAt} suppressHydrationWarning>{listedAgo}</time> : null}</> : showChain ? <ChainBadge chain={listing.chain} /> : undefined}
    actions={<ListingCardActions listing={listing} showMigrate={showMigrate} onBuy={onBuy} />}
  />;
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
              {listing.recoveryOnly ? "Recover assets" : "Unlist"}
            </Link>
          ) : null}
          {access.reason === "wrong-chain" ? (
            <Link href={href} className="btn-ghost px-2.5 py-1 text-xs">
              View
            </Link>
          ) : null}
          {listed && showMigrate && (access.canMigrate || access.canStagedMigrate) ? (
            <Link href={migrateHref} className="btn-ghost px-2.5 py-1 text-xs" title={migrateHint(listing.venue, access.canStagedMigrate)}>
              Migrate
            </Link>
          ) : null}
        </div>
  );
}
