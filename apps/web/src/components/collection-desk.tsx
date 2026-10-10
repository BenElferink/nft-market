"use client";

import { useMemo, useState } from "react";
import type { CollectionRecord, Listing, Offer, TxIntent, Venue } from "@aggro/types";
import { matchesVenue, SERVICE_STAKE_KEY } from "@aggro/types";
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
  collectionMediaLocked,
  collectionMediaRef,
  isDefaultCollectionTwitter,
  ownerCollectionMedia,
  xProfileUrl,
} from "@aggro/types";
import { CollectionQuotes } from "@/components/collection-quotes";
import { CollectionSettingsButton } from "@/components/collection-settings-form";
import { CopyButton } from "@/components/copy-button";
import { OfferForm } from "@/components/offer-form";
import { OfferDepthChart } from "@/components/offer-depth-chart";
import { NftMedia } from "@/components/nft-media";
import { AssetExplorer } from "@/components/catalog-desks";
import { ActivityFeed } from "@/components/activity-feed";
import { Drawer } from "@/components/drawer";
import { TxConfirmDrawer } from "@/components/tx-confirm-drawer";
import { VirtualList } from "@/components/virtual-grid";
import { XGlyph } from "@/components/brand-marks";
import { TruncatedAddress } from "@/components/truncated-address";
import { OfferRowActions } from "@/components/offer-row-actions";
import { listingAccessForSession } from "@/lib/listing-access";
import { assetOwnerAddress } from "@/lib/asset-owner";
import { offerFillPayoutAddress, sessionCanFillOffer } from "@/lib/offer-fill";
import { sessionHoldsPolicy } from "@/lib/wallet-balance";
import { ChainBadge } from "@/components/venue-badge";
import { VenueFilter } from "@/components/venue-filter";
import { FilterButton, FilterDrawer } from "@/components/filter-drawer";
import { controlsPayment, sessionIdentity } from "@/lib/cardano-address";
import { offersForCollection } from "@/lib/offers";
import { useWalletSession } from "@/components/wallet-session";
import { stakeAddressFrom } from "@/lib/cardano-address";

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

