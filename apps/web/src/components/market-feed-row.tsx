"use client";

import Link from "next/link";
import {
  assetPath,
  listingHasAsk,
  type Listing,
  type Sale,
} from "@aggro/types";
import { formatAda, formatAgo } from "@aggro/tx";
import { NftMedia } from "@/components/nft-media";
import { AssetKindBadge, VenueBadge } from "@/components/venue-badge";
import { ListingCardActions } from "@/components/listing-card";
import { useListingSpent } from "@/lib/spent-listings";
import { marketFeedTime, type MarketFeedItem } from "@/lib/market-feed";
import { ListingNativeConsideration } from "@/components/native-assets";
import styles from "./market-feed.module.css";

function FeedRow({
  item,
  children,
}: {
  item: MarketFeedItem;
  children?: React.ReactNode;
}) {
  const href = assetPath(item.asset.unit, item.chain);
  const time = marketFeedTime(item);
  return (
    <article
      className={styles.row}
      data-testid={"soldAt" in item ? "market-sale-row" : "market-listing-row"}
    >
      <Link
        href={href}
        className={styles.media}
        aria-label={`View ${item.name}`}
      >
        <NftMedia
          seed={item.asset.unit}
          name={item.name}
          image={item.image}
          sizes="40px"
          compact
        />
      </Link>
      <div className={styles.identity}>
        <Link href={href} className={styles.title} title={item.name}>
          {item.name || "Unnamed asset"}
        </Link>
        <div className="badge-row gap-1">
          <VenueBadge venue={item.venue} chain={item.chain} />
          <AssetKindBadge
            quantity={item.asset.quantity}
            decimals={item.asset.decimals}
          />
        </div>
      </div>
      <div className={styles.quote}>
        {"recoveryOnly" in item && item.recoveryOnly ? <p className="text-xs text-muted">Owner recovery</p> : "nativePrice" in item && item.nativePrice || item.priceAssets?.length ? <ListingNativeConsideration listing={item} /> : <p className="tabular font-semibold">{formatAda(item.priceLovelace, item.chain)}</p>}
        <p className="text-[11px] text-muted" suppressHydrationWarning>
          {Number.isFinite(time) ? formatAgo(time) : "Date unavailable"}
        </p>
      </div>
      {children ? <div className={styles.actions}>{children}</div> : null}
    </article>
  );
}

export function MarketListingRow({ listing }: { listing: Listing }) {
  const spent = useListingSpent(listing.id);
  if (spent || !listingHasAsk(listing)) return null;
  return (
    <FeedRow item={listing}>
      <ListingCardActions listing={listing} showMigrate compact />
    </FeedRow>
  );
}
export function MarketSaleRow({ sale }: { sale: Sale }) {
  return <FeedRow item={sale} />;
}
