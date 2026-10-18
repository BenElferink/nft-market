"use client";

import { useSyncExternalStore } from "react";
import type { TxBuildSpec, TxIntent } from "@aggro/types";

let hidden: ReadonlySet<string> = new Set<string>();
const EMPTY_HIDDEN: ReadonlySet<string> = new Set<string>();
const listeners = new Set<() => void>();

function emit(): void {
  for (const listener of listeners) listener();
}

export function listingIdsInIntent(intent: TxIntent): string[] {
  const spec: TxBuildSpec | undefined = intent.build;
  if (!spec) return [];
  switch (spec.action) {
    case "buy":
    case "unlist":
      return spec.listings.map((item) => item.id);
    case "update-price":
    case "migrate":
      return [spec.listing.id];
    case "accept-offer":
    case "reject-offer":
      return spec.listing ? [spec.listing.id] : [];
    case "list":
    case "offer":
    case "cancel-offer":
      return [];
    default: {
      const unreachable: never = spec;
      return unreachable;
    }
  }
}

export function hideIntentListings(intent: TxIntent): void {
  const ids = listingIdsInIntent(intent);
  if (ids.length === 0) return;
  hidden = new Set([...hidden, ...ids]);
  emit();
}

function subscribe(onStoreChange: () => void): () => void {
  listeners.add(onStoreChange);
  return () => {
    listeners.delete(onStoreChange);
  };
}

export function useListingSpent(id: string): boolean {
  return useSyncExternalStore(
    subscribe,
    () => hidden.has(id),
    () => false,
  );
}

/** Stable immutable snapshot for result counts and virtualized collections. */
export function useSpentListingIds(): ReadonlySet<string> {
  return useSyncExternalStore(subscribe, () => hidden, () => EMPTY_HIDDEN);
}
