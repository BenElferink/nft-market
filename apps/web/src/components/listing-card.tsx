"use client";

import Link from "next/link";
import type { Listing } from "@aggro/types";
import { assetPath, chainCurrencySymbol, collectionPath, defaultCollectionTitle, displayAssetName, formatTokenAmount, listingHasAsk } from "@aggro/types";
import { TimeAgo } from "@/components/time-ago";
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
    aside={!listed && showChain ? <ChainBadge chain={listing.chain} iconWhenNarrow /> : undefined}
    quote={listing.recoveryOnly ? <p className="text-xs text-muted">Owner recovery</p> : !listed ? undefined : fullTerms && (listing.marketOrder || listing.nativePrice || listing.priceAssets?.length) ? <ListingNativeConsideration listing={listing} /> : <ListingCardPrice listing={listing} />}
    metadata={listed ? <><VenueBadge venue={listing.venue} chain={listing.chain} />
      {Number.isFinite(listedAt) ? <time className="tabular shrink-0 text-[11px] text-muted" data-testid="listed-ago" dateTime={listing.listedAt}><TimeAgo at={listedAt} /></time> : null}</> : undefined}
    actions={<ListingCardActions listing={listing} showMigrate={showMigrate} onBuy={onBuy} />}
  />;
}

/** One line whatever the venue; the asset page spells out a complete order. */
function ListingCardPrice({ listing }: { listing: Listing }) {
  const offered = listing.marketOrder?.offered.length ?? 0;
  return <AssetCardPrice
    label={offered > 1 ? `Current ask · ${offered} asset types` : "Current ask"}
    amount={listing.priceLovelace}
    summary={nativeAskSummary(listing)}
    chain={listing.chain}
    amountTestId="listing-card-amount"
  />;
}

/** Short wording for an ask that needs native assets; undefined for an ADA-only ask. Token decimals are never guessed. */
function nativeAskSummary({ nativePrice, priceAssets, priceLovelace, marketOrder, chain }: Listing) {
  const name = (assetName: string) => displayAssetName(assetName, "Empty asset name");
  const parts = [
    ...(nativePrice
      ? [{ quantity: nativePrice.quantity, name: nativePrice.anyToken ? "a token you choose" : name(nativePrice.assetName) }]
      : (priceAssets ?? []).map(asset => ({ quantity: asset.quantity, name: name(asset.unit.slice(56)) }))),
    ...(marketOrder?.obligations.flatMap(row => row.wildcards ?? []) ?? []).map(wildcard => ({ quantity: wildcard.quantity, name: "a token you choose" })),
  ];
  if (!parts.length) return undefined;
  const ada = /^[1-9][0-9]*$/.test(priceLovelace) ? `${chainCurrencySymbol(chain)}${formatTokenAmount(priceLovelace, 6)}` : undefined;
  if (!ada && parts.length === 1) return `${parts[0].quantity} raw units of ${parts[0].name}`;
  const native = `${parts.length} native ${parts.length === 1 ? "asset" : "assets"}`;
  return ada ? `${ada} + ${native}` : native;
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
        <div data-testid="listing-card-actions" className="relative z-[1] mt-auto flex min-h-[var(--card-actions-height)] flex-nowrap items-center gap-1.5 text-sm">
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
