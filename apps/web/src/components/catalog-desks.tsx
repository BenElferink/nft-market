"use client";

import { useCallback, useDeferredValue, useEffect, useMemo, useRef, useState } from "react";
import type { ChainId, CollectionRecord, Listing, Venue } from "@aggro/types";
import type { LatestMint } from "@/lib/catalog-types";
import { CollectionCard } from "@/components/collection-card";
import { ListingCard } from "@/components/listing-card";
import { ChainFilter, ChainFilterScope, useChainFilter } from "@/components/chain-filter";
import { useWalletSession } from "@/components/wallet-session";
import { VenueFilter } from "@/components/venue-filter";
import { DeskTools, SearchField, SortDirToggle, ToolSelect } from "@/components/desk-tools";
import { FilterButton, FilterDrawer, FilterDrawerSection } from "@/components/filter-drawer";
import { publicAPI } from "@/lib/public-api";
import { useDeskFeed } from "@/lib/use-desk-feed";
import { useFeedTopOnChange } from "@/lib/use-feed-top";
import { replaceURLParams, useURLSearch } from "@/lib/feed-url-filters";
import { COLLECTION_QUERY_MAX, parseCollectionListFilters } from "@/lib/collection-list-filters";
import { feedRestoreKey } from "@/lib/scroll-restore";
import { WindowFeed } from "@/components/window-feed";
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
  traitFacets,
  type AssetSort,
} from "@/lib/catalog-sort";

const collectionKey = (collection: CollectionRecord) => collection.policyId;
const withoutReceiptPolicies = (items: CollectionRecord[]) => items.filter(item => !isAggroFeeReceiptPolicy(item.policyId));

