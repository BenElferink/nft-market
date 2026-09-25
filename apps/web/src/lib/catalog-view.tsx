"use client";

import { createContext, useCallback, useContext, useMemo, useState, type ReactNode } from "react";
import type { CollectionRecord, Listing } from "@aggro/types";
import type { ActivityEvent } from "@/lib/catalog-types";

export type CatalogView = {
  listings: Listing[];
  collections: CollectionRecord[];
  events: ActivityEvent[];
  activityOpen: boolean;
  openActivity: () => void;
  closeActivity: () => void;
  toggleActivity: () => void;
};

const CatalogViewContext = createContext<CatalogView | null>(null);

export function CatalogViewProvider({
  children,
  listings = [],
  collections = [],
  events = [],
}: {
  children: ReactNode;
  listings?: Listing[];
  collections?: CollectionRecord[];
  events?: ActivityEvent[];
}) {
  const [activityOpen, setActivityOpen] = useState(false);
  const openActivity = useCallback(() => setActivityOpen(true), []);
  const closeActivity = useCallback(() => setActivityOpen(false), []);
  const toggleActivity = useCallback(() => setActivityOpen((open) => !open), []);
  const value = useMemo<CatalogView>(
    () => ({
      listings,
      collections,
      events,
      activityOpen,
      openActivity,
      closeActivity,
      toggleActivity,
    }),
    [listings, collections, events, activityOpen, openActivity, closeActivity, toggleActivity],
  );
  return <CatalogViewContext.Provider value={value}>{children}</CatalogViewContext.Provider>;
}

const EMPTY: CatalogView = {
  listings: [],
  collections: [],
  events: [],
  activityOpen: false,
  openActivity: () => {},
  closeActivity: () => {},
  toggleActivity: () => {},
};

export function useCatalogView(): CatalogView {
  return useContext(CatalogViewContext) ?? EMPTY;
}
