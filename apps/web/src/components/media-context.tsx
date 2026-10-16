"use client";

import { createContext, useContext, type ReactNode } from "react";
import { DEFAULT_IPFS_GATEWAYS } from "@aggro/types";

const MediaGateways = createContext<readonly string[]>(DEFAULT_IPFS_GATEWAYS);

export function MediaDeliveryProvider({ gateways, children }: { gateways?: readonly string[]; children: ReactNode }) {
  return <MediaGateways.Provider value={gateways?.length ? gateways : DEFAULT_IPFS_GATEWAYS}>{children}</MediaGateways.Provider>;
}

export function useMediaGateways(): readonly string[] {
  return useContext(MediaGateways);
}
