"use client";

import { useMemo, type ComponentProps } from "react";
import { useSearchParams } from "next/navigation";
import { CollectionDesk } from "./collection-desk";
import { collectionFiltersURL, parseCollectionFilters, type CollectionFilters } from "@/lib/collection-discovery";

/** Native history replacement keeps Back/refresh state without a keypress history trail. */
export function CollectionDiscovery(props: Omit<ComponentProps<typeof CollectionDesk>, "discovery">) {
  const params = useSearchParams();
  const filters = useMemo(() => parseCollectionFilters(params), [params]);
  function onChange(next: CollectionFilters) {
    window.history.replaceState(null, "", collectionFiltersURL(new URL(window.location.href), next));
  }
  return <CollectionDesk {...props} discovery={{ filters, onChange }} />;
}
