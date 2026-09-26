import { notFound } from "next/navigation";
import type { Metadata } from "next";
import { assetMarketStory, catalogAsset, loadCatalog } from "@aggro/indexer";
import { adapters } from "@aggro/adapters";
import { collectionRoyalty, migrateIntent, unlistIntent, formatAda } from "@aggro/tx";
import { assetPath, collectionPath, SITE_DESCRIPTION, venueCan } from "@aggro/types";
import { AssetOffers } from "@/components/asset-offers";
import { ListingDesk } from "@/components/listing-desk";
import { AssetKindBadge, ChainBadge, VenueBadge } from "@/components/venue-badge";
import { AssetMediaGallery } from "@/components/asset-media-gallery";
import { AssetTraits } from "@/components/asset-traits";
import { MarketActivity } from "@/components/market-activity";
import { TruncatedAddress } from "@/components/truncated-address";
import { UsdHint } from "@/components/ada-usd";
import { assetOwnerAddress } from "@/lib/asset-owner";
import { onDesk, requireUrlChain } from "@/lib/chain-route";
import { pageMetadata } from "@/lib/site";
import Link from "next/link";

export async function generateMetadata({
  params,
}: {
  params: Promise<{ chain: string; unit: string }>;
}): Promise<Metadata> {
  const { chain: chainSegment, unit } = await params;
  const chain = requireUrlChain(chainSegment);
  const catalog = await loadCatalog();
  const resolved = catalogAsset(catalog, unit, chain);
  if (!resolved) return pageMetadata({ title: "Not found" });
  return await pageMetadata({
    title: resolved.listing.name,
    description: resolved.listing.description || SITE_DESCRIPTION,
    path: assetPath(resolved.listing.asset.unit, chain),
    images: resolved.listing.image ? [resolved.listing.image] : undefined,
  });
}

export default async function AssetPage({
  params,
  searchParams,
}: {
  params: Promise<{ chain: string; unit: string }>;
  searchParams: Promise<{ migrate?: string }>;
}) {
  const { chain: chainSegment, unit } = await params;
  const chain = requireUrlChain(chainSegment);
  const { migrate } = await searchParams;
  const catalog = await loadCatalog();
  const resolved = catalogAsset(catalog, unit, chain);
  if (!resolved) notFound();
  const { listing, listed } = resolved;
  const collection = catalog.collections.find(
    (item) => item.policyId === listing.collectionPolicyId && onDesk(item, chain),
  );
  const royalty = collectionRoyalty(listing, catalog.collections);
  const buy = listed ? adapters[listing.venue].buildBuy(listing, royalty.bps, royalty.address) : undefined;
  const unlist = listed ? unlistIntent([listing]) : undefined;
  const migrateTx =
    listed && venueCan(listing.venue, "migrate") ? migrateIntent(listing) : undefined;

  const story = assetMarketStory(catalog, unit);
  const owner = assetOwnerAddress(listing);

  return (
    <div className="space-y-8">
      <div className="grid gap-8 lg:grid-cols-2">
        <AssetMediaGallery listing={listing} />
        <div className="flex flex-col gap-6">
          <div>
            <h1 className="text-3xl font-semibold tracking-tight">{listing.name}</h1>
            {collection ? (
              <Link
                href={collectionPath(collection.policyId, chain)}
                className="mt-1 inline-block text-sm text-muted hover:text-foreground"
              >
                {collection.title}
              </Link>
            ) : null}
            {owner ? (
              <div className="mt-2 flex min-w-0 items-center gap-2">
                <span className="shrink-0 text-[11px] font-semibold uppercase tracking-[0.12em] text-muted">
                  Owner
                </span>
                <TruncatedAddress address={owner} testId="asset-owner" />
              </div>
            ) : null}
            <div className="mt-3 flex flex-wrap gap-1.5" data-testid="asset-identity-badges">
              <ChainBadge chain={listing.chain} />
              <AssetKindBadge quantity={listing.asset.quantity} />
            </div>
          </div>
          <AssetTraits
            description={listing.description}
            traits={listing.traits}
            policyId={listing.asset.policyId}
          />
        </div>
      </div>

      <section
        data-testid="asset-market"
        className="space-y-6 border-t border-border pt-8"
      >
        {listed ? (
          <div className="flex flex-wrap items-end justify-between gap-4">
            <div className="min-w-0 space-y-2" data-testid="asset-listing">
              <VenueBadge venue={listing.venue} />
              <p data-testid="asset-ask" className="flex flex-wrap items-baseline gap-x-2 tabular text-2xl font-semibold tracking-tight">
                <span>{formatAda(listing.priceLovelace, listing.chain)}</span>
                <UsdHint lovelace={listing.priceLovelace} size="lg" />
              </p>
            </div>
            {buy && unlist ? (
              <ListingDesk
                listing={listing}
                unlist={unlist}
                migrate={migrateTx}
                buy={buy}
                preferMigrate={migrate === "1" && listing.venue !== "aggro"}
              />
            ) : null}
          </div>
        ) : (
          <p className="text-sm text-muted" data-testid="asset-unlisted">
            Unlisted. Open offers stay live for the current owner.
          </p>
        )}
        <AssetOffers listing={listing} offers={catalog.offers} royalty={royalty} />
        <MarketActivity events={story.events} headline={story.headline} />
      </section>
    </div>
  );
}