export function CollectionDesk({
  collection,
  listings,
  offers,
  events,
  latestMintImage,
}: {
  collection: CollectionRecord;
  listings: Listing[];
  offers: Offer[];
  events: ActivityEvent[];
  latestMintImage?: string;
}) {
  const session = useWalletSession();
  const identity = sessionIdentity(session);
  const royalty = policyRoyalty(collection);
  const ownAsks = useMemo(
    () =>
      listings.filter(
        (item) => item.venue === "aggro" && listingAccessForSession(item, session).isSeller,
      ),
    [listings, session],
  );
  const heldHere = useMemo(
    () =>
      [...session.heldUnits].filter(
        (unit) => unit.startsWith(collection.policyId) && unit.length > collection.policyId.length,
      ),
    [session.heldUnits, collection.policyId],
  );
  const fillListing = ownAsks[0];
  const [chosenAskId, setChosenAskId] = useState("");
  const [chosenUnit, setChosenUnit] = useState("");
  const holdsPolicyNft = sessionHoldsPolicy(session.heldUnits, collection.policyId);
  const canFillOffers = sessionCanFillOffer({
    identity,
    connectedChain: session.connectedChain,
    chain: collection.chain,
    listingSeller: fillListing?.seller,
    holdsAsset: holdsPolicyNft,
  });
  const fillPayout = offerFillPayoutAddress({
    identity,
    listingSeller: fillListing ? assetOwnerAddress(fillListing) : undefined,
    holdsAsset: holdsPolicyNft && !fillListing,
  });
  const [tab, setTab] = useState<Tab>("assets");
  const [activityOpen, setActivityOpen] = useState(false);
  const [filtersOpen, setFiltersOpen] = useState(false);
  const [assetActiveFilters, setAssetActiveFilters] = useState(0);
  const [venue, setVenue] = useState<Venue | undefined>();
  const [pending, setPending] = useState<Pending | null>(null);
  const filteredListings = useMemo(
    () => listings.filter((listing) => matchesVenue(listing.venue, venue)),
    [listings, venue],
  );
  const collectionOffers = useMemo(
    () => offersForCollection(offers, collection.policyId),
    [offers, collection.policyId],
  );
  const pendingIntent: TxIntent | null = pending
    ? pending.kind === "buy"
      ? buyIntent([pending.listing], collectionRoyalty(pending.listing, [collection]))
      : pending.action === "accept"
      ? acceptOfferIntent(pending.offer, {
          sellerAddress: fillPayout,
          royalty,
          listing: pending.listing,
          assetUnit: pending.assetUnit,
        })
      : cancelOfferIntent(pending.offer)
    : null;

  return (
    <div className="space-y-5">
      <section className="glass overflow-hidden rounded-[1.6rem]">
        <div className="relative h-28 overflow-hidden sm:h-36">
          <NftMedia
            seed={`${collection.policyId}-banner`}
            name={collection.title}
            image={collectionMediaRef(collection.banner, latestMintImage, {
              mediaOwnerSet: collectionMediaLocked(collection),
            })}
            kind="banner"
          />
        </div>
        <div className="flex flex-wrap items-start justify-between gap-3 px-4 py-4">
          <div className="flex min-w-0 items-start gap-3">
            <div className="relative -mt-10 h-14 w-14 overflow-hidden rounded-2xl border border-border bg-card shadow-lg">
              <NftMedia
                seed={collection.policyId}
                name={collection.title}
                image={collectionMediaRef(collection.logo, latestMintImage, {
                  mediaOwnerSet: collectionMediaLocked(collection),
                })}
                kind="logo"
              />
            </div>
            <div className="min-w-0">
              <div className="flex flex-wrap items-center gap-2">
                <h1 className="text-2xl font-semibold tracking-tight">
                  {collection.title}
                </h1>
                <ChainBadge chain={collection.chain} />
              </div>
              {collection.description ? (
                <p className="mt-1 max-w-xl text-sm text-muted">{collection.description}</p>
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
          <div className="flex items-center gap-2">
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
            <CollectionSettingsButton
              policyId={collection.policyId}
              chain={collection.chain}
              initial={{
                title: collection.title,
                description: collection.description,
                ownerStakeKey: collection.ownerStakeKey ?? stakeAddressFrom(collection.ownerAddress) ?? SERVICE_STAKE_KEY,
                ownerAddress: collection.ownerAddress,
                royaltyBps: collection.royaltyBps ?? 0,
                logo: ownerCollectionMedia(collection.logo),
                banner: ownerCollectionMedia(collection.banner),
                twitter: collection.socials.twitter,
                discord: collection.socials.discord,
                website: collection.socials.website,
              }}
            />
          </div>
        </div>
        <div className="px-4 pb-4">
          <CollectionQuotes collection={collection} size="header" />
        </div>
      </section>

      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="seg seg-accent">
          {(
            [
              ["assets", "Assets"],
              ["offers", "Offers"],
            ] as const
          ).map(([id, label]) => (
            <button
              key={id}
              type="button"
              role="tab"
              aria-selected={tab === id && !activityOpen}
              data-active={tab === id && !activityOpen}
              onClick={() => {
                setActivityOpen(false);
                setFiltersOpen(false);
                setTab(id);
              }}
            >
              {label}
            </button>
          ))}
          <button
            type="button"
            data-testid="collection-activity-open"
            data-active={activityOpen}
            aria-expanded={activityOpen}
            aria-haspopup="dialog"
            onClick={() => setActivityOpen((open) => !open)}
          >
            Activity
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

      {tab === "assets" ? (
        <AssetExplorer
          listings={filteredListings}
          showMigrate
          venue={venue}
          onVenueChange={setVenue}
          filtersOpen={filtersOpen}
          onFiltersOpenChange={setFiltersOpen}
          onActiveFiltersChange={setAssetActiveFilters}
          onBuy={(item) => setPending({ kind: "buy", listing: item })}
        />
      ) : null}

      {tab === "offers" ? (
        <div className="grid gap-4 lg:grid-cols-2 lg:items-stretch">
          <div className="space-y-4">
            <OfferForm policyId={collection.policyId} royalty={royalty} chain={collection.chain} />
            {ownAsks.length > 1 || heldHere.length > 1 ? (
              <label className="block text-sm">
                NFT to sell
                <select
                  className="mt-1 w-full rounded-xl border border-border bg-card px-3 py-2"
                  value={ownAsks.length > 1 ? chosenAskId : chosenUnit}
                  onChange={(event) =>
                    ownAsks.length > 1
                      ? setChosenAskId(event.target.value)
                      : setChosenUnit(event.target.value)
                  }
                >
                  <option value="">Choose an NFT</option>
                  {ownAsks.length > 1
                    ? ownAsks.map((item) => (
                        <option key={item.id} value={item.id}>
                          {item.name}
                        </option>
                      ))
                    : heldHere.map((unit) => (
                        <option key={unit} value={unit}>
                          {unit.slice(collection.policyId.length) || unit}
                        </option>
                      ))}
                </select>
              </label>
            ) : null}
            <VirtualList
              items={collectionOffers}
              getKey={(offer) => offer.id}
              estimateRowHeight={72}
              empty={<p className="text-sm text-muted">No collection offers yet.</p>}
              render={(offer) => {
                const isOfferor = controlsPayment(identity, offer.offeror);
                const aggroBid = offer.venue === "aggro";
                const canFill = aggroBid && canFillOffers && !isOfferor;
                const chosen =
                  ownAsks.length > 1
                    ? ownAsks.find((item) => item.id === chosenAskId)
                    : ownAsks.length === 1 && heldHere.length <= 1
                      ? ownAsks[0]
                      : undefined;
                const unit = heldHere.length === 1 ? heldHere[0] : chosenUnit || undefined;
                return (
                  <div
                    data-testid="offer-row"
                    className="glass mb-2 flex items-center justify-between gap-3 rounded-2xl px-4 py-3 text-sm"
                  >
                    <span className="flex min-w-0 flex-wrap items-baseline gap-2">
                      <span>{formatAda(offer.amountLovelace, offer.chain ?? collection.chain)}</span>
                      <TruncatedAddress address={offer.offeror} />
                    </span>
                    <OfferRowActions
                      venue={offer.venue}
                      chain={offer.chain ?? collection.chain}
                      onAccept={
                        canFill && (chosen || unit)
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
                        aggroBid && isOfferor
                          ? () => setPending({ kind: "offer", action: "cancel", offer })
                          : undefined
                      }
                    />
                  </div>
                );
              }}
            />
          </div>
          <OfferDepthChart
            offers={collectionOffers}
            floorLovelace={collection.floorLovelace}
            chain={collection.chain}
          />
        </div>
      ) : null}

      <TxConfirmDrawer
        open={pending !== null}
        onClose={() => setPending(null)}
        intent={pendingIntent}
        confirmLabel={pending ? confirmLabel(pending) : "Confirm"}
      />

      <Drawer
        open={activityOpen}
        onClose={() => setActivityOpen(false)}
        title="Activity"
        kicker={collection.title}
        testId="collection-activity-drawer"
        wide
        fill
      >
        <ActivityFeed events={events} fillParent showChain={false} />
      </Drawer>
    </div>
  );
}
