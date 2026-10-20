"use client";

import { publicAPI } from "@/lib/public-api";
import { useEffect, useState } from "react";
import type { ChainId } from "@aggro/types";
import { TruncatedAddress } from "@/components/truncated-address";
import { stakeAddressFrom } from "@/lib/cardano-address";
import { Button } from "@/components/ui/button";

type LiveHolder = {
  address: string | null;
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
  const [attempt, setAttempt] = useState(0);
  const key = `${chain}:${unit}:${attempt}`;
  const [result, setResult] = useState<{
    key: string;
    holder: LiveHolder | null;
    failed: boolean;
  } | null>(null);

  useEffect(() => {
    const controller = new AbortController();
    void publicAPI.owner({ path: { chain, unit }, signal: controller.signal, deadlineMs: 10_000 })
      .then((body) => {
        if (controller.signal.aborted) return;
        setResult({ key, holder: body, failed: false });
      })
      .catch(() => {
        if (controller.signal.aborted) return;
        setResult({ key, holder: null, failed: true });
      });
    return () => controller.abort();
  }, [chain, unit, key]);

  const current = result?.key === key ? result : null;
  const holder = current?.holder;
  const address = holder?.address ?? fallback;
  const display = holder?.address
    ? holder.stakeAddress ?? holder.address
    : address ? stakeAddressFrom(address) ?? address : null;
  const status = !current ? "Checking live owner…"
    : current.failed ? "Live owner unavailable."
    : !holder?.address ? "Live owner not identified." : null;

  return (
    <div className="mt-2 space-y-1">
      {display && (
        <div className="flex min-w-0 items-center gap-2">
          <span className="shrink-0 text-[11px] font-semibold uppercase tracking-[0.12em] text-muted">{holder?.address ? "Owner" : "Indexed seller"}</span>
          <TruncatedAddress address={display} testId="asset-owner" />
        </div>
      )}
      {status && <p role={current?.failed ? "alert" : "status"} className="text-xs text-muted">{status}</p>}
      {current?.failed && (
        <Button className="min-h-11 text-xs" onClick={() => setAttempt((value) => value + 1)}>
          Retry owner lookup
        </Button>
      )}
    </div>
  );
}
