import { UnavailableState } from "@/components/ui/unavailable-state";
import { notFound } from "next/navigation";
import type { Metadata } from "next";
import { loadAssetPage } from "@/lib/catalog-loaders";
import { buyIntent, collectionRoyalty, migrateIntent, unlistIntent, formatAda } from "@aggro/tx";
import { assetPath, collectionPath, isCatalogNft, SITE_DESCRIPTION, marketOrderCan } from "@aggro/types";
import { AssetOffers } from "@/components/asset-offers";
import { AssetMarketControls } from "@/components/asset-market-controls";
import { AssetOwner } from "@/components/asset-owner";
import { AssetKindBadge, ChainBadge, VenueBadge } from "@/components/venue-badge";
import { AssetMediaGallery } from "@/components/asset-media-gallery";
import { AssetTraits } from "@/components/asset-traits";
import { MarketActivity } from "@/components/market-activity";
import { UsdHint } from "@/components/ada-usd";
import { FavoriteButton } from "@/components/favorite-button";
import { Badge } from "@/components/badge";
import { NativeAssets, ListingNativeConsideration } from "@/components/native-assets";
import { assetOwnerAddress } from "@/lib/asset-owner";
import { onDesk, requireUrlChain } from "@/lib/chain-route";
import { pageMetadata } from "@/lib/site";
import { assetOgImages } from "@/lib/api-media";
import { marketAssetRouteAvailable,rawOfferTargetRequests,rawTokenRiotPeerOffers,rawOrderHistoryForUnit } from "@/lib/market-asset-route";
import Link from "next/link";

