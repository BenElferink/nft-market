"use client";

import {
  createContext,
  useCallback,
  useContext,
  useMemo,
  useState,
  type ReactNode,
} from "react";
import type { ChainId } from "@aggro/types";
import { CHAIN_LABEL, CHAIN_ORDER, isChainLive } from "@aggro/types";
import { choiceKeyboard } from "@/components/ui/choice-keyboard";
import { ChainMark } from "@/components/brand-marks";
import { stackedFieldClass, stackedSegClass } from "@/components/filter-drawer";
import { useWalletSession } from "@/components/wallet-session";

type ChainFilterValue = readonly [ChainId | undefined, (chain?: ChainId) => void];

const ChainFilterScopeContext = createContext<ChainFilterValue | null>(null);

export function useChainFilterState(): ChainFilterValue {
  const { connectedChain, isConnected } = useWalletSession();
  const walletDefault = isConnected && connectedChain ? connectedChain : undefined;
  const walletKey = isConnected ? connectedChain ?? "in" : "out";
  const [picked, setPicked] = useState<ChainId | undefined | "follow">("follow");
  const [seenWallet, setSeenWallet] = useState(walletKey);
  if (seenWallet !== walletKey) {
    setSeenWallet(walletKey);
    setPicked("follow");
  }

  const onChange = useCallback((chain?: ChainId) => {
    setPicked(chain);
  }, []);

  return [picked === "follow" ? walletDefault : picked, onChange] as const;
}

export function useChainFilter(): ChainFilterValue {
  const scoped = useContext(ChainFilterScopeContext);
  const local = useChainFilterState();
  return scoped ?? local;
}

export function ChainFilterScope({
  chain,
  setChain,
  children,
}: {
  chain?: ChainId;
  setChain: (chain?: ChainId) => void;
  children: ReactNode;
}) {
  const value = useMemo(() => [chain, setChain] as const, [chain, setChain]);
  return (
    <ChainFilterScopeContext.Provider value={value}>{children}</ChainFilterScopeContext.Provider>
  );
}

export function ChainFilter({
  value,
  onChange,
  showAll = true,
  testId = "chain-filter",
  optionTestId,
  label = "Chain",
  className = "seg shrink-0",
  stacked = false,
}: {
  value?: ChainId;
  onChange: (chain?: ChainId) => void;
  showAll?: boolean;
  testId?: string;
  optionTestId?: (id: "all" | ChainId) => string;
  label?: string;
  className?: string;
  stacked?: boolean;
}) {
  const focusValue = value && isChainLive(value) ? value : showAll ? "all" : CHAIN_ORDER.find(isChainLive);
  const tid = (id: "all" | ChainId) => optionTestId?.(id) ?? `${testId}-${id}`;
  const seg = (
    <div
      className={stacked ? stackedSegClass : className}
      role="radiogroup"
      onKeyDown={choiceKeyboard}
      aria-label={label}
      data-testid={testId}
    >
      {showAll ? (
        <button
          type="button"
          role="radio"
          aria-checked={!value}
          tabIndex={focusValue === "all" ? 0 : -1}
          data-active={!value}
          data-testid={tid("all")}
          onClick={() => onChange(undefined)}
        >
          All
        </button>
      ) : null}
      {CHAIN_ORDER.map((chain) => {
        const live = isChainLive(chain);
        const selected = value === chain;
        return (
          <button
            key={chain}
            type="button"
            role="radio"
            aria-checked={selected}
            tabIndex={focusValue === chain ? 0 : -1}
            data-active={selected}
            data-testid={tid(chain)}
            disabled={!live}
            title={live ? undefined : `${CHAIN_LABEL[chain]} is coming soon`}
            onClick={() => {
              if (live) onChange(chain);
            }}
          >
            <ChainMark chain={chain} className="h-3 w-3" />
            {CHAIN_LABEL[chain]}
          </button>
        );
      })}
    </div>
  );
  if (!stacked) return seg;
  return (
    <div className={stackedFieldClass}>
      <span className="shrink-0" aria-hidden="true">
        {label}
      </span>
      {seg}
    </div>
  );
}

export function ConnectChainPicker({
  target,
  onSelect,
}: {
  target: ChainId;
  onSelect: (chain: ChainId) => void;
}) {
  return (
    <ChainFilter
      value={target}
      onChange={(chain) => {
        if (chain) onSelect(chain);
      }}
      showAll={false}
      testId="wallet-chain-picker"
      optionTestId={(id) => `wallet-chain-${id}`}
      label="Wallet chain"
      className="seg mb-3 shrink-0"
    />
  );
}
