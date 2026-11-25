"use client";

import { createContext, useCallback, useContext, useMemo, useRef, useState, type ReactNode, type RefObject } from "react";
import type { CollectionRecord, Listing } from "@aggro/types";
import type { ActivityEvent } from "@/lib/catalog-types";
import { publicAPI } from "@/lib/public-api";

/** "idle" until the Activity drawer is first opened; the feed is never part of the page payload. */
export type ActivityStatus = "idle" | "loading" | "ready" | "error";

export type CatalogView = {
  listings: Listing[];
  collections: CollectionRecord[];
  events: ActivityEvent[];
  activityStatus: ActivityStatus;
  activityOpen: boolean;
  activityReturnFocusRef: RefObject<HTMLElement | null>;
  openActivity: (returnFocusTarget?: HTMLElement | null) => void;
  closeActivity: () => void;
  toggleActivity: (returnFocusTarget?: HTMLElement | null) => void;
  /** Read the feed again after a failure. */
  retryActivity: () => void;
};

/** A reopened drawer reuses a read this recent; the API's shared freshness is five seconds. */
const ACTIVITY_FRESH_MS = 15_000;

const CatalogViewContext = createContext<CatalogView | null>(null);

export function CatalogViewProvider({
  children,
  listings = [],
  collections = [],
  events,
}: {
  children: ReactNode;
  listings?: Listing[];
  collections?: CollectionRecord[];
  /** Preloaded feed (tests and fixtures). Without it the drawer reads the feed when it opens. */
  events?: ActivityEvent[];
}) {
  const [activityOpen, setActivityOpen] = useState(false);
  const [activity, setActivity] = useState<{ status: ActivityStatus; events: ActivityEvent[] }>(() =>
    events ? { status: "ready", events } : { status: "idle", events: [] },
  );
  const activityReturnFocusRef = useRef<HTMLElement | null>(null);
  const loadedAt = useRef<number | null>(null);
  const inFlight = useRef(false);
  const loadActivity = useCallback((force = false) => {
    if (inFlight.current) return;
    if (!force && loadedAt.current !== null && Date.now() - loadedAt.current < ACTIVITY_FRESH_MS) return;
    inFlight.current = true;
    // A refresh keeps the previous rows on screen; only a first read or a retry shows the loading state.
    setActivity((current) => (current.status === "ready" ? current : { status: "loading", events: current.events }));
    publicAPI.activity().then(
      (next) => {
        loadedAt.current = Date.now();
        setActivity({ status: "ready", events: next });
      },
      () => setActivity((current) => (current.status === "ready" ? current : { status: "error", events: current.events })),
    ).finally(() => {
      inFlight.current = false;
    });
  }, []);
  const preloaded = events !== undefined;
  const open = useCallback(() => {
    setActivityOpen(true);
    if (!preloaded) loadActivity();
  }, [loadActivity, preloaded]);
  const openActivity = useCallback((returnFocusTarget?: HTMLElement | null) => {
    activityReturnFocusRef.current = returnFocusTarget ?? (document.activeElement instanceof HTMLElement ? document.activeElement : null);
    open();
  }, [open]);
  const closeActivity = useCallback(() => setActivityOpen(false), []);
  const toggleActivity = useCallback((returnFocusTarget?: HTMLElement | null) => {
    activityReturnFocusRef.current = returnFocusTarget ?? (document.activeElement instanceof HTMLElement ? document.activeElement : null);
    if (activityOpen) setActivityOpen(false);
    else open();
  }, [activityOpen, open]);
  const retryActivity = useCallback(() => loadActivity(true), [loadActivity]);
  const value = useMemo<CatalogView>(
    () => ({
      listings,
      collections,
      events: activity.events,
      activityStatus: activity.status,
      activityOpen,
      activityReturnFocusRef,
      openActivity,
      closeActivity,
      toggleActivity,
      retryActivity,
    }),
    [listings, collections, activity, activityOpen, openActivity, closeActivity, toggleActivity, retryActivity],
  );
  return <CatalogViewContext.Provider value={value}>{children}</CatalogViewContext.Provider>;
}

const EMPTY: CatalogView = {
  listings: [],
  collections: [],
  events: [],
  activityStatus: "idle",
  activityOpen: false,
  activityReturnFocusRef: { current: null },
  openActivity: () => {},
  closeActivity: () => {},
  toggleActivity: () => {},
  retryActivity: () => {},
};

export function useCatalogView(): CatalogView {
  return useContext(CatalogViewContext) ?? EMPTY;
}
