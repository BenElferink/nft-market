"use client";

import {CnftEscrowBatchActions} from "./cnft-escrow-batch-actions";
import { Tabs, TabPanel } from "@/components/ui/tabs";
import { Activity, Grid2X2, HandCoins } from "lucide-react";
import { useCallback, useMemo, useState } from "react";
import type { CollectionRecord, Listing, Offer, TxIntent, Venue } from "@aggro/types";
import { matchesVenue, marketOrderCan, sourceOfferCompatibility, listingHasAsk, assetKindFromQuantity, resolveChain, VENUE_LABEL } from "@aggro/types";
import type { ActivityEvent } from "@/lib/catalog-types";
import {
  acceptOfferIntent,
  buyIntent,
  cancelOfferIntent,
  collectionRoyalty,
  formatAda,
  policyRoyalty,
} from "@aggro/tx";
import {
  isDefaultCollectionTwitter,
  ownerCollectionMedia,
  xProfileUrl,
} from "@aggro/types";
import { CollectionQuotes } from "@/components/collection-quotes";
import { CollectionSettingsButton } from "@/components/collection-settings-form";
import { OwnerOnly } from "@/components/owner-only";
import { collectionOwnerKey } from "@/lib/owner";
import { CopyButton } from "@/components/copy-button";
import { OfferForm } from "@/components/offer-form";
import { NativeAssets } from "@/components/native-assets";
import { OfferDepthChart } from "@/components/offer-depth-chart";
import { NftMedia } from "@/components/nft-media";
import { collectionArt } from "@/lib/collection-art";
import { AssetExplorer } from "@/components/catalog-desks";
import { ActivityFeed } from "@/components/activity-feed";
import { Drawer } from "@/components/drawer";
import { TxConfirmDrawer } from "@/components/tx-confirm-drawer";
import { WindowFeed } from "@/components/window-feed";
import { publicAPI } from "@/lib/public-api";
import { useDeskFeed } from "@/lib/use-desk-feed";
import { feedRestoreKey } from "@/lib/scroll-restore";
import { XGlyph } from "@/components/brand-marks";
import { TruncatedAddress } from "@/components/truncated-address";
import { OfferRowActions } from "@/components/offer-row-actions";
import { listingAccessForSession } from "@/lib/listing-access";
import { assetOwnerAddress } from "@/lib/asset-owner";
import { offerFillPayoutAddress, sessionCanFillOffer } from "@/lib/offer-fill";
import { sessionHoldsUnit } from "@/lib/wallet-balance";
import { ChainBadge } from "@/components/venue-badge";
import { VenueFilter } from "@/components/venue-filter";
import { FilterButton, FilterDrawer } from "@/components/filter-drawer";
import { controlsPayment, sessionIdentity } from "@/lib/cardano-address";
import { connectedNetworkError } from "@/lib/listing-access";
import { offersForCollection } from "@/lib/offers";
import { orderSourceKey } from "@/lib/order-source";
import { isAggroFeeReceiptUnit } from "@/lib/fee-receipts";
import { useWalletSession } from "@/components/wallet-session";
import { stakeAddressFrom } from "@/lib/cardano-address";
import type { CollectionDiscovery } from "@/lib/collection-discovery";

type OfferAction = "accept" | "cancel";
type Pending =
  | { kind: "offer"; action: OfferAction; offer: Offer; listing?: Listing; assetUnit?: string }
  | { kind: "buy"; listing: Listing };

function confirmLabel(pending: Pending): string {
  if (pending.kind === "buy") return "Confirm buy";
  if (pending.action === "accept") {
    return pending.listing ? `Confirm accept ${pending.listing.name}` : "Confirm accept";
  }
  return "Confirm cancel";
}

type Tab = "assets" | "offers";
/** A slow or failed read keeps the page up: the panel shows this instead of its data. */
export type PanelState = { status: "loading" | "error"; retry: () => void };

function PanelStatus({ state, what }: { state: PanelState; what: string }) {
  if (state.status === "error") {
    return (
      <div role="alert" data-testid={`${what}-error`} className="surface-panel flex flex-wrap items-center gap-3 p-4 text-sm">
        <span className="text-danger">We couldn’t load {what} right now.</span>
        <button type="button" className="btn-ghost px-3 py-2" onClick={state.retry}>Retry</button>
      </div>
    );
  }
  return (
    <div role="status" aria-busy="true" aria-label={`Loading ${what}`} data-testid={`${what}-loading`} className="grid grid-cols-2 gap-3 sm:grid-cols-3 lg:grid-cols-4">
      {Array.from({ length: 8 }, (_, index) => <div key={index} className="media-skeleton aspect-square rounded-[20px]" />)}
    </div>
  );
}

