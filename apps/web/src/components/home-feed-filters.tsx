"use client";

import { createContext, useContext, useState, type ReactNode } from "react";
import type { ChainId } from "@aggro/types";
import { ChainFilterScope, useChainFilterState } from "@/components/chain-filter";
import { TIME_RANGES } from "@/components/filter-drawer";

export type FeedRange = (typeof TIME_RANGES)[number]["days"];

type HomeFeedFiltersValue = {
  chain?: ChainId;
  setChain: (chain?: ChainId) => void;
  range: FeedRange;
  setRange: (range: FeedRange) => void;
  clearShared: () => void;
};

const HomeFeedFiltersContext = createContext<HomeFeedFiltersValue | null>(null);

export function HomeFeedFiltersProvider({ children }: { children: ReactNode }) {
  const [range, setRange] = useState<FeedRange>(1);
  const [chain, setChain] = useChainFilterState();

  function clearShared() {
    setChain(undefined);
    setRange(1);
  }

  return (
    <HomeFeedFiltersContext.Provider value={{ chain, setChain, range, setRange, clearShared }}>
      <ChainFilterScope chain={chain} setChain={setChain}>
        {children}
      </ChainFilterScope>
    </HomeFeedFiltersContext.Provider>
  );
}

export function useHomeFeedFilters() {
  return useContext(HomeFeedFiltersContext);
}

/** Chain filter shared on the homepage; local elsewhere. */
export function useFeedChainFilter() {
  const shared = useHomeFeedFilters();
  const [chain, setChain] = useChainFilterState();
  if (shared) return [shared.chain, shared.setChain] as const;
  return [chain, setChain] as const;
}

/** Time range shared on the homepage; local elsewhere. */
export function useFeedRange() {
  const shared = useHomeFeedFilters();
  const [range, setRange] = useState<FeedRange>(1);
  if (shared) return [shared.range, shared.setRange] as const;
  return [range, setRange] as const;
}

export function useFeedRangeClear() {
  const shared = useHomeFeedFilters();
  const [, setRange] = useFeedRange();
  return shared?.clearShared ?? (() => setRange(1));
}
