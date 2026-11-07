"use client";

import { useMemo, useSyncExternalStore, type ComponentProps } from "react";
import { useSearchParams } from "next/navigation";
import { CollectionDesk } from "./collection-desk";
import { collectionFiltersURL, parseCollectionFilters, type CollectionFilters } from "@/lib/collection-discovery";

const filtersChanged = "aggro:collection-filters-changed";
function subscribeToURL(notify: () => void) {
  window.addEventListener("popstate", notify);
  window.addEventListener(filtersChanged, notify);
  return () => {
    window.removeEventListener("popstate", notify);
    window.removeEventListener(filtersChanged, notify);
  };
}
function browserSearch() {
  return window.location.search.slice(1);
}

/** Native history replacement keeps Back/refresh state without a keypress history trail. */
export function CollectionDiscovery(props: Omit<ComponentProps<typeof CollectionDesk>, "discovery">) {
  const params = useSearchParams();
  // Router observations can be deferred by a transition. Controlled inputs must
  // see our native URL write synchronously, before React restores their value.
  // The router snapshot still supplies SSR/hydration and navigation updates.
  const search = useSyncExternalStore(subscribeToURL, browserSearch, () => params.toString());
  const filters = useMemo(() => parseCollectionFilters(new URLSearchParams(search)), [search]);
  function onChange(next: CollectionFilters) {
    window.history.replaceState(null, "", collectionFiltersURL(new URL(window.location.href), next));
    window.dispatchEvent(new Event(filtersChanged));
  }
  return <CollectionDesk {...props} discovery={{ filters, onChange }} />;
}
