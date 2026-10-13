"use client";

import { publicAPI } from "@/lib/public-api";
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
  const [live, setLive] = useState<{key: string; holder: LiveHolder} | null>(null);

  useEffect(() => {
    let cancelled = false;
    void publicAPI.owner({ path: { chain, unit } })
      .then((body) => {
        if (cancelled || !body?.address) return;
        setLive({ key: `${chain}:${unit}`, holder: { address: body.address, stakeAddress: body.stakeAddress ?? null } });
      })
      .catch(() => {
        // Keep the indexed seller until a live holder is known.
      });
    return () => {
      cancelled = true;
    };
  }, [chain, unit]);

  const current = live?.key === `${chain}:${unit}` ? live.holder : null;
  const address = current?.address ?? fallback;
  const stake = current ? current.stakeAddress : address ? stakeAddressFrom(address) : null;
  if (!stake) return null;

  return (
    <div className="mt-2 space-y-1">
      <div className="flex min-w-0 items-center gap-2">
        <span className="shrink-0 text-[11px] font-semibold uppercase tracking-[0.12em] text-muted">Owner</span>
        <TruncatedAddress address={stake} testId="asset-owner" />
      </div>
    </div>
  );
}
