"use client";

import { createContext, useCallback, useContext, useState, type ReactNode } from "react";
import { CHAIN_ORDER, type ChainId } from "@aggro/types";
import { ChainFilter, ChainFilterScope, useChainFilterState } from "@/components/chain-filter";
import { choiceKeyboard } from "@/components/ui/choice-keyboard";
import { TIME_RANGES } from "@/components/filter-drawer";
import { replaceURLParam, useURLSearch } from "@/lib/feed-url-filters";

export type FeedRange = (typeof TIME_RANGES)[number]["days"];
/** Rolling windows are always present; the all-time window (0) is absent from older API payloads. */
export type FeedWindows<T> = Record<1 | 7 | 30 | 90, T[]> & { 0?: T[] };

type HomeFeedFiltersValue = {
  chain?: ChainId;
  setChain: (chain?: ChainId) => void;
  range: FeedRange;
  setRange: (range: FeedRange) => void;
  clearShared: () => void;
};

const HomeFeedFiltersContext = createContext<HomeFeedFiltersValue | null>(null);

export function HomeFeedFiltersProvider({ children, initialRange = 1 }: { children: ReactNode; initialRange?: FeedRange }) {
  const [range, setRange] = useState<FeedRange>(initialRange);
  const [walletChain, pickChain] = useChainFilterState();
  // An explicit chain in the URL (`chain=all` included) wins over the wallet's chain.
  const fromURL = useURLSearch().get("chain");
  const chain: ChainId | undefined = fromURL === "all" ? undefined : CHAIN_ORDER.find(known => known === fromURL) ?? walletChain;
  const setChain = useCallback((next?: ChainId) => {
    pickChain(next);
    replaceURLParam("chain", next ?? "all");
  }, [pickChain]);

  function clearShared() {
    pickChain(undefined);
    replaceURLParam("chain", undefined);
    setRange(initialRange);
  }

  return (
    <HomeFeedFiltersContext.Provider
      value={{
        chain,
        setChain,
        range,
        setRange,
        clearShared,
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

