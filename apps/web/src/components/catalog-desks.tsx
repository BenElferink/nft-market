"use client";

import { useDeferredValue, useMemo, useState } from "react";
import type { CollectionRecord, Listing, Venue } from "@aggro/types";
import { matchesChain, matchesVenue } from "@aggro/types";
import type { ActivityEvent } from "@/lib/catalog-types";
import { CollectionCard } from "@/components/collection-card";
import { ListingCard } from "@/components/listing-card";
import { ActivityFeed } from "@/components/activity-feed";
import { ChainFilter, useChainFilter } from "@/components/chain-filter";
import { VenueFilter } from "@/components/venue-filter";
import { DeskTools, SearchField, SortDirToggle, ToolSelect } from "@/components/desk-tools";
import { Drawer } from "@/components/drawer";
import { VirtualGrid } from "@/components/virtual-grid";
import {
  ASSET_SORTS,
  COLLECTION_SORTS,
  POLICY_FILTERS,
  filterAssets,
  filterCollections,
  sortAssets,
  sortCollections,
  sortListingsByRecent,
  traitFacets,
  type AssetSort,
  type CollectionSort,
  type PolicyFilter,
  type SortDir,
} from "@/lib/catalog-sort";

export function ListingExplorer({
  listings,
  showMigrate,
  tools = true,
  height,
  columns = { min: 2, mid: 3, max: 4 },
}: {
  listings: Listing[];
  showMigrate?: boolean;
  tools?: boolean;
  height?: string;
  columns?: { min: number; mid: number; max: number };
}) {
  const [query, setQuery] = useState("");
  const [chain, setChain] = useChainFilter();
  const [venue, setVenue] = useState<Venue | undefined>();
  const deferred = useDeferredValue(query);
  const visible = useMemo(() => {
    const needle = deferred.trim().toLowerCase();
    const filtered = listings.filter((listing) => {
      if (!matchesChain(listing.chain, chain)) return false;
      if (!matchesVenue(listing.venue, venue)) return false;
      if (!needle) return true;
      return (
        listing.name.toLowerCase().includes(needle) ||
        listing.venue.toLowerCase().includes(needle) ||
        listing.collectionPolicyId.includes(needle)
      );
    });
    return sortListingsByRecent(filtered);
  }, [listings, deferred, chain, venue]);

  return (
    <div className="space-y-4">
      {tools ? (
        <DeskTools query={query} onQuery={setQuery} placeholder="Search listings">
          <ChainFilter value={chain} onChange={setChain} />
          <VenueFilter value={venue} onChange={setVenue} />
        </DeskTools>
      ) : (
        <div className="flex flex-wrap items-center gap-2">
          <ChainFilter value={chain} onChange={setChain} />
          <VenueFilter value={venue} onChange={setVenue} />
        </div>
      )}
      <VirtualGrid
        items={visible}
        getKey={(listing) => listing.id}
        estimateRowHeight={360}
        columns={columns}
        height={height}
        empty={<p className="text-sm text-muted">No listings match.</p>}
        render={(listing) => (
          <ListingCard listing={listing} showMigrate={showMigrate} showChain={!chain} />
        )}
      />
    </div>
  );
}

export function CollectionExplorer({
  collections,
  mintImages = {},
}: {
  collections: CollectionRecord[];
  mintImages?: Record<string, string>;
  tools?: boolean;
}) {
  const [query, setQuery] = useState("");
  const [sort, setSort] = useState<CollectionSort>("volume");
  const [dir, setDir] = useState<SortDir>("desc");
  const [policy, setPolicy] = useState<PolicyFilter>("all");
  const [chain, setChain] = useChainFilter();
  const deferred = useDeferredValue(query);
  const visible = useMemo(
    () =>
      sortCollections(
        filterCollections(collections, { query: deferred, policy, chain }),
        sort,
        dir,
      ),
    [collections, deferred, policy, sort, dir, chain],
  );

  return (
    <div className="space-y-4">
      <DeskTools query={query} onQuery={setQuery} placeholder="Search collections">
        <ChainFilter value={chain} onChange={setChain} />
        <ToolSelect
          label="Sort"
          value={sort}
          onChange={(value) => setSort(value as CollectionSort)}
          options={COLLECTION_SORTS}
          testId="collection-sort"
        />
        <SortDirToggle value={dir} onChange={setDir} testId="collection-sort-dir" />
        <ToolSelect
          label="Policy"
          value={policy}
          onChange={(value) => setPolicy(value as PolicyFilter)}
          options={POLICY_FILTERS}
          testId="collection-policy-filter"
        />
      </DeskTools>
      <VirtualGrid
        items={visible}
        getKey={(collection) => collection.policyId}
        estimateRowHeight={280}
        columns={{ min: 2, mid: 3, max: 4 }}
        empty={<p className="text-sm text-muted">No collections match.</p>}
        render={(collection) => (
          <CollectionCard
            collection={collection}
            latestMintImage={mintImages[collection.policyId]}
            showChain={!chain}
          />
        )}
      />
    </div>
  );
}

