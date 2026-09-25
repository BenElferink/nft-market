"use client";

import { useSyncExternalStore } from "react";

/** False on the server / first hydration pass, true on the client. */
export function useClientReady(): boolean {
  return useSyncExternalStore(
    () => () => {},
    () => true,
    () => false,
  );
}