export function CollectionExplorer({
  collections,
  mintImages = {},
  title = "All collections",
  description = "",
  hasMore,
}: {
  collections: CollectionRecord[];
  mintImages?: Record<string, LatestMint>;
  title?: string;
  description?: string;
  hasMore?: boolean;
}) {
  // Filters live in the address bar (replaced, never pushed) so a reload or a shared link keeps them.
  const { query, policy, sort, dir, chain: urlChain } = parseCollectionListFilters(useURLSearch());
  // The field keeps its own text; the address follows after a pause, so typing never waits on history writes.
  const [text, setText] = useState(query);
  const written = useRef(query);
  useEffect(() => {
    if (query !== written.current) { written.current = query; setText(query); }
  }, [query]);
  useEffect(() => {
    if (text === written.current) return;
    const timer = setTimeout(() => { written.current = text; replaceURLParams({ q: text || undefined }); }, 300);
    return () => clearTimeout(timer);
  }, [text]);
  const [walletChain, pickChain] = useChainFilter();
  const session = useWalletSession();
  // Only a choice that differs from what the page would show anyway (all chains, or the wallet's) is written down.
  const followedChain = session.isConnected ? session.connectedChain ?? undefined : undefined;
  const chain: ChainId | undefined = urlChain === "all" ? undefined : urlChain ?? walletChain;
  const chainParam = useCallback((next?: ChainId) => next === followedChain ? undefined : next ?? "all", [followedChain]);
  const setChain = useCallback((next?: ChainId) => {
    pickChain(next);
    replaceURLParams({ chain: chainParam(next) });
  }, [pickChain, chainParam]);
  const [filtersOpen, setFiltersOpen] = useState(false);
  const deferred = useDeferredValue(query);
  const activeFilters = [chain !== undefined, policy !== "all", sort !== "volume", dir !== "desc"].filter(
    Boolean,
  ).length;
  const queryKey = JSON.stringify({ q: deferred.trim(), policy, sort, dir, chain });
  const fetchPage = useCallback(async (offset: number, limit: number, signal: AbortSignal) => {
    const query = JSON.parse(queryKey);
    if (query.chain && query.chain !== "cardano") return { items: [], hasMore: false };
    const rows = await publicAPI.collections({ query: { ...query, chain: undefined, limit: limit + 1, offset }, signal });
    return { items: rows.slice(0, limit), hasMore: rows.length > limit };
  }, [queryKey]);
  const localCollections = useMemo(
    () => hasMore !== undefined ? [] : sortCollections(filterCollections(collections, { query: deferred, policy, chain }), sort, dir),
    [hasMore, collections, deferred, policy, sort, dir, chain],
  );
  const feed = useDeskFeed({
    infinite: hasMore !== undefined, queryKey,
    seedKey: JSON.stringify({ q: "", policy: "all", sort: "volume", dir: "desc", chain: undefined }),
    seed: collections, seedHasMore: hasMore ?? false, local: localCollections,
    fetchPage, select: withoutReceiptPolicies, getKey: collectionKey, label: "Results", estimatedItemHeight: 280,
  });
  const feedTop = useFeedTopOnChange(queryKey);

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
      <DeskTools query={text} onQuery={setText} placeholder="Search collections" maxLength={COLLECTION_QUERY_MAX} />
      <FilterDrawer
        open={filtersOpen}
        onClose={() => setFiltersOpen(false)}
        testId="collection-filters-drawer"
        clearDisabled={activeFilters === 0}
        onClear={() => {
          pickChain(undefined);
          replaceURLParams({ chain: chainParam(undefined), sort: undefined, dir: undefined, policy: undefined });
        }}
      >
        <ChainFilter value={chain} onChange={setChain} stacked />
        <ToolSelect
          label="Policy"
          value={policy}
          onChange={(value) => replaceURLParams({ policy: value === "all" ? undefined : value })}
          options={POLICY_FILTERS}
          testId="collection-policy-filter"
          stacked
        />
        <FilterDrawerSection>
          <ToolSelect
            label="Sort"
            value={sort}
            onChange={(value) => replaceURLParams({ sort: value === "volume" ? undefined : value })}
            options={COLLECTION_SORTS}
            testId="collection-sort"
            stacked
          />
          <SortDirToggle value={dir} onChange={(value) => replaceURLParams({ dir: value === "desc" ? undefined : value })} testId="collection-sort-dir" stacked />
        </FilterDrawerSection>
      </FilterDrawer>
      <div ref={feedTop} className="scroll-mt-20">
        <WindowFeed
          feed={feed}
          label="Collections"
          noun="collections"
          restoreKey={feedRestoreKey("/collections", { q: deferred.trim(), policy, sort, dir, chain })}
          testId="collection-feed"
          loadMoreTestId="collection-load-more"
          estimateRowHeight={280}
          renderItem={(collection) => (
            <CollectionCard
              collection={collection}
              latestMintImage={mintImages[collection.policyId]?.image}
              latestMintUnit={mintImages[collection.policyId]?.unit}
              showChain={!chain}
            />
          )}
          empty={<p className="text-sm text-muted">No collections match.</p>}
        />
      </div>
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
  infinite?: { policy: string; hasMore: boolean; nextCursor: string | null; facets: { trait: string; values: string[] }[] };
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
  // The desk pages assets by an opaque keyset cursor (#267), so a deep page costs what the first does.
  // A desk API without cursors pages by offset: the offset then travels as a numeric cursor, and a
  // numeric cursor (also one restored from such a page) is sent as the offset.
  const fetchCursorPage = useCallback(async (cursor: string | undefined, limit: number, signal: AbortSignal) => {
    const { policy, traits, ...query } = JSON.parse(queryKey);
    const offset = cursor === undefined ? 0 : /^\d+$/.test(cursor) ? Number(cursor) : undefined;
    const page = await publicAPI.collectionDesk({ path: { chain: "cardano", policy }, query: {
      ...query, view: "assets", limit, ...(offset === undefined ? { cursor } : offset > 0 ? { offset } : {}),
      traits: JSON.stringify(Object.entries(traits).filter(([, value]) => value).map(([trait, value]) => ({ trait, value }))),
    }, signal });
    const more = (page.hasMoreAssets ?? false) && page.listings.length > 0;
    const fallback = offset === undefined ? null : String(offset + page.listings.length);
    return { items: page.listings, nextCursor: more ? page.nextAssetCursor ?? fallback : null };
  }, [queryKey]);
  const localListings = useMemo(
    () => infinite ? [] : sortAssets(filterAssets(listings, { query: deferred, traits }), sort, dir),
    [infinite, listings, deferred, traits, sort, dir],
  );
  const feed = useDeskFeed({
    infinite: infinite !== undefined, queryKey,
    seedKey: JSON.stringify({ policy: infinite?.policy, q: "", sort: "price", dir: "asc", venue: undefined, traits: {} }),
    seed: listings, seedHasMore: infinite?.hasMore ?? false, seedNextCursor: infinite?.nextCursor, local: localListings,
    fetchCursorPage, select: withoutReceipts, getKey: listingKey, label: "Results", estimatedItemHeight: 360,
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
