"use client";

import { useEffect, useState } from "react";
import type { ChainId } from "@aggro/types";
import { TruncatedAddress } from "@/components/truncated-address";
import { stakeAddressFrom } from "@/lib/cardano-address";

type LiveHolder = {
  address: string;
  stakeAddress: string | null;
};

export function AssetOwner({
  chain,
  unit,
  fallback,
}: {
  chain: ChainId;
  unit: string;
  fallback?: string;
}) {
  const [live, setLive] = useState<LiveHolder | null>(null);

  useEffect(() => {
    let cancelled = false;
    void fetch(`/api/asset/${chain}/${unit}/owner`)
      .then(async (res) => (res.ok ? ((await res.json()) as Partial<LiveHolder>) : null))
      .then((body) => {
        if (cancelled || !body?.address) return;
        setLive({
          address: body.address,
          stakeAddress: body.stakeAddress ?? null,
        });
      })
      .catch(() => {
        // Keep the indexed seller until a live holder is known.
      });
    return () => {
      cancelled = true;
    };
  }, [chain, unit]);

  const address = live?.address ?? fallback;
  const stake = live ? live.stakeAddress : address ? stakeAddressFrom(address) : null;
  const showStake = Boolean(stake && address && stake.toLowerCase() !== address.toLowerCase());
  if (!address) return null;

  return (
    <div className="mt-2 space-y-1">
      <div className="flex min-w-0 items-center gap-2">
        <span className="shrink-0 text-[11px] font-semibold uppercase tracking-[0.12em] text-muted">
          Owner
        </span>
        <TruncatedAddress address={address} testId="asset-owner" />
      </div>
      {showStake && stake ? (
        <div className="flex min-w-0 items-center gap-2">
          <span className="shrink-0 text-[11px] font-semibold uppercase tracking-[0.12em] text-muted">
            Stake
          </span>
          <TruncatedAddress address={stake} testId="asset-stake" />
        </div>
      ) : null}
    </div>
  );
}
