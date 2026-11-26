"use client";

import { useSyncExternalStore } from "react";
import { useSearchParams } from "next/navigation";

const CHANGED = "aggro:feed-url-filters-changed";

function subscribe(notify: () => void) {
  window.addEventListener("popstate", notify);
  window.addEventListener(CHANGED, notify);
  return () => {
    window.removeEventListener("popstate", notify);
    window.removeEventListener(CHANGED, notify);
  };
}
const browserSearch = () => window.location.search.slice(1);

/** The page's query string; the native URL write is visible synchronously, the router snapshot serves SSR. */
export function useURLSearch(): URLSearchParams {
  const params = useSearchParams();
  const search = useSyncExternalStore(subscribe, browserSearch, () => params?.toString() ?? "");
  return new URLSearchParams(search);
}

/** Replaces query parameters (`undefined` removes one) without adding a history entry, as collection filters do. */
export function replaceURLParams(changes: Record<string, string | undefined>) {
  const url = new URL(window.location.href);
  for (const [name, value] of Object.entries(changes)) {
    if (value === undefined) url.searchParams.delete(name);
    else url.searchParams.set(name, value);
  }
  // Safari throws once a page replaces its address about 100 times in 30 seconds.
  try { window.history.replaceState(window.history.state, "", `${url.pathname}${url.search}${url.hash}`); } catch { /* the filter still applies; the address just lags */ }
  window.dispatchEvent(new Event(CHANGED));
}

/** Replaces one query parameter without adding a history entry. */
export function replaceURLParam(name: string, value: string | undefined) {
  replaceURLParams({ [name]: value });
}