const offerKey = (offer: Offer) => offer.projectionId ?? offer.id;

export function CollectionDesk({
  collection,
  listings,
  offers,
  events,
  latestMintImage,
  latestMintUnit,
  infinite,
  discovery,
  deskState,
  activityState,
  onActivityOpen,
}: {
  collection: CollectionRecord;
  listings: Listing[];
  offers: Offer[];
  events: ActivityEvent[];
  latestMintImage?: string;
  /** Catalogue unit of `latestMintImage`, paired with it (the live desk lookup). */
  latestMintUnit?: string;
  infinite?: { hasMoreAssets: boolean; hasMoreOffers: boolean; nextAssetCursor: string | null; facets: { trait: string; values: string[] }[] };
  discovery?: CollectionDiscovery;
  /** Set while the asset/offer desk is loading or has failed. */
  deskState?: PanelState;
  /** Set while activity is loading or has failed. */
  activityState?: PanelState;
  /** Called as the activity drawer opens, so its feed is read only when someone looks. */
  onActivityOpen?: () => void;
}) {
  const session = useWalletSession();
  const identity = sessionIdentity(session);
  const networkError = connectedNetworkError(session);
  const royalty = policyRoyalty(collection);
  const ownAsks = useMemo(
    () =>
      listings.filter(
        (item) => item.collectionPolicyId === collection.policyId && resolveChain(item.chain) === resolveChain(collection.chain) && listingHasAsk(item) && assetKindFromQuantity(item.asset.quantity) === "nft" && !isAggroFeeReceiptUnit(item.asset.unit) && listingAccessForSession(item, session).canUnlist,
      ),
    [listings, session, collection.policyId, collection.chain],
  );
  const heldHere = useMemo(
    () =>
      [...session.heldUnits].filter(
        (unit) => unit.startsWith(collection.policyId) && unit.length > collection.policyId.length && sessionHoldsUnit(session.heldUnits, unit),
      ),
    [session.heldUnits, collection.policyId],
  );
  const [chosenSource, setChosenSource] = useState("");
  const [chosenUnit, setChosenUnit] = useState("");
  const selectedAsk = ownAsks.find(item => orderSourceKey(item) === chosenSource);
  const selectedUnit = heldHere.includes(chosenUnit) ? chosenUnit : undefined;
  // Listed candidates already passed their own contract's ownership check.
  // A different first source must not determine the selected NFT's authority.
  const canFillOffers = Boolean(selectedAsk) || sessionCanFillOffer({
    identity,
    connectedChain: session.connectedChain,
    chain: collection.chain,
    holdsAsset: Boolean(selectedUnit),
  });
  const [tab, setTab] = useState<Tab>("assets");
  const [activityOpen, setActivityOpen] = useState(false);
  const [filtersOpen, setFiltersOpen] = useState(false);
  const [assetActiveFilters, setAssetActiveFilters] = useState(0);
  const [localVenue, setLocalVenue] = useState<Venue | undefined>();
  const venue = discovery ? discovery.filters.venue : localVenue;
  const setVenue = (next?: Venue) => {
    if (discovery) discovery.onChange({ ...discovery.filters, venue: next });
    else setLocalVenue(next);
  };
  const [pending, setPending] = useState<Pending | null>(null);
  const filteredListings = useMemo(
    () => listings.filter((listing) => matchesVenue(listing.venue, venue)),
    [listings, venue],
  );
  const offerQueryKey = JSON.stringify({ policy: collection.policyId, venue });
  const fetchOffers = useCallback(async (offset: number, limit: number, signal: AbortSignal) => {
    const { policy, venue } = JSON.parse(offerQueryKey);
    const page = await publicAPI.collectionDesk({ path: { chain: "cardano", policy }, query: { view: "offers", venue, limit, offset }, signal });
    return { items: page.offers, hasMore: page.hasMoreOffers ?? false };
  }, [offerQueryKey]);
  const ownOffers = useCallback(
    (items: Offer[]) => offersForCollection(items, collection.policyId).filter((offer) => matchesVenue(offer.venue, venue)),
    [collection.policyId, venue],
  );
  const localOffers = useMemo(() => infinite ? [] : ownOffers(offers), [infinite, offers, ownOffers]);
  const offerFeed = useDeskFeed({
    infinite: infinite !== undefined, queryKey: offerQueryKey,
    seedKey: JSON.stringify({ policy: collection.policyId, venue: undefined }), seed: offers, seedHasMore: infinite?.hasMoreOffers ?? false,
    local: localOffers, fetchPage: fetchOffers, select: ownOffers, getKey: offerKey, label: "Results", estimatedItemHeight: 84,
  });
  // The depth chart reads the offers in memory: the server's first page until the feed has loaded.
  const collectionOffers = useMemo(() => {
    if (offerFeed.errorKind === "initial") return [];
    if (!offerFeed.loaded) return ownOffers(offers);
    const loaded: Offer[] = [];
    for (let index = 0; index < offerFeed.count; index++) {
      const offer = offerFeed.getItem(index);
      if (offer) loaded.push(offer);
    }
    return loaded;
    // eslint-disable-next-line react-hooks/exhaustive-deps -- the store reports changes through these counters
  }, [offerFeed.loaded, offerFeed.errorKind, offerFeed.count, offerFeed.residentPages, offerFeed.key, offers, ownOffers]);
  const offersPartial = (!offerFeed.loaded && (infinite?.hasMoreOffers ?? false)) || offerFeed.hasMore || offerFeed.atCheckpoint || offerFeed.residentPages < offerFeed.pageCount || offerFeed.ended === "ceiling";
  const pendingIntent: TxIntent | null = pending
    ? pending.kind === "buy"
      ? buyIntent([pending.listing], collectionRoyalty(pending.listing, [collection]))
      : pending.action === "accept"
      ? acceptOfferIntent(pending.offer, {
          sellerAddress: offerFillPayoutAddress({ identity, listingSeller: pending.listing ? assetOwnerAddress(pending.listing) : undefined, holdsAsset: !pending.listing && sessionHoldsUnit(session.heldUnits, pending.assetUnit) }),
          royalty,
          listing: pending.listing,
          assetUnit: pending.assetUnit,
        })
      : cancelOfferIntent(pending.offer)
    : null;

  return (
    <div className="space-y-5">
      <section className="surface-panel collection-profile relative overflow-hidden">
        <div className="relative h-32 overflow-hidden sm:h-40 lg:h-44">
          <NftMedia
            seed={`${collection.policyId}-banner`}
            name={collection.title}
            image={collectionArt(collection, latestMintImage, latestMintUnit).banner}
            sizes="100vw"
            priority
            kind="banner"
          />
        </div>
        <div className="flex flex-wrap items-start justify-between gap-3 p-3 sm:p-4">
          <div className="flex min-w-0 flex-1 items-start gap-3">
            <div className="relative -mt-10 h-16 w-16 shrink-0 overflow-hidden rounded-[var(--radius-control)] border-4 border-card bg-card shadow-sm sm:h-18 sm:w-18">
              <NftMedia
                seed={collection.policyId}
                name={collection.title}
                image={collectionArt(collection, latestMintImage, latestMintUnit).logo}
                sizes="80px"
                kind="logo"
              />
            </div>
            <div className="min-w-0">
              <div className="flex flex-wrap items-center gap-2">
                <h1 className="min-w-0 break-words text-xl font-semibold tracking-tight sm:text-2xl">
                  {collection.title}
                </h1>
                <ChainBadge chain={collection.chain} />
              </div>
              {collection.description ? (
                <details className="mt-2 max-w-xl text-sm text-muted">
                  <summary className="w-fit cursor-pointer text-foreground">About this collection</summary>
                  <p className="mt-2 whitespace-pre-line break-words leading-relaxed">{collection.description}</p>
                </details>
              ) : null}
              <div className="mt-2 flex min-w-0 items-center gap-2">
                <span className="shrink-0 text-[11px] font-semibold uppercase tracking-[0.12em] text-muted">
                  Policy ID
                </span>
                <code
                  className="min-w-0 truncate font-mono text-[11px] text-muted"
                  title={collection.policyId}
                >
                  {collection.policyId}
                </code>
                <CopyButton
                  value={collection.policyId}
                  label="Copy"
                  ariaLabel="Copy policy ID"
                  testId="copy-policy-id"
                />
              </div>
            </div>
          </div>
          <div className="absolute right-4 top-4 z-10 flex items-center gap-2">
            {collection.socials.twitter && !isDefaultCollectionTwitter(collection.socials.twitter) ? (
              <a
                className="btn-ghost p-2"
                href={xProfileUrl(collection.socials.twitter)}
                target="_blank"
                rel="noreferrer"
                aria-label="Owner on X"
                data-testid="collection-x"
              >
                <XGlyph className="h-4 w-4" />
              </a>
            ) : null}
            <OwnerOnly ownerStakeKey={collectionOwnerKey(collection)}>
              <CollectionSettingsButton
                policyId={collection.policyId}
                chain={collection.chain}
                initial={{
                  revision: collection.revision,
                  title: collection.title,
                  description: collection.description,
                  ownerStakeKey: collection.ownerStakeKey ?? stakeAddressFrom(collection.ownerAddress) ?? "",
                  ownerAddress: collection.ownerAddress,
                  royaltyBps: collection.royaltyBps ?? 0,
                  logo: ownerCollectionMedia(collection.logo),
                  banner: ownerCollectionMedia(collection.banner),
                  twitter: collection.socials.twitter,
                  discord: collection.socials.discord,
                  website: collection.socials.website,
                }}
              />
            </OwnerOnly>
          </div>
        </div>
        <div className="border-t border-border p-3 sm:p-4">
          <CollectionQuotes collection={collection} size="header" />
        </div>
      </section>

      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex flex-wrap items-center gap-2">
          <Tabs id="collection-market" label="Collection market" value={tab} onChange={(value) => {
            setActivityOpen(false);
            setFiltersOpen(false);
            setTab(value);
          }} className="seg seg-accent" options={[
            { value: "assets", label: <><Grid2X2 aria-hidden="true" className="h-4 w-4" />Assets</> },
            { value: "offers", label: <><HandCoins aria-hidden="true" className="h-4 w-4" />Offers</> },
          ]} />
          <button
            type="button"
            className="btn-ghost inline-flex items-center gap-2 px-3 py-2 text-sm"
            data-testid="collection-activity-open"
            data-active={activityOpen}
            aria-expanded={activityOpen}
            aria-haspopup="dialog"
            onClick={() => {
              if (!activityOpen) onActivityOpen?.();
              setActivityOpen((open) => !open);
            }}
          >
            <Activity aria-hidden="true" className="h-4 w-4" />Activity
          </button>
        </div>
        <FilterButton
          onClick={() => setFiltersOpen(true)}
          activeCount={tab === "assets" ? assetActiveFilters : venue ? 1 : 0}
          testId={tab === "assets" ? "asset-filters-open" : "collection-venue-filters-open"}
        />
      </div>

      {tab === "assets" ? null : (
        <FilterDrawer
          open={filtersOpen}
          onClose={() => setFiltersOpen(false)}
          testId="collection-venue-filters-drawer"
          clearDisabled={!venue}
          onClear={() => setVenue(undefined)}
        >
          <VenueFilter value={venue} onChange={setVenue} stacked className="w-full" />
        </FilterDrawer>
      )}

      <TabPanel id="collection-market" value="assets" selectedValue={tab}>
      {tab === "assets" && deskState ? <PanelStatus state={deskState} what="assets" /> : tab === "assets" ? (
        <AssetExplorer
          discovery={discovery}
          collectionTitle={collection.title}
          listings={infinite ? listings : filteredListings}
          infinite={infinite ? { policy: collection.policyId, hasMore: infinite.hasMoreAssets, nextCursor: infinite.nextAssetCursor, facets: infinite.facets } : undefined}
          showMigrate
          venue={venue}
          onVenueChange={setVenue}
          filtersOpen={filtersOpen}
          onFiltersOpenChange={setFiltersOpen}
          onActiveFiltersChange={setAssetActiveFilters}
          onBuy={(item) => setPending({ kind: "buy", listing: item })}
        />
      ) : null}

      </TabPanel>

      <TabPanel id="collection-market" value="offers" selectedValue={tab}>
      {tab === "offers" && deskState ? <PanelStatus state={deskState} what="offers" /> : tab === "offers" ? (
        <div className="grid grid-cols-1 gap-4 lg:grid-cols-2 lg:items-stretch">
          <div className="space-y-4">
            <CnftEscrowBatchActions offers={collectionOffers}/>
            <OfferForm policyId={collection.policyId} royalty={royalty} chain={collection.chain} />
            {ownAsks.length > 0 || heldHere.length > 0 ? (
              <label className="block text-sm">
                NFT to sell
                <select
                  className="mt-1 w-full rounded-xl border border-border bg-card px-3 py-2"
                  value={chosenSource ? `ask:${chosenSource}` : chosenUnit ? `unit:${chosenUnit}` : ""}
                  onChange={(event) => {
                    const value = event.target.value;
                    setChosenSource(value.startsWith("ask:") ? value.slice(4) : "");
                    setChosenUnit(value.startsWith("unit:") ? value.slice(5) : "");
                  }}
                >
                  <option value="">Choose an NFT</option>
                  {ownAsks.map((item) => (
                    <option key={orderSourceKey(item)} value={`ask:${orderSourceKey(item)}`}>{item.name} (listed on {VENUE_LABEL[item.venue]})</option>
                  ))}
                  {heldHere.map((unit) => (
                    <option key={unit} value={`unit:${unit}`}>{unit.slice(collection.policyId.length) || unit} (wallet)</option>
                  ))}
                </select>
              </label>
            ) : null}
            {ownAsks.length > 0 ? <p className="text-sm text-muted">Choose the exact NFT to sell. Compatible listed sources use one review. Other supported offers require recovery to your wallet and a new, separate review if the offer still applies.</p> : null}
            <WindowFeed
              feed={offerFeed}
              variant="list"
              label="Collection offers"
              noun="offers"
              restoreKey={feedRestoreKey(`/collections/${collection.policyId}/offers`, { venue })}
              testId="offer-feed"
              loadMoreTestId="offer-load-more"
              estimateRowHeight={84}
              empty={<p className="text-sm text-muted">No collection offers yet.</p>}
              renderItem={(offer) => {
                const isOfferor = controlsPayment(identity, offer.offeror);
                const canFill = marketOrderCan(offer, "acceptOffer") && canFillOffers && !isOfferor && !networkError;
                const chosen = selectedAsk;
                const unit = selectedUnit;
                const compatibility = sourceOfferCompatibility(chosen, offer);
                return (
                  <div
                    data-testid="offer-row"
                    className="glass flex flex-wrap items-center justify-between gap-3 p-3 text-sm"
                  >
                    <div className="flex min-w-0 flex-wrap items-baseline gap-2">
                      <span>{formatAda(offer.amountLovelace, offer.chain ?? collection.chain)}</span>
                      {offer.amountAssets ? <NativeAssets assets={offer.amountAssets} label="Native offer proceeds" /> : null}
                      <TruncatedAddress address={offer.offeror} />
                    </div>
                    <OfferRowActions
                      offer={offer}
                  target={chosen}
                      venue={offer.venue}
                      chain={offer.chain ?? collection.chain}
                      onAccept={
                        canFill && (chosen || unit) && compatibility.compatible
                          ? () =>
                              setPending({
                                kind: "offer",
                                action: "accept",
                                offer,
                                listing: chosen,
                                assetUnit: chosen ? undefined : unit,
                              })
                          : undefined
                      }
                      onCancel={
                        marketOrderCan(offer, "cancelOffer") && isOfferor && !networkError
                          ? () => setPending({ kind: "offer", action: "cancel", offer })
                          : undefined
                      }
                    />
                    {canFill && chosen && !compatibility.compatible ? <p data-testid="offer-source-unavailable" className="basis-full break-words text-xs text-muted">{compatibility.reason} Recover this NFT first, then open a new offer review if the offer still applies. Each transaction needs your confirmation.</p> : null}
                  </div>
                );
              }}
            />
          </div>
          <div className="lg:sticky lg:top-24 lg:self-start">
            <OfferDepthChart
              offers={collectionOffers}
              partial={offersPartial}
              floorLovelace={collection.floorLovelace}
              chain={collection.chain}
            />
          </div>
        </div>
      ) : null}

      </TabPanel>

      <TxConfirmDrawer
        open={pending !== null}
        onClose={() => setPending(null)}
        intent={pendingIntent}
        confirmLabel={pending ? confirmLabel(pending) : "Confirm"}
      />

      <Drawer
        open={activityOpen}
        onClose={() => setActivityOpen(false)}
        title={`${collection.title} activity`}
        testId="collection-activity-drawer"
        wide
        fill
      >
        {activityState ? <PanelStatus state={activityState} what="activity" /> : <ActivityFeed events={events} fillParent showChain={false} />}
      </Drawer>
    </div>
  );
}