export function AssetExplorer({
  listings,
  showMigrate,
  onBuy,
}: {
  listings: Listing[];
  showMigrate?: boolean;
  onBuy?: (listing: Listing) => void;
}) {
  const [query, setQuery] = useState("");
  const [sort, setSort] = useState<AssetSort>("price");
  const [dir, setDir] = useState<SortDir>("asc");
  const [traits, setTraits] = useState<Record<string, string>>({});
  const [filtersOpen, setFiltersOpen] = useState(false);
  const [facetQuery, setFacetQuery] = useState("");
  const deferred = useDeferredValue(query);
  const facets = useMemo(() => traitFacets(listings), [listings]);
  const visible = useMemo(
    () => sortAssets(filterAssets(listings, { query: deferred, traits }), sort, dir),
    [listings, deferred, traits, sort, dir],
  );
  const activeFilters = Object.values(traits).filter(Boolean).length;
  const shownFacets = useMemo(() => {
    const needle = facetQuery.trim().toLowerCase();
    if (!needle) return facets;
    return facets.filter(
      (facet) =>
        facet.trait.toLowerCase().includes(needle) ||
        facet.values.some((value) => value.toLowerCase().includes(needle)),
    );
  }, [facets, facetQuery]);

  function setTrait(trait: string, value: string) {
    setTraits((current) => {
      const next = { ...current };
      if (!value) delete next[trait];
      else next[trait] = value;
      return next;
    });
  }

  return (
    <div className="space-y-4">
      <DeskTools query={query} onQuery={setQuery} placeholder="Search assets">
        <ToolSelect
          label="Sort"
          value={sort}
          onChange={(value) => setSort(value as AssetSort)}
          options={ASSET_SORTS}
          testId="asset-sort"
        />
        <SortDirToggle value={dir} onChange={setDir} testId="asset-sort-dir" />
        {facets.length > 0 ? (
          <button
            type="button"
            className="btn-ghost px-3 py-1.5 text-sm"
            data-testid="asset-filters-open"
            aria-haspopup="dialog"
            onClick={() => setFiltersOpen(true)}
          >
            Filters{activeFilters ? ` · ${activeFilters}` : ""}
          </button>
        ) : null}
      </DeskTools>
      <Drawer
        open={filtersOpen}
        onClose={() => setFiltersOpen(false)}
        title="Filters"
        kicker="Attributes"
        testId="asset-filters-drawer"
        footer={
          <div className="flex gap-2">
            <button
              type="button"
              className="btn-ghost flex-1 px-4 py-2.5 text-sm"
              disabled={activeFilters === 0}
              onClick={() => setTraits({})}
            >
              Clear
            </button>
            <button
              type="button"
              className="btn-primary flex-1 px-4 py-2.5 text-sm"
              onClick={() => setFiltersOpen(false)}
            >
              Done
            </button>
          </div>
        }
      >
        <div className="space-y-4">
          {facets.length > 5 ? (
            <SearchField value={facetQuery} onChange={setFacetQuery} placeholder="Search attributes" />
          ) : null}
          {shownFacets.length === 0 ? (
            <p className="text-sm text-muted">No attributes match.</p>
          ) : (
            shownFacets.map((facet) => (
              <ToolSelect
                key={facet.trait}
                label={facet.trait}
                stacked
                value={traits[facet.trait] ?? ""}
                onChange={(value) => setTrait(facet.trait, value)}
                options={[{ value: "", label: "All" }, ...facet.values.map((value) => ({ value, label: value }))]}
                testId={`asset-trait-${facet.trait}`}
              />
            ))
          )}
        </div>
      </Drawer>
      <VirtualGrid
        items={visible}
        getKey={(listing) => listing.id}
        estimateRowHeight={360}
        columns={{ min: 2, mid: 3, max: 4 }}
        empty={<p className="text-sm text-muted">No assets match.</p>}
        render={(listing) => (
          <ListingCard listing={listing} showMigrate={showMigrate} showChain={false} onBuy={onBuy} />
        )}
      />
    </div>
  );
}

export function ActivityExplorer({
  events,
}: {
  events: ActivityEvent[];
}) {
  const [query, setQuery] = useState("");
  const deferred = useDeferredValue(query);
  const visible = useMemo(() => {
    const needle = deferred.trim().toLowerCase();
    if (!needle) return events;
    return events.filter((event) => event.label.toLowerCase().includes(needle) || event.kind.includes(needle));
  }, [events, deferred]);

  return (
    <div className="flex min-h-0 flex-col gap-4">
      <DeskTools query={query} onQuery={setQuery} placeholder="Search activity" />
      <ActivityFeed events={visible} fill />
    </div>
  );
}
