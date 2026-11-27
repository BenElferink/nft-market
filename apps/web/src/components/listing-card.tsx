"use client";

import type { ReactNode } from "react";
import Link from "next/link";
import type { Listing } from "@aggro/types";
import { assetPath, collectionPath, defaultCollectionTitle, listingHasAsk } from "@aggro/types";
import { TimeAgo } from "@/components/time-ago";
import { AssetCard, AssetCardPrice } from "@/components/asset-card";
import { ActivityKindBadge } from "@/components/activity-kind-badge";
import { AssetKindBadge, ChainBadge, VenueBadge } from "@/components/venue-badge";
import { AddToCart } from "@/lib/cart";
import { listingAccessForSession, migrateHint } from "@/lib/listing-access";
import { useListingSpent } from "@/lib/spent-listings";
import { useWalletSession } from "@/components/wallet-session";
import { ListingNativeConsideration, nativeSummary } from "@/components/native-assets";

export function ListingCard({
  listing,
  showMigrate = false,
  showChain = true,
  onBuy,
  collectionTitle,
  fullTerms = false,
}: {
  listing: Listing;
  collectionTitle?: string;
  showMigrate?: boolean;
  showChain?: boolean;
  index?: number;
  onBuy?: (listing: Listing) => void;
  /** Review surfaces outside a grid spell out a complete order; grid cards keep a one-line price. */
  fullTerms?: boolean;
}) {
  const spent = useListingSpent(listing.id);
  const listed = listingHasAsk(listing);
  const listedAt = listing.listedAt ? Date.parse(listing.listedAt) : NaN;
  const href = assetPath(listing.asset.unit, listing.chain);
  if (spent) return null;

  const age = listed && Number.isFinite(listedAt)
    ? <time className="tabular" data-testid="listed-ago" dateTime={listing.listedAt}><TimeAgo at={listedAt} /></time>
    : undefined;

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
    aside={listed ? <VenueBadge venue={listing.venue} chain={listing.chain} /> : showChain ? <ChainBadge chain={listing.chain} iconWhenNarrow /> : undefined}
    quote={listing.recoveryOnly ? <p className="text-xs text-muted">Owner recovery{age ? <><span aria-hidden="true"> · </span>{age}</> : null}</p>
      : !listed ? undefined
      : fullTerms && (listing.marketOrder || listing.nativePrice || listing.priceAssets?.length) ? <><ListingNativeConsideration listing={listing} />{age ? <p className="text-[11px] text-muted">Listed<span aria-hidden="true"> · </span>{age}</p> : null}</>
      : <ListingCardPrice listing={listing} age={age} />}
    actions={<ListingCardActions listing={listing} showMigrate={showMigrate} onBuy={onBuy} />}
  />;
}

/** The one-line "Current ask" every card shows, whatever the venue; the asset page spells out a complete order. */
export function ListingCardPrice({ listing, age }: { listing: Listing; age?: ReactNode }) {
  const offered = listing.marketOrder?.offered.length ?? 0;
  return <AssetCardPrice
    label={offered > 1 ? `Current ask · ${offered} asset types` : "Current ask"}
    age={age}
    amount={listing.priceLovelace}
    summary={nativeSummary({ nativePrice: listing.nativePrice, assets: listing.priceAssets, wildcards: listing.marketOrder?.obligations.flatMap(row => row.wildcards ?? []), lovelace: listing.priceLovelace, chain: listing.chain })}
    chain={listing.chain}
    amountTestId="listing-card-amount"
  />;
}

/** The same eligibility and navigation actions serve cards and compact feeds. */
export function ListingCardActions({ listing, showMigrate = false, onBuy }: {
  listing: Listing; showMigrate?: boolean; onBuy?: (listing: Listing) => void;
  /** Accepted for existing callers; cards always use the single compact row. */
  compact?: boolean;
}) {
  const session = useWalletSession();
  const access = listingAccessForSession(listing, session);
  const listed = listingHasAsk(listing);
  const href = assetPath(listing.asset.unit, listing.chain);
  const migrateHref = assetPath(listing.asset.unit, listing.chain, { migrate: true });
  const showBuy = listed && access.reason !== "seller" && access.reason !== "soon" && access.reason !== "wrong-chain";
  // A card with an ask keeps the row's height from first paint, so buttons that follow the wallet session do not
  // move it. An unlisted card has a row only when it has something to put in it.
  if (!listed && !access.canList && access.reason !== "soon" && access.reason !== "wrong-chain") return null;
  return (
        <div data-testid="listing-card-actions" className="relative z-[1] flex min-h-[var(--card-actions-height)] flex-nowrap items-center gap-1.5 text-sm">
          {showBuy ? (
            <>
              {onBuy ? (
                <button
                  type="button"
                  className="btn-primary btn-card"
                  onClick={() => onBuy(listing)}
                  disabled={!access.canBuy}
                  title={access.buyDisabledReason}
                >
                  Buy
                </button>
              ) : access.canBuy ? (
                <Link href={href} className="btn-primary btn-card">
                  Buy
                </Link>
              ) : (
                <button
                  type="button"
                  className="btn-primary btn-card"
                  disabled
                  title={access.buyDisabledReason}
                >
                  Buy
                </button>
              )}
              <AddToCart listing={listing} disabled={!access.canCart} iconOnly />
            </>
          ) : null}
          {access.reason === "soon" ? (
            <button type="button" className="btn-ghost btn-card" disabled>
              Soon
            </button>
          ) : null}
          {access.canList ? (
            <Link href={href} className="btn-primary btn-card" title="This wallet holds this asset">
              List
            </Link>
          ) : null}
          {listed && access.canUnlist ? (
            <Link href={href} className="btn-primary btn-card">
              {listing.recoveryOnly ? "Recover assets" : "Unlist"}
            </Link>
          ) : null}
          {access.reason === "wrong-chain" ? (
            <Link href={href} className="btn-ghost btn-card">
              View
            </Link>
          ) : null}
          {listed && showMigrate && (access.canMigrate || access.canStagedMigrate) ? (
            <Link href={migrateHref} className="btn-ghost btn-card" title={migrateHint(listing.venue, access.canStagedMigrate)}>
              Migrate
            </Link>
          ) : null}
        </div>
  );
}
