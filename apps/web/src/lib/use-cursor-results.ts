"use client";

import { useCallback, useEffect, useReducer, useRef } from "react";

export type CursorPage<T> = { items: T[]; nextCursor: string | null };
type Results<T> = {
  key: string;
  items: T[];
  nextCursor: string | undefined | null;
  loaded: boolean;
  loading: boolean;
  error: string;
  generation: number;
};
type Action<T> =
  | { type: "start"; key: string; append: boolean; generation: number }
  | { type: "page"; key: string; page: CursorPage<T>; append: boolean; getKey: (item: T) => string }
  | { type: "error"; key: string; append: boolean; label: string };

function initial<T>(key: string, generation = 0): Results<T> {
  return { key, items: [], nextCursor: undefined, loaded: false, loading: true, error: "", generation };
}

function reduce<T>(state: Results<T>, action: Action<T>): Results<T> {
  if (action.type === "start") {
    if (action.append && (action.key !== state.key || action.generation !== state.generation)) return state;
    return action.append ? { ...state, loading: true, error: "" } : initial(action.key, action.generation);
  }
  if (action.key !== state.key) return state;
  if (action.type === "error") return { ...state, loading: false, error: action.append ? `More ${action.label.toLowerCase()} could not be loaded.` : `${action.label} could not be loaded.` };
  const items = action.append ? [...state.items] : [];
  const seen = new Set(items.map(action.getKey));
  for (const item of action.page.items) {
    const key = action.getKey(item);
    if (!seen.has(key)) { items.push(item); seen.add(key); }
  }
  return { ...state, items, nextCursor: action.page.nextCursor, loaded: true, loading: false, error: "" };
}

/** Each filter scope owns its cursor and requests; failed appends retain cards. */
export function useCursorResults<T>({ queryKey, loadPage, getKey, label = "Activity" }: {
  queryKey: string;
  label?: string;
  loadPage: (cursor: string | undefined, signal: AbortSignal) => Promise<CursorPage<T>>;
  getKey: (item: T) => string;
}) {
  const [state, dispatch] = useReducer(reduce<T>, queryKey, initial<T>);
  const pending = useRef<AbortController | null>(null);
  const generation = useRef(0);

  const request = useCallback((cursor: string | undefined, append: boolean, current: number) => {
    if (current !== generation.current) return;
    const controller = new AbortController();
    pending.current = controller;
    dispatch({ type: "start", key: queryKey, append, generation: current });
    void Promise.resolve().then(() => loadPage(cursor, controller.signal)).then(page => {
      if (controller.signal.aborted || current !== generation.current) return;
      // A non-advancing cursor would otherwise cause an endless scroll loop.
      if (page.nextCursor !== null && page.nextCursor === cursor) throw new Error("Activity cursor did not advance");
      dispatch({ type: "page", key: queryKey, page, append, getKey });
    }).catch(() => {
      if (!controller.signal.aborted && current === generation.current) dispatch({ type: "error", key: queryKey, append, label });
    }).finally(() => { if (pending.current === controller) pending.current = null; });
  }, [queryKey, loadPage, getKey, label]);

  useEffect(() => {
    const current = ++generation.current;
    pending.current?.abort();
    request(undefined, false, current);
    return () => { generation.current = current + 1; pending.current?.abort(); };
  }, [request]);

  const loadMore = useCallback(() => {
    if (pending.current || state.key !== queryKey || !state.loaded || state.nextCursor == null || state.error) return;
    request(state.nextCursor, true, state.generation);
  }, [queryKey, request, state]);

  const retry = useCallback(() => {
    if (pending.current || state.key !== queryKey || !state.error) return;
    request(state.nextCursor ?? undefined, state.loaded, state.generation);
  }, [queryKey, request, state]);

  const visible = state.key === queryKey ? state : initial<T>(queryKey);
  return { ...visible, hasMore: visible.loaded && visible.nextCursor !== null, loadMore, retry };
}