export async function generateMetadata({
  params,
}: {
  params: Promise<{ chain: string; unit: string }>;
}): Promise<Metadata> {
  const { chain: chainSegment, unit } = await params;
  const chain = requireUrlChain(chainSegment);
  const { resolved, catalog, story } = await loadAssetPage(unit, chain);
 if (catalog.loadError) return pageMetadata({ title: "Market temporarily unavailable" });
  if (!resolved || !marketAssetRouteAvailable(resolved.listing, catalog.offers,story.events)) return pageMetadata({ title: "Not found" });
  return await pageMetadata({
    title: resolved.listing.name,
    description: resolved.listing.description || SITE_DESCRIPTION,
    path: assetPath(resolved.listing.asset.unit, chain),
    images: assetOgImages(resolved.listing),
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
  const { catalog, resolved, story } = await loadAssetPage(unit, chain);
  if (catalog.loadError) return <UnavailableState title="Asset market is temporarily unavailable" />;
  if (!resolved || !marketAssetRouteAvailable(resolved.listing, catalog.offers,story.events)) notFound();
  const { listing, listed } = resolved;
  const rawRequests=!listing.marketOrder&&!isCatalogNft(listing.asset)?rawOfferTargetRequests(listing.asset.unit,catalog.offers):[];
  const rawPeers=!listing.marketOrder?rawTokenRiotPeerOffers(listing.asset.unit,catalog.offers):[];
  const rawHistory=!listed&&!listing.marketOrder&&!isCatalogNft(listing.asset)?rawOrderHistoryForUnit(listing.asset.unit,story.events):[];
  const collection = catalog.collections.find(
    (item) => item.policyId === listing.collectionPolicyId && onDesk(item, chain),
  );
  const royalty = collectionRoyalty(listing, catalog.collections);
  const buy =
    listed && marketOrderCan(listing, "buy")
      ? buyIntent([listing], royalty.bps, royalty.address)
      : undefined;
  const unlist = listed && marketOrderCan(listing, "unlist") ? unlistIntent([listing]) : undefined;
  const migrateTx =
    listed && marketOrderCan(listing, "migrate") ? migrateIntent(listing) : undefined;

  const owner = assetOwnerAddress(listing);

  return (
    <div className="space-y-5">
      <div className="grid items-start gap-4 lg:grid-cols-[minmax(0,1fr)_minmax(0,1fr)]">
        <AssetMediaGallery listing={listing} />
        <div data-testid="asset-info-panel" className="surface-panel flex min-w-0 flex-col gap-4 p-3 sm:p-4">
          <div>
            <div className="flex items-start justify-between gap-3">
              <h1 className="min-w-0 break-words text-xl font-semibold sm:text-2xl tracking-tight">{listing.name}</h1>
              <FavoriteButton chain={listing.chain ?? chain} unit={listing.asset.unit} />
            </div>
            {collection ? (
              <Link
                href={collectionPath(collection.policyId, chain)}
                className="mt-1 inline-block text-sm text-muted hover:text-foreground"
              >
                {collection.title}
              </Link>
            ) : null}
            <AssetOwner chain={chain} unit={listing.asset.unit} fallback={owner} />
            <div className="badge-row mt-3 gap-1.5" data-testid="asset-identity-badges">
              <ChainBadge chain={listing.chain} />
              {!(listing.marketOrder||rawPeers.length||rawRequests.length||rawHistory.length) ? <AssetKindBadge quantity={listing.asset.quantity} decimals={listing.asset.decimals} /> : null}
            </div>
          </div>
          <AssetTraits
            description={listing.description}
            traits={listing.traits}
            policyId={listing.asset.policyId}
          />
        </div>
      </div>

      <section data-testid="asset-market" aria-label="Asset market" className="space-y-4 border-t border-border pt-4">
            {(listing.marketOrder||rawPeers.length||rawRequests.length||rawHistory.length) ? <div className="badge-row gap-1.5" data-testid="asset-market-state"><Badge data-testid="raw-source-order-label" size="s">Raw source order</Badge> : rawPeers.length ? <Badge data-testid="raw-peer-offering-label" size="s">Raw bound exchange</Badge> : rawRequests.length ? <Badge data-testid="raw-offer-target-label" size="s">Raw offer target</Badge> : rawHistory.length ? <Badge data-testid="recorded-raw-order-label" size="s">Recorded raw order</Badge></div> : null}
          {rawHistory.length&&!rawPeers.length&&!rawRequests.length?<section className="min-w-0 space-y-2 border-t border-border pt-3" aria-label="Recorded raw order"><p className="text-xs text-muted">{listing.asset.quantity===undefined?"Global supply unavailable.":`Global supply: ${listing.asset.quantity} raw units.`} No current offer is available. The original recorded order is read-only.</p><p className="break-all text-xs text-muted">Unit: {listing.asset.unit}</p></section>:null}
          {rawPeers.length?<section className="min-w-0 space-y-2 border-t border-border pt-3" aria-label="Existing raw bound exchanges"><p className="text-xs text-muted">{listing.asset.quantity===undefined?"Global supply unavailable.":`Global supply: ${listing.asset.quantity} raw units.`} This native unit belongs to an existing complete Offering. Its counterpart is an ADA-only protocol source.</p><p className="break-all text-xs text-muted">Unit: {listing.asset.unit}</p></section>:null}
          {rawRequests.length?<section aria-label="Raw offer target quantities" data-testid="raw-offer-target-details" className="min-w-0 space-y-3 border-t border-border pt-3">
            <p className="text-xs text-muted">{listing.asset.quantity===undefined?"Global supply unavailable.":`Global supply: ${listing.asset.quantity} raw units.`} Requested quantities below describe each existing order.</p>
            <p className="break-all text-xs text-muted">Unit: {listing.asset.unit}</p>
            <ul className="min-w-0 space-y-3">{rawRequests.map(request=><li className="min-w-0 space-y-1" key={request.orderId}>
              {request.exactQuantity!=="0"?<NativeAssets assets={[{unit:listing.asset.unit,quantity:request.exactQuantity}]} label="Exact requested target quantity"/>:null}
              {request.wildcardQuantity!=="0"?<p className="break-words text-xs">Plus {request.wildcardQuantity} raw units under this policy. Choose the required asset names and quantities in the offer review.</p>:null}
              <p className="break-all text-xs text-muted">Existing order: {request.orderId}</p>
            </li>)}</ul>
          </section>:null}
        {listed ? (
          <div className="flex flex-wrap items-end justify-between gap-3 py-1">
            <div className="min-w-0 space-y-2" data-testid="asset-listing">
              <p className="text-xs font-medium uppercase tracking-wider text-muted">{listing.recoveryOnly ? "Owner recovery" : "Current ask"}</p>
              <VenueBadge venue={listing.venue} chain={listing.chain} />
              <div data-testid="asset-ask" className="flex flex-wrap items-baseline gap-x-2 tabular text-2xl font-semibold tracking-tight">
                {listing.recoveryOnly ? <span className="text-sm">Recover the complete source value</span> : listing.marketOrder || listing.nativePrice || listing.priceAssets?.length ? <ListingNativeConsideration listing={listing} /> : <><span>{formatAda(listing.priceLovelace, listing.chain)}</span><UsdHint lovelace={listing.priceLovelace} size="lg" /></>}
              </div>
            </div>
            <AssetMarketControls
              listing={listing}
              listed
              buy={buy}
              unlist={unlist}
              migrate={migrateTx}
              preferMigrate={migrate === "1" && listing.venue !== "aggro"}
            />
          </div>
        ) : (
          <AssetMarketControls listing={listing} listed={false} />
        )}
      </section>

      <section aria-label="Offers and activity" className="space-y-4">
        <AssetOffers listing={listing} offers={catalog.offers} royalty={royalty} existingOnly={(rawRequests.length>0||rawPeers.length>0||rawHistory.length>0)&&!isCatalogNft(listing.asset)} />
        <MarketActivity events={story.events} headline={story.headline} />
      </section>
    </div>
  );
}
