"use client";

import { useCallback, useEffect, useRef, useState } from "react";

export type ResultPage<T> = { items: T[]; hasMore: boolean };

/** A query owns its batches. Abort and generation checks prevent stale appends. */
export function useInfiniteResults<T>({
  enabled, queryKey, initialKey, initialItems, initialHasMore, pageSize, loadPage, getKey,
}: {
  enabled: boolean;
  queryKey: string;
  initialKey: string;
  initialItems: T[];
  initialHasMore: boolean;
  pageSize: number;
  loadPage: (offset: number, signal: AbortSignal) => Promise<ResultPage<T>>;
  getKey: (item: T) => string;
}) {
  const [result, setResult] = useState(() => ({ key: initialKey, items: initialItems, hasMore: initialHasMore, offset: pageSize, loading: false, error: "" }));
  const [retry, setRetry] = useState(0);
  const pending = useRef<AbortController | null>(null);
  const generation = useRef(0);

  useEffect(() => {
    if (!enabled) return;
    const current = ++generation.current;
    pending.current?.abort();
    const controller = new AbortController();
    pending.current = controller;
    // Seed only the initial mount; returning to an old query needs a fresh read.
    if (queryKey === initialKey && current === 1 && retry === 0) {
      pending.current = null;
      return () => { pending.current?.abort(); };
    }
    void loadPage(0, controller.signal).then((page) => {
      if (controller.signal.aborted || generation.current !== current) return;
      setResult({ key: queryKey, ...page, offset: pageSize, loading: false, error: "" });
    }, () => {
      if (controller.signal.aborted || generation.current !== current) return;
      setResult({ key: queryKey, items: [], hasMore: true, offset: 0, loading: false, error: "Results could not be loaded." });
    }).finally(() => { if (pending.current === controller) pending.current = null; });
    return () => { pending.current?.abort(); controller.abort(); };
  // New server seed props (for example after collection re-sync) invalidate
  // accumulated batches even when the filter text has not changed.
  }, [enabled, queryKey, initialKey, initialItems, initialHasMore, loadPage, pageSize, retry]);

  const loadMore = useCallback(() => {
    if (!enabled || pending.current || result.key !== queryKey || result.loading || !result.hasMore || result.error) return;
    const current = generation.current;
    const controller = new AbortController();
    pending.current = controller;
    setResult((state) => ({ ...state, loading: true, error: "" }));
    void loadPage(result.offset, controller.signal).then((page) => {
      if (controller.signal.aborted || generation.current !== current) return;
      setResult((state) => {
        const seen = new Set(state.items.map(getKey));
        const added = page.items.filter((item) => { const key = getKey(item); if (seen.has(key)) return false; seen.add(key); return true; });
        return { ...state, items: [...state.items, ...added], hasMore: page.hasMore, offset: state.offset + pageSize, loading: false };
      });
    }, () => {
      if (controller.signal.aborted || generation.current !== current) return;
      setResult((state) => ({ ...state, loading: false, error: "More results could not be loaded." }));
    }).finally(() => { if (pending.current === controller) pending.current = null; });
  }, [enabled, queryKey, result, loadPage, pageSize, getKey]);

  const retryLoad = useCallback(() => {
    // Preserve successful batches when retrying an append.
    if (result.offset > 0 && result.key === queryKey) setResult((state) => ({ ...state, error: "" }));
    else { setResult((state) => ({ ...state, loading: true, error: "" })); setRetry((value) => value + 1); }
  }, [result.offset, result.key, queryKey]);

  if (!enabled) return { items: initialItems, hasMore: false, loading: false, error: "", loadMore, retry: retryLoad };
  if (result.key !== queryKey) return { items: [] as T[], hasMore: true, loading: true, error: "", loadMore, retry: retryLoad };
  return { ...result, loadMore, retry: retryLoad };
}
