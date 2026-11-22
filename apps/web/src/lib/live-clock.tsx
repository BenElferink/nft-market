"use client";

import { createContext, useContext, useSyncExternalStore, type ReactNode } from "react";

const listeners = new Set<() => void>();
let timer: ReturnType<typeof setTimeout> | undefined;

// Aligned to the wall-clock second: a plain interval drifts and eventually skips a displayed second.
function schedule() {
  clearTimeout(timer);
  timer = setTimeout(tick, 1000 - (Date.now() % 1000));
}

function tick() {
  for (const listener of listeners) listener();
  if (listeners.size) schedule();
}

function subscribe(listener: () => void) {
  listeners.add(listener);
  if (listeners.size === 1) schedule();
  return () => {
    listeners.delete(listener);
    if (!listeners.size) clearTimeout(timer);
  };
}

const RenderedAtContext = createContext<number | null>(null);

/** Seeds hydration with the server's time, so the first client text equals the HTML. */
export function LiveClockProvider({ renderedAt, children }: { renderedAt: number; children: ReactNode }) {
  return <RenderedAtContext.Provider value={renderedAt}>{children}</RenderedAtContext.Provider>;
}

/**
 * Text derived from the current time. Every caller shares one timer, and the snapshot
 * is the text itself, so a caller renders only when that text changes.
 */
export function useLiveText<T extends string | null>(format: (now: number) => T): T {
  const renderedAt = useContext(RenderedAtContext);
  return useSyncExternalStore(subscribe, () => format(Date.now()), () => format(renderedAt ?? Date.now()));
}
