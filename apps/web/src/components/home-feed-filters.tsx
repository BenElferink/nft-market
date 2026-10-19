"use client";

import { createContext, useContext, useState, type ReactNode } from "react";
import type { ChainId } from "@aggro/types";
import { ChainFilter, ChainFilterScope, useChainFilterState } from "@/components/chain-filter";
import { choiceKeyboard } from "@/components/ui/choice-keyboard";
import { TIME_RANGES } from "@/components/filter-drawer";

export type FeedRange = (typeof TIME_RANGES)[number]["days"];
export type ActivityRange = "all" | FeedRange;

type HomeFeedFiltersValue = {
  chain?: ChainId;
  setChain: (chain?: ChainId) => void;
  range: FeedRange;
  setRange: (range: FeedRange) => void;
  clearShared: () => void;
  activityRange: ActivityRange;
  setActivityRange: (range: ActivityRange) => void;
  clearActivity: () => void;
};

const HomeFeedFiltersContext = createContext<HomeFeedFiltersValue | null>(null);

export function HomeFeedFiltersProvider({ children }: { children: ReactNode }) {
  const [range, setRange] = useState<FeedRange>(1);
  const [activityRange, setActivityRange] = useState<ActivityRange>("all");
  const [chain, setChain] = useChainFilterState();

  function clearShared() {
    setChain(undefined);
    setRange(1);
  }
  function clearActivity() {
    setChain(undefined);
    setActivityRange("all");
  }

  return (
    <HomeFeedFiltersContext.Provider
      value={{
        chain,
        setChain,
        range,
        setRange,
        clearShared,
        activityRange,
        setActivityRange,
        clearActivity,
      }}
    >
      <ChainFilterScope chain={chain} setChain={setChain}>
        {children}
      </ChainFilterScope>
    </HomeFeedFiltersContext.Provider>
  );
}

export function useHomeFeedFilters() {
  return useContext(HomeFeedFiltersContext);
}

/** One visible control surface for both homepage rankings and the shared chain. */
export function HomeRankingFilters() {
  const shared = useHomeFeedFilters();
  if (!shared) return null;
  return (
    <div className="home-ranking-filters flex min-w-0 flex-wrap items-center gap-2" data-testid="home-ranking-filters">
      <ChainFilter value={shared.chain} onChange={shared.setChain} label="Homepage chain" testId="home-chain-filter" />
      <div className="seg shrink-0" role="radiogroup" aria-label="Timeframe for both rankings" onKeyDown={choiceKeyboard} data-testid="home-ranking-timeframe">
        {TIME_RANGES.map(({ days, label }) => (
          <button key={days} type="button" role="radio" aria-checked={shared.range === days} tabIndex={shared.range === days ? 0 : -1} data-active={shared.range === days} onClick={() => shared.setRange(days)}>
            {label}
          </button>
        ))}
      </div>
    </div>
  );
}

/** Chain filter shared on the homepage; local elsewhere. */
export function useFeedChainFilter() {
  const shared = useHomeFeedFilters();
  const [chain, setChain] = useChainFilterState();
  if (shared) return [shared.chain, shared.setChain] as const;
  return [chain, setChain] as const;
}

/** Ranking window shared on the homepage; local elsewhere. */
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

/** Activity is complete by default, independently of the price/volume rankings. */
export function useActivityRange() {
  const shared = useHomeFeedFilters();
  const [range, setRange] = useState<ActivityRange>("all");
  return shared
    ? ([shared.activityRange, shared.setActivityRange] as const)
    : ([range, setRange] as const);
}

/** Standalone panels provide their own setters; home panels reset the shared activity scope. */
export function useActivityRangeClear(clearLocal: () => void) {
  return useHomeFeedFilters()?.clearActivity ?? clearLocal;
}
