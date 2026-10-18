"use client";

import { useCallback, useEffect, useRef, useState } from "react";

export type MarketSnapshot<T> = { items: T[]; asOf: number };
type State<T> = {
  seed?: MarketSnapshot<T>;
  snapshot?: MarketSnapshot<T>;
  loading: boolean;
  error: boolean;
};

/** One bounded read per load/refresh, scoped to the current server seed. */
export function useMarketSnapshot<T>(
  load: (signal: AbortSignal) => Promise<MarketSnapshot<T>>,
  initial?: MarketSnapshot<T>,
) {
  const [state, setState] = useState<State<T>>(() => ({
    seed: initial,
    snapshot: initial,
    loading: !initial,
    error: false,
  }));
  const active = useRef<AbortController | null>(null);
  // A refreshed server component may update props without remounting this feed.
  // Adjust during render so children never commit the previous route snapshot.
  if (state.seed !== initial)
    setState({
      seed: initial,
      snapshot: initial,
      loading: !initial,
      error: false,
    });

  const read = useCallback(
    (seed?: MarketSnapshot<T>) => {
      active.current?.abort();
      const controller = new AbortController();
      active.current = controller;
      void load(controller.signal)
        .then((snapshot) => {
          if (!controller.signal.aborted)
            setState((current) =>
              current.seed === seed
                ? { ...current, snapshot, loading: false, error: false }
                : current,
            );
        })
        .catch(() => {
          if (!controller.signal.aborted)
            setState((current) =>
              current.seed === seed
                ? { ...current, loading: false, error: true }
                : current,
            );
        });
    },
    [load],
  );
  const reload = useCallback(() => {
    setState((current) => ({ ...current, loading: true, error: false }));
    read(initial);
  }, [initial, read]);
  useEffect(() => {
    // The initial loading state is already set; only explicit refreshes reset it.
    if (!initial) read();
    return () => {
      active.current?.abort();
    };
  }, [initial, read]);
  return {
    items: state.snapshot?.items ?? [],
    asOf: state.snapshot?.asOf ?? 0,
    loading: state.loading,
    error: state.error,
    reload,
  };
}
