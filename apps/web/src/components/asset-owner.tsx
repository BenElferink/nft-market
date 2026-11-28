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
  reason?: "unavailable";
};

/** Delays before each quiet retry of an unavailable live owner read. */
export const QUIET_OWNER_RETRY_MS = [2_000, 5_000, 10_000];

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
  const lookup = `${chain}:${unit}:${attempt}`;
  // #373: an unavailable owner read retries quietly a few times; "Checking live
  // owner…" and the indexed seller stay on screen meanwhile. Only when every
  // quiet retry fails does the panel report it and offer the manual retry.
  const [quiet, setQuiet] = useState({ lookup, retries: 0 });
  const retries = quiet.lookup === lookup ? quiet.retries : 0;
  const key = `${lookup}:${retries}`;
  const [result, setResult] = useState<{
    key: string;
    holder: LiveHolder | null;
    failed: boolean;
  } | null>(null);

  useEffect(() => {
    const controller = new AbortController();
    let timer: ReturnType<typeof setTimeout> | undefined;
    const unavailable = () => {
      if (controller.signal.aborted) return;
      if (retries < QUIET_OWNER_RETRY_MS.length) {
        timer = setTimeout(() => setQuiet({ lookup, retries: retries + 1 }), QUIET_OWNER_RETRY_MS[retries]);
      } else {
        setResult({ key, holder: null, failed: true });
      }
    };
    void publicAPI.owner({ path: { chain, unit }, signal: controller.signal, deadlineMs: 10_000 })
      .then((body) => {
        if (controller.signal.aborted) return;
        if (body.reason === "unavailable") unavailable();
        else setResult({ key, holder: body, failed: false });
      })
      .catch(unavailable);
    return () => {
      controller.abort();
      if (timer) clearTimeout(timer);
    };
  }, [chain, unit, key, lookup, retries]);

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
        <Button size="small" onClick={() => setAttempt((value) => value + 1)}>
          Retry owner lookup
        </Button>
      )}
    </div>
  );
}
