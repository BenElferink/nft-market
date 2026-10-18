"use client";

import { createContext, useCallback, useContext, useMemo, useRef, useState, type ReactNode, type RefObject } from "react";
import type { CollectionRecord, Listing } from "@aggro/types";
import type { ActivityEvent } from "@/lib/catalog-types";

export type CatalogView = {
  listings: Listing[];
  collections: CollectionRecord[];
  events: ActivityEvent[];
  activityOpen: boolean;
  activityReturnFocusRef: RefObject<HTMLElement | null>;
  openActivity: (returnFocusTarget?: HTMLElement | null) => void;
  closeActivity: () => void;
  toggleActivity: (returnFocusTarget?: HTMLElement | null) => void;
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
  const activityReturnFocusRef = useRef<HTMLElement | null>(null);
  const openActivity = useCallback((returnFocusTarget?: HTMLElement | null) => {
    activityReturnFocusRef.current = returnFocusTarget ?? (document.activeElement instanceof HTMLElement ? document.activeElement : null);
    setActivityOpen(true);
  }, []);
  const closeActivity = useCallback(() => setActivityOpen(false), []);
  const toggleActivity = useCallback((returnFocusTarget?: HTMLElement | null) => {
    activityReturnFocusRef.current = returnFocusTarget ?? (document.activeElement instanceof HTMLElement ? document.activeElement : null);
    setActivityOpen((open) => !open);
  }, []);
  const value = useMemo<CatalogView>(
    () => ({
      listings,
      collections,
      events,
      activityOpen,
      activityReturnFocusRef,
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
  activityReturnFocusRef: { current: null },
  openActivity: () => {},
  closeActivity: () => {},
  toggleActivity: () => {},
};

export function useCatalogView(): CatalogView {
  return useContext(CatalogViewContext) ?? EMPTY;
}
