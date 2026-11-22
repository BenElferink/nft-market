"use client";

import { useEffect, useState } from "react";
import type { ProtocolTip } from "@/lib/protocol";
import { publicAPI } from "@/lib/public-api";

export const TIP_POLL_MS = 60_000;

/**
 * The server-rendered tip, replaced by a browser read once a minute while the tab is
 * visible. A failed read keeps the last values and reports the failure until one succeeds.
 */
export function useLiveTip({ initial, chain, network, loadedAt }: { initial: ProtocolTip; chain: string; network: string; loadedAt: number }): { tip: ProtocolTip; failed: boolean } {
  const [polled, setPolled] = useState({ initial, tip: initial, failed: false });

  useEffect(() => {
    const controller = new AbortController();
    let timer: ReturnType<typeof setTimeout> | undefined;
    // A page restored from the router cache can be older than a minute; a browser clock behind the server's must not delay a poll.
    let nextAt = Math.min(loadedAt, Date.now()) + TIP_POLL_MS;

    function schedule() {
      clearTimeout(timer);
      if (document.hidden) return;
      timer = setTimeout(() => void poll(), Math.max(0, nextAt - Date.now()));
    }

    async function poll() {
      nextAt = Date.now() + TIP_POLL_MS;
      schedule();
      try {
        const overview = await publicAPI.protocolOverview({ signal: controller.signal });
        const match = overview.chains.find(row => row.chain === chain && row.network === network);
        if (!match) throw new Error("The protocol overview omitted this chain.");
        if (!controller.signal.aborted) setPolled({ initial, tip: match.tip, failed: false });
      } catch {
        if (!controller.signal.aborted) setPolled(last => ({ initial, tip: last.initial === initial ? last.tip : initial, failed: true }));
      }
    }

    schedule();
    document.addEventListener("visibilitychange", schedule);
    return () => {
      controller.abort();
      clearTimeout(timer);
      document.removeEventListener("visibilitychange", schedule);
    };
  }, [initial, chain, network, loadedAt]);

  // A newer server render wins over anything polled against the previous one.
  return polled.initial === initial ? polled : { tip: initial, failed: false };
}
