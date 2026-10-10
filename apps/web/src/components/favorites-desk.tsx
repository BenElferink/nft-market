"use client";

import { useEffect, useState } from "react";
import type { CollectionRecord, Listing, TxIntent } from "@aggro/types";
import { resolveChain } from "@aggro/types";
import { adapters } from "@aggro/adapters";
import { collectionRoyalty } from "@aggro/tx";
import { ListingCard } from "@/components/listing-card";
import { PageIntro } from "@/components/page-intro";
import { TxConfirmDrawer } from "@/components/tx-confirm-drawer";
import { useWalletSession } from "@/components/wallet-session";
import { useFavorites, type FavoriteAsset } from "@/lib/favorites";

type FavoritesResponse = {
  listings?: Listing[];
  collections?: CollectionRecord[];
};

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
  const [pending, setPending] = useState<Listing | null>(null);
  const requestKey = items.map((item) => `${item.chain}:${item.unit}`).join("|");

  useEffect(() => {
    if (!session.isConnected || !items.length) return;
    let cancelled = false;
    void fetch("/api/favorites", {
      method: "POST",
      headers: { "content-type": "application/json" },
      body: JSON.stringify({
        assets: items.map((item) => ({ chain: item.chain, unit: item.unit })),
      }),
    })
      .then(async (res) => {
        if (!res.ok) throw new Error("favorites");
        return (await res.json()) as FavoritesResponse;
      })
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
  }, [session.isConnected, items, requestKey]);

  const ready = session.isConnected && items.length > 0 && loadedKey === requestKey;
  const listings = ready ? (payload?.listings ?? []) : null;
  const collections = ready ? (payload?.collections ?? []) : [];
  const cards = listings
    ? items.flatMap((item) => {
        const listing = listingFor(item, listings);
        return listing ? [listing] : [];
      })
    : [];
  let intent: TxIntent | null = null;
  if (pending) {
    const royalty = collectionRoyalty(pending, collections);
    intent = adapters[pending.venue].buildBuy(pending, royalty.bps, royalty.address);
  }

  return (
    <div className="space-y-5" data-testid="favorites-desk">
      <PageIntro kicker="Wallet" title="Favorites">
        Assets this wallet has marked with a heart.
      </PageIntro>
      {session.isConnected ? null : (
        <button type="button" className="btn-primary px-4 py-2 text-sm" onClick={() => session.openConnect()}>
          Connect
        </button>
      )}
      {session.isConnected && error ? <p className="text-sm text-danger">{error}</p> : null}
      {session.isConnected && !error ? (
        cards.length === 0 ? (
          <p className="text-sm text-muted">
            {items.length === 0
              ? "No favorites yet. Open an asset and tap the heart."
              : listings == null
                ? "Loading favorites…"
                : "No favorites yet. Open an asset and tap the heart."}
          </p>
        ) : (
          <div className="grid grid-cols-2 gap-3 sm:grid-cols-3 lg:grid-cols-4" data-testid="favorites-grid">
            {cards.map((listing) => (
              <ListingCard
                key={`${listing.chain ?? "cardano"}:${listing.asset.unit}`}
                listing={listing}
                onBuy={setPending}
              />
            ))}
          </div>
        )
      ) : null}
      <TxConfirmDrawer
        open={pending !== null}
        onClose={() => setPending(null)}
        intent={intent}
        confirmLabel="Confirm buy"
      />
    </div>
  );
}
