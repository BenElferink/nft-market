"use client";

import { useCallback, useEffect, useRef, useState } from "react";
import type { CollectionRecord } from "@aggro/types";
import type { ActivityEvent } from "@/lib/catalog-types";
import { CollectionDiscovery } from "./collection-discovery";
import { publicAPI } from "@/lib/public-api";

type Desk = Awaited<ReturnType<typeof publicAPI.collectionDesk>>;
type Status = "loading" | "error" | "ready";
const PAGE_SIZE = 50;

/** Header renders from the collection doc; the grid and activity each load, fail and retry on their own. */
export function CollectionMarket({
  collection,
  initial,
}: {
  collection: CollectionRecord;
  /** Absent while the server read is still streaming; a missing part means it failed. */
  initial?: { desk?: Desk; events?: ActivityEvent[] };
}) {
  const [desk, setDesk] = useState(initial?.desk);
  const [events, setEvents] = useState(initial?.events);
  const [deskPending, setDeskPending] = useState(false);
  const [eventsPending, setEventsPending] = useState(false);
  const live = useRef<AbortController | null>(null);
  useEffect(() => () => live.current?.abort(), []);

  const retryDesk = useCallback(async () => {
    live.current?.abort();
    const controller = (live.current = new AbortController());
    setDeskPending(true);
    try {
      const next = await publicAPI.collectionDesk({ path: { chain: "cardano", policy: collection.policyId }, query: { view: "all", sort: "price", dir: "asc", limit: PAGE_SIZE }, signal: controller.signal });
      if (!controller.signal.aborted) setDesk(next);
    } catch { /* stays in the error state */ }
    if (!controller.signal.aborted) setDeskPending(false);
  }, [collection.policyId]);
  const retryEvents = useCallback(async () => {
    setEventsPending(true);
    try { setEvents(await publicAPI.activity({ query: { policy: collection.policyId } })); }
    catch { /* stays in the error state */ }
    setEventsPending(false);
  }, [collection.policyId]);

  const settled = initial !== undefined;
  const deskStatus: Status = desk ? "ready" : !settled || deskPending ? "loading" : "error";
  const eventsStatus: Status = events ? "ready" : !settled || eventsPending ? "loading" : "error";
  return (
    <CollectionDiscovery
      collection={collection}
      listings={desk?.listings ?? []}
      offers={desk?.offers ?? []}
      events={events ?? []}
      latestMintImage={desk?.latestMintImage || collection.latestMintImage}
      infinite={{ hasMoreAssets: desk?.hasMore ?? false, hasMoreOffers: desk?.hasMoreOffers ?? false, facets: desk?.facets ?? [] }}
      deskState={deskStatus === "ready" ? undefined : { status: deskStatus, retry: retryDesk }}
      activityState={eventsStatus === "ready" ? undefined : { status: eventsStatus, retry: retryEvents }}
    />
  );
}
