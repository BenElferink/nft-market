"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import type { CollectionRecord } from "@aggro/types";
import type { ActivityEvent } from "@/lib/catalog-types";
import { CollectionDiscovery } from "./collection-discovery";
import { publicAPI } from "@/lib/public-api";
import { DESK_PAGE_SIZE } from "@/lib/desk-page";

type Desk = Awaited<ReturnType<typeof publicAPI.collectionDesk>>;
type Status = "loading" | "error" | "ready";
const PAGE_SIZE = DESK_PAGE_SIZE;
const EMPTY_DESK = { collection: null, listings: [], offers: [], sales: [], latestMintImage: "", hasMore: false } as unknown as Desk;

/**
 * Header renders from the collection doc; the grid and activity each load, fail
 * and retry on their own. The server streams the grid; activity, shown only in
 * its drawer, is read when the drawer first opens.
 */
export function CollectionMarket({
  collection,
  initial,
}: {
  collection: CollectionRecord;
  /** Absent while the server read is still streaming; a missing desk means it failed. */
  initial?: { desk?: Desk; events?: ActivityEvent[] };
}) {
  const [desk, setDesk] = useState(initial?.desk);
  const [events, setEvents] = useState(initial?.events);
  const [deskPending, setDeskPending] = useState(false);
  const [eventsPending, setEventsPending] = useState(false);
  const [eventsRequested, setEventsRequested] = useState(false);
  const live = useRef<AbortController | null>(null);
  useEffect(() => () => live.current?.abort(), []);

  const retryDesk = useCallback(async () => {
    // Mirror the server loader: only Cardano has a desk; other chains are empty.
    if (collection.chain !== "cardano") { setDesk(EMPTY_DESK); return; }
    live.current?.abort();
    const controller = (live.current = new AbortController());
    setDeskPending(true);
    try {
      const next = await publicAPI.collectionDesk({ path: { chain: collection.chain, policy: collection.policyId }, query: { view: "all", sort: "price", dir: "asc", limit: PAGE_SIZE }, signal: controller.signal });
      if (!controller.signal.aborted) setDesk(next);
    } catch { /* stays in the error state */ }
    if (!controller.signal.aborted) setDeskPending(false);
  }, [collection.chain, collection.policyId]);
  const retryEvents = useCallback(async () => {
    setEventsRequested(true);
    if (collection.chain !== "cardano") { setEvents([]); return; }
    setEventsPending(true);
    try { setEvents(await publicAPI.activity({ query: { policy: collection.policyId } })); }
    catch { /* stays in the error state */ }
    setEventsPending(false);
  }, [collection.chain, collection.policyId]);
  const openEvents = useCallback(() => {
    if (!events && !eventsPending) void retryEvents();
  }, [events, eventsPending, retryEvents]);

  // The desk looks the latest mint up live (image and unit together); the stored head may lack the unit.
  const mint = desk?.latestMintImage ? { image: desk.latestMintImage, unit: desk.latestMintUnit } : { image: collection.latestMintImage, unit: collection.latestMintUnit };
  const settled = initial !== undefined;
  const deskStatus: Status = desk ? "ready" : !settled || deskPending ? "loading" : "error";
  const eventsStatus: Status = events ? "ready" : !eventsRequested || eventsPending ? "loading" : "error";
  return (
    <CollectionDiscovery
      collection={collection}
      listings={desk?.listings ?? []}
      offers={desk?.offers ?? []}
      events={events ?? []}
      latestMintImage={mint.image}
      latestMintUnit={mint.unit}
      infinite={{ hasMoreAssets: desk?.hasMoreAssets ?? false, hasMoreOffers: desk?.hasMoreOffers ?? false, nextAssetCursor: desk?.nextAssetCursor ?? null, facets: desk?.facets ?? [] }}
      deskState={deskStatus === "ready" ? undefined : { status: deskStatus, retry: retryDesk }}
      activityState={eventsStatus === "ready" ? undefined : { status: eventsStatus, retry: retryEvents }}
      onActivityOpen={openEvents}
    />
  );
}
