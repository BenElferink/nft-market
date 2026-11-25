"use client";

import { Button } from "@/components/ui/button";
import Link from "next/link";
import { Heart, Wallet, RefreshCw } from "lucide-react";
import { EmptyState } from "@/components/ui/empty-state";
import { publicAPI } from "@/lib/public-api";
import { useEffect, useState } from "react";
import type { CollectionRecord, Listing, TxIntent } from "@aggro/types";
import { resolveChain } from "@aggro/types";
import { buyIntent, collectionRoyalty } from "@aggro/tx";
import { ListingCard } from "@/components/listing-card";
import { WindowFeed } from "@/components/window-feed";
import { latestByKey, useDeskFeed } from "@/lib/use-desk-feed";
import { feedRestoreKey } from "@/lib/scroll-restore";
import { PageIntro } from "@/components/page-intro";
import { PageShell } from "@/components/page-shell";
import { TxConfirmDrawer } from "@/components/tx-confirm-drawer";
import { useWalletSession } from "@/components/wallet-session";
import { useFavorites, type FavoriteAsset } from "@/lib/favorites";

type FavoritesResponse = {
  listings?: Listing[];
  collections?: CollectionRecord[];
};

const cardKey = (listing: Listing) => `${listing.chain ?? "cardano"}:${listing.asset.unit}`;

function listingFor(ref: FavoriteAsset, listings: Listing[]): Listing | undefined {
  const chain = resolveChain(ref.chain);
  const unit = ref.unit.toLowerCase();
  return listings.find(
    (listing) => resolveChain(listing.chain) === chain && listing.asset.unit.toLowerCase() === unit,
  );
}

export function FavoritesDesk() {
  const session = useWalletSession();
  const { items } = useFavorites();
  const [loadedKey, setLoadedKey] = useState<string | null>(null);
  const [payload, setPayload] = useState<FavoritesResponse | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [retry, setRetry] = useState(0);
  const [pending, setPending] = useState<Listing | null>(null);
  const requestKey = items.map((item) => `${item.chain}:${item.unit}`).join("|");

  useEffect(() => {
    if (!session.isConnected || !items.length) return;
    let cancelled = false;
    void publicAPI.assetBatch({ body: { assets: items.map(item => ({chain:item.chain, unit:item.unit})) } })
      .then((body) => {
        if (cancelled) return;
        setPayload(body);
        setError(null);
        setLoadedKey(requestKey);
      })
      .catch(() => {
        if (cancelled) return;
        setPayload(null);
        setError("Couldn't load favorites.");
        setLoadedKey(requestKey);
      });
    return () => {
      cancelled = true;
    };
  }, [session.isConnected, items, requestKey, retry]);

  const ready = session.isConnected && items.length > 0 && loadedKey === requestKey;
  const listings = ready ? (payload?.listings ?? []) : null;
  const collections = ready ? (payload?.collections ?? []) : [];
  const cards = listings
    ? items.flatMap((item) => {
        const listing = listingFor(item, listings);
        return listing ? [listing] : [];
      })
    : [];
  // The saved favorites are resolved in one batch: a single local page, in the order they were saved.
  const feed = useDeskFeed({
    infinite: false, queryKey: "favorites", seedKey: "", seed: [], seedHasMore: false,
    local: cards, localSignature: cards.map(cardKey).join("|"), getKey: cardKey, label: "Favorites", estimatedItemHeight: 428,
  });
  const current = latestByKey(cards, cardKey);
  let intent: TxIntent | null = null;
  if (pending) {
    const royalty = collectionRoyalty(pending, collections);
    intent = buyIntent([pending], royalty.bps, royalty.address);
  }

  return (
    <PageShell data-testid="favorites-desk">
      <PageIntro title="Favorites" />
      {!session.isConnected ? (
        <EmptyState icon={<Wallet className="h-5 w-5" />} title="Connect to view favorites" action={
          <Button variant="primary" type="button" className="px-4 py-2 text-sm" onClick={() => session.openConnect()}>Connect</Button>
        }>
          Connect your wallet to open its saved favorites.
        </EmptyState>
      ) : ready && error ? (
        <div role="alert">
          <EmptyState icon={<Heart className="h-5 w-5" />} title="Favorites are unavailable" action={
            <Button type="button" className="inline-flex items-center gap-2 px-4 py-2 text-sm" onClick={() => { setError(null); setLoadedKey(null); setRetry(value => value + 1); }}>
              <RefreshCw aria-hidden="true" className="h-4 w-4" />Try again
            </Button>
          }>{error}</EmptyState>
        </div>
      ) : cards.length === 0 ? (
        items.length > 0 && listings == null ? <p role="status" className="text-sm text-muted">Loading favorites…</p> :
        <EmptyState icon={<Heart className="h-5 w-5" />} title={items.length === 0 ? "No favorites yet" : "No available favorites"} action={
          <Link href="/collections" className="btn-ghost px-4 py-2 text-sm">Explore collections</Link>
        }>{items.length === 0 ? "No favorites yet. Open an asset and tap the heart." : "Saved favorites could not be resolved. Try again shortly."}</EmptyState>
      ) : <>
        {ready && cards.length < items.length ? <p role="status" className="text-sm text-muted">Some saved favorites could not be resolved. Try again shortly.</p> : null}
        <WindowFeed
          feed={feed}
          label="Favorites"
          noun="favorites"
          restoreKey={feedRestoreKey("/favorites", {})}
          testId="favorites-grid"
          loadMoreTestId="favorites-load-more"
          renderItem={(row) => { const listing = current(row); return <ListingCard listing={listing} collectionTitle={collections.find(entry => entry.policyId === listing.collectionPolicyId && resolveChain(entry.chain) === resolveChain(listing.chain))?.title} onBuy={setPending} />; }}
        />
      </>}
      <TxConfirmDrawer
        open={pending !== null}
        onClose={() => setPending(null)}
        intent={intent}
        confirmLabel="Confirm buy"
      />
    </PageShell>
  );
}
