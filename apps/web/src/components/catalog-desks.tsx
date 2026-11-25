"use client";

import { useCallback, useDeferredValue, useEffect, useMemo, useRef, useState } from "react";
import type { CollectionRecord, Listing, Venue } from "@aggro/types";
import { matchesChain, matchesVenue } from "@aggro/types";
import type { ActivityEvent } from "@/lib/catalog-types";
import { CollectionCard } from "@/components/collection-card";
import { ListingCard } from "@/components/listing-card";
import { ActivityFeed } from "@/components/activity-feed";
import { ChainFilter, ChainFilterScope, useChainFilter } from "@/components/chain-filter";
import { useFeedChainFilter, useFeedRangeClear } from "@/components/home-feed-filters";
import { VenueFilter } from "@/components/venue-filter";
import { DeskTools, SearchField, SortDirToggle, ToolSelect } from "@/components/desk-tools";
import { FilterButton, FilterDrawer, FilterDrawerSection } from "@/components/filter-drawer";
import { VirtualGrid } from "@/components/virtual-grid";
import { publicAPI } from "@/lib/public-api";
import { useInfiniteResults } from "@/lib/use-infinite-results";
import { useDeskFeed } from "@/lib/use-desk-feed";
import { feedRestoreKey } from "@/lib/scroll-restore";
import { WindowFeed } from "@/components/window-feed";
import { InfiniteResultsStatus } from "@/components/infinite-results-status";
import { isAggroFeeReceiptPolicy, isAggroFeeReceiptUnit } from "@/lib/fee-receipts";
import { collectionTraitsError, defaultCollectionFilters, type CollectionDiscovery, type CollectionFilters } from "@/lib/collection-discovery";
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
  title,
}: {
  listings: Listing[];
  showMigrate?: boolean;
  tools?: boolean;
  height?: string;
  columns?: { min: number; mid: number; max: number };
  title?: string;
}) {
  const [query, setQuery] = useState("");
  const [chain, setChain] = useFeedChainFilter();
  const [venue, setVenue] = useState<Venue | undefined>();
  const clearShared = useFeedRangeClear();
  const [filtersOpen, setFiltersOpen] = useState(false);
  const deferred = useDeferredValue(query);
  const activeFilters = [chain !== undefined, venue !== undefined].filter(Boolean).length;
  const visible = useMemo(() => {
    const needle = deferred.trim().toLowerCase();
    const filtered = listings.filter((listing) => {
      if (isAggroFeeReceiptUnit(listing.asset.unit)) return false;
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

  const filterDrawer = (
    <FilterDrawer
      open={filtersOpen}
      onClose={() => setFiltersOpen(false)}
      testId="listing-filters-drawer"
      clearDisabled={activeFilters === 0}
      onClear={() => {
        clearShared();
        setVenue(undefined);
      }}
    >
      <ChainFilter value={chain} onChange={setChain} stacked />
      <VenueFilter value={venue} onChange={setVenue} stacked className="w-full" />
    </FilterDrawer>
  );

  return (
    <ChainFilterScope chain={chain} setChain={setChain}>
      <div className="space-y-4">
        {tools ? (
          <DeskTools
            query={query}
            onQuery={setQuery}
            placeholder="Search listings"
            actions={
              <FilterButton
                onClick={() => setFiltersOpen(true)}
                activeCount={activeFilters}
                testId="listing-filters-open"
              />
            }
          />
        ) : (
          <div className="flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
            {title ? (
              <h2 className="text-xl font-semibold tracking-tight">{title}</h2>
            ) : (
              <div />
            )}
            <FilterButton
              onClick={() => setFiltersOpen(true)}
              activeCount={activeFilters}
              testId="listing-filters-open"
            />
          </div>
        )}
        {filterDrawer}
        <VirtualGrid
          items={visible}
          getKey={(listing) => listing.projectionId ?? listing.id}
          estimateRowHeight={360}
          columns={columns}
          height={height}
          empty={<p className="text-sm text-muted">No listings match.</p>}
          render={(listing) => (
            <ListingCard listing={listing} showMigrate={showMigrate} />
          )}
        />
      </div>
    </ChainFilterScope>
  );
}

export function CollectionExplorer({
  collections,
  mintImages = {},
  title = "All collections",
  description = "",
  hasMore,
}: {
  collections: CollectionRecord[];
  mintImages?: Record<string, string>;
  title?: string;
  description?: string;
  hasMore?: boolean;
}) {
  const [query, setQuery] = useState("");
  const [sort, setSort] = useState<CollectionSort>("volume");
  const [dir, setDir] = useState<SortDir>("desc");
  const [policy, setPolicy] = useState<PolicyFilter>("all");
  const [chain, setChain] = useChainFilter();
  const [filtersOpen, setFiltersOpen] = useState(false);
  const deferred = useDeferredValue(query);
  const activeFilters = [chain !== undefined, policy !== "all", sort !== "volume", dir !== "desc"].filter(
    Boolean,
  ).length;
  const queryKey = JSON.stringify({ q: deferred.trim(), policy, sort, dir, chain });
  const loadPage = useCallback(async (offset: number, signal: AbortSignal) => {
    const query = JSON.parse(queryKey);
    if (query.chain && query.chain !== "cardano") return { items: [], hasMore: false };
    const rows = await publicAPI.collections({ query: { ...query, chain: undefined, limit: 101, offset }, signal });
    return { items: rows.slice(0, 100), hasMore: rows.length > 100 };
  }, [queryKey]);
  const results = useInfiniteResults({ enabled: hasMore !== undefined, queryKey,
    initialKey: JSON.stringify({ q: "", policy: "all", sort: "volume", dir: "desc", chain: undefined }),
    initialItems: collections, initialHasMore: hasMore ?? false, pageSize: 100, loadPage,
    getKey: (collection: CollectionRecord) => collection.policyId });
  const visible = useMemo(
    () =>
      hasMore !== undefined ? results.items.filter(item => !isAggroFeeReceiptPolicy(item.policyId)) : sortCollections(
        filterCollections(results.items, { query: deferred, policy, chain }),
        sort,
        dir,
      ),
    [hasMore, results.items, deferred, policy, sort, dir, chain],
  );

  return (
    <ChainFilterScope chain={chain} setChain={setChain}>
      <section data-testid="all-collections" className="space-y-4">
      <div className="flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
        <div className="min-w-0">
          <h2 className="text-xl font-semibold tracking-tight">{title}</h2>
          <p className="mt-1 max-w-lg text-sm text-muted">{description}</p>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <FilterButton
            onClick={() => setFiltersOpen(true)}
            activeCount={activeFilters}
            testId="collection-filters-open"
          />
        </div>
      </div>
      <DeskTools query={query} onQuery={setQuery} placeholder="Search collections" maxLength={200} />
      <FilterDrawer
        open={filtersOpen}
        onClose={() => setFiltersOpen(false)}
        testId="collection-filters-drawer"
        clearDisabled={activeFilters === 0}
        onClear={() => {
          setChain(undefined);
          setSort("volume");
          setDir("desc");
          setPolicy("all");
        }}
      >
        <ChainFilter value={chain} onChange={setChain} stacked />
        <ToolSelect
          label="Policy"
          value={policy}
          onChange={(value) => setPolicy(value as PolicyFilter)}
          options={POLICY_FILTERS}
          testId="collection-policy-filter"
          stacked
        />
        <FilterDrawerSection>
          <ToolSelect
            label="Sort"
            value={sort}
            onChange={(value) => setSort(value as CollectionSort)}
            options={COLLECTION_SORTS}
            testId="collection-sort"
            stacked
          />
          <SortDirToggle value={dir} onChange={setDir} testId="collection-sort-dir" stacked />
        </FilterDrawerSection>
      </FilterDrawer>
      <div aria-busy={results.loading}>
      <VirtualGrid
        key={queryKey}
        items={visible}
        getKey={(collection) => collection.policyId}
        estimateRowHeight={280}
        columns={{ min: 2, mid: 3, max: 4 }}
        onEndReached={results.loadMore}
        empty={!results.loading && !results.error ? <p className="text-sm text-muted">No collections match.</p> : null}
        render={(collection) => (
          <CollectionCard
            collection={collection}
            latestMintImage={mintImages[collection.policyId]}
            showChain={!chain}
          />
        )}
      />
      </div>
      <InfiniteResultsStatus loading={results.loading} error={results.error} retry={results.retry} />
      </section>
    </ChainFilterScope>
  );
}

const listingKey = (listing: Listing) => listing.projectionId ?? listing.id;
const withoutReceipts = (items: Listing[]) => items.filter(item => !isAggroFeeReceiptUnit(item.asset.unit));

export function AssetExplorer({
  listings,
  collectionTitle,
  showMigrate,
  onBuy,
  venue,
  onVenueChange,
  filtersOpen: filtersOpenProp,
  onFiltersOpenChange,
  onActiveFiltersChange,
  filterButtonTestId = "asset-filters-open",
  infinite,
  discovery,
}: {
  listings: Listing[];
  collectionTitle?: string;
  showMigrate?: boolean;
  onBuy?: (listing: Listing) => void;
  venue?: Venue;
  onVenueChange?: (venue: Venue | undefined) => void;
  filtersOpen?: boolean;
  onFiltersOpenChange?: (open: boolean) => void;
  onActiveFiltersChange?: (count: number) => void;
  filterButtonTestId?: string;
  infinite?: { policy: string; hasMore: boolean; facets: { trait: string; values: string[] }[] };
  discovery?: CollectionDiscovery;
}) {
  const [localFilters, setLocalFilters] = useState(defaultCollectionFilters);
  const { query, sort, dir, traits } = discovery?.filters ?? localFilters;
  function updateFilters(patch: Partial<CollectionFilters>) {
    if (discovery) discovery.onChange({ ...discovery.filters, ...patch });
    else setLocalFilters((current) => ({ ...current, ...patch }));
  }
  const [filtersOpenLocal, setFiltersOpenLocal] = useState(false);
  const [facetQuery, setFacetQuery] = useState("");
  const [traitError, setTraitError] = useState("");
  const filtersOpen = filtersOpenProp ?? filtersOpenLocal;
  const setFiltersOpen = onFiltersOpenChange ?? setFiltersOpenLocal;
  const showVenueFilter = onVenueChange !== undefined;
  const externalFilterControl = onFiltersOpenChange !== undefined;
  const deferred = useDeferredValue(query);
  const facets = useMemo(() => infinite?.facets ?? traitFacets(listings), [infinite?.facets, listings]);
  const queryKey = JSON.stringify({ policy: infinite?.policy, q: deferred.trim(), sort, dir, venue, traits });
  const fetchPage = useCallback(async (offset: number, limit: number, signal: AbortSignal) => {
    const { policy, traits, ...query } = JSON.parse(queryKey);
    const page = await publicAPI.collectionDesk({ path: { chain: "cardano", policy }, query: {
      ...query, view: "assets", limit, offset,
      traits: JSON.stringify(Object.entries(traits).filter(([, value]) => value).map(([trait, value]) => ({ trait, value }))),
    }, signal });
    return { items: page.listings, hasMore: page.hasMoreAssets ?? false };
  }, [queryKey]);
  const localListings = useMemo(
    () => infinite ? [] : sortAssets(filterAssets(listings, { query: deferred, traits }), sort, dir),
    [infinite, listings, deferred, traits, sort, dir],
  );
  const feed = useDeskFeed({
    infinite: infinite !== undefined, queryKey,
    seedKey: JSON.stringify({ policy: infinite?.policy, q: "", sort: "price", dir: "asc", venue: undefined, traits: {} }),
    seed: listings, seedHasMore: infinite?.hasMore ?? false, local: localListings,
    fetchPage, select: withoutReceipts, getKey: listingKey, label: "Results", estimatedItemHeight: 360,
  });
  // A changed filter starts a new list: bring its top back into view rather than leave the page mid-list.
  const feedTop = useRef<HTMLDivElement>(null);
  const shownKey = useRef(queryKey);
  useEffect(() => {
    if (shownKey.current === queryKey) return;
    shownKey.current = queryKey;
    const node = feedTop.current;
    if (node && node.getBoundingClientRect().top < 0) node.scrollIntoView({ block: "start" });
  }, [queryKey]);
  const traitCount = Object.values(traits).filter(Boolean).length;
  const activeFilters = [
    discovery && query.trim() !== "",
    sort !== "price",
    dir !== "asc",
    traitCount > 0,
    showVenueFilter && venue !== undefined,
  ].filter(Boolean).length;
  const hasFiltersAboveSort = showVenueFilter || facets.length > 0;
  const missingTraits = Object.entries(traits).some(([trait, value]) =>
    !facets.some((facet) => facet.trait === trait && facet.values.includes(value)),
  );

  useEffect(() => {
    onActiveFiltersChange?.(activeFilters);
  }, [activeFilters, onActiveFiltersChange]);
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
    const next = { ...traits, [trait]: value };
    if (!value) delete next[trait];
    // Older/shared URLs may exceed the new-save budget. Always allow removal.
    const error = discovery && value ? collectionTraitsError(next) : undefined;
    if (error) {
      setTraitError(error);
      return;
    }
    setTraitError("");
    updateFilters({ traits: next });
  }

  function clearFilters() {
    if (discovery) discovery.onChange(defaultCollectionFilters());
    else {
      setLocalFilters((current) => ({ ...defaultCollectionFilters(), query: current.query }));
      if (showVenueFilter) onVenueChange(undefined);
    }
    setFacetQuery("");
    setTraitError("");
  }

  return (
    <div className="space-y-4">
      <DeskTools
        query={query}
        onQuery={(query) => updateFilters({ query })}
        placeholder="Search assets"
        maxLength={200}
        actions={
          externalFilterControl ? undefined : (
            <FilterButton
              onClick={() => setFiltersOpen(true)}
              activeCount={activeFilters}
              testId={filterButtonTestId}
            />
          )
        }
      />
      {discovery && missingTraits ? (
        <p role="status" className="text-sm text-muted">Some restored attributes are unavailable. Clear filters to start again.</p>
      ) : null}
      <FilterDrawer
        open={filtersOpen}
        onClose={() => setFiltersOpen(false)}
        title="Filters"
        testId="asset-filters-drawer"
        clearDisabled={activeFilters === 0}
        onClear={clearFilters}
      >
        {traitError ? <p role="status" className="text-sm text-muted">{traitError}</p> : null}
        {showVenueFilter ? (
          <VenueFilter value={venue} onChange={onVenueChange} stacked className="w-full" />
        ) : null}
        {facets.length > 0 ? (
          <>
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
                  value={Object.hasOwn(traits, facet.trait) ? traits[facet.trait] : ""}
                  onChange={(value) => setTrait(facet.trait, value)}
                  options={[{ value: "", label: "All" }, ...facet.values.map((value) => ({ value, label: value }))]}
                  testId={`asset-trait-${facet.trait}`}
                />
              ))
            )}
          </>
        ) : null}
        <FilterDrawerSection divided={hasFiltersAboveSort}>
          <ToolSelect
            label="Sort"
            value={sort}
            onChange={(value) => updateFilters({ sort: value as AssetSort })}
            options={ASSET_SORTS}
            testId="asset-sort"
            stacked
          />
          <SortDirToggle value={dir} onChange={(dir) => updateFilters({ dir })} testId="asset-sort-dir" stacked />
        </FilterDrawerSection>
      </FilterDrawer>
      <div ref={feedTop} className="scroll-mt-20">
        <WindowFeed
          feed={feed}
          label="Assets"
          noun="assets"
          restoreKey={feedRestoreKey(`/collections/${infinite?.policy ?? "local"}/assets`, { q: deferred.trim(), sort, dir, venue, traits: traitCount > 0 ? JSON.stringify(traits) : undefined })}
          testId="asset-feed"
          loadMoreTestId="asset-load-more"
          estimateRowHeight={360}
          renderItem={(listing) => (
            <ListingCard listing={listing} collectionTitle={collectionTitle} showMigrate={showMigrate} onBuy={onBuy} />
          )}
          empty={<p className="text-sm text-muted">No assets match.</p>}
        />
      </div>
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
