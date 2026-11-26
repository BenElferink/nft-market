"use client";

import { publicAPI } from "@/lib/public-api";
import { useRouter } from "next/navigation";
import { useState } from "react";
import type { ChainId, CollectionRecord } from "@aggro/types";
import { formatAgo } from "@aggro/tx";
import { ResyncGlyph } from "@/components/brand-marks";
import { useLiveText } from "@/lib/live-clock";
import { useWalletSession } from "@/components/wallet-session";
import { collectionResyncMessage } from "@/lib/collection-messages";

function syncBusy(collection: Pick<CollectionRecord, "syncStatus">): boolean {
  return (
    collection.syncStatus === "queued" || collection.syncStatus === "processing"
  );
}

function syncLabel(
  collection: Pick<CollectionRecord, "assetsComplete" | "syncStatus">,
): string {
  if (collection.syncStatus === "queued") return "Queued";
  if (collection.syncStatus === "processing") return "Syncing";
  if (collection.assetsComplete === true) return "Complete";
  return "Indexing";
}

function syncStatusTooltip(input: {
  status: string;
  assetsComplete?: boolean;
  syncStatus?: CollectionRecord["syncStatus"];
  lastSyncText: string;
}): string {
  const lines: string[] = [];
  if (input.syncStatus === "queued" || input.syncStatus === "processing") {
    lines.push(
      "Manual re-sync in progress: catalog and market history refresh for this policy.",
    );
  } else if (input.assetsComplete === true) {
    lines.push(
      "Chain indexer: catalog complete (all assets indexed for this policy).",
    );
    if (input.lastSyncText) {
      lines.push(`Last catalog re-sync: ${input.lastSyncText}.`);
    }
  } else {
    lines.push(
      "Chain indexer: catalog still indexing assets under this policy.",
    );
  }
  lines.push("Re-sync marks the catalog incomplete and refreshes catalog plus listing/offer history for this policy.");
  return lines.join(" ");
}

function resyncButtonTooltip(canResync: boolean, syncStatus?: CollectionRecord["syncStatus"]): string {
  if (canResync) {
    return "Re-sync this collection (refresh catalog and market history)";
  }
  if (syncStatus === "queued" || syncStatus === "processing") {
    return "Re-sync already in progress for this collection";
  }
  return "Re-sync available after the initial catalog sync completes";
}

export function CollectionSyncStatus({
  policyId,
  chain,
  assetsComplete,
  syncStatus,
  lastSyncedAt,
}: {
  policyId: string;
  chain: ChainId;
  assetsComplete?: boolean;
  syncStatus?: CollectionRecord["syncStatus"];
  lastSyncedAt?: string;
}) {
  const router = useRouter();
  const session = useWalletSession();
  const [pending, setPending] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const busy = syncBusy({ syncStatus }) || pending;
  const canResync = assetsComplete === true && !busy;
  const lastSyncMs = lastSyncedAt ? Date.parse(lastSyncedAt) : NaN;
  const lastSyncText = useLiveText(now => (Number.isFinite(lastSyncMs) ? formatAgo(lastSyncMs, now) : ""));
  const status = syncLabel({ assetsComplete, syncStatus });
  const tooltip = syncStatusTooltip({ status, assetsComplete, syncStatus, lastSyncText });

  async function resync(): Promise<void> {
    if (!canResync) return;
    setPending(true);
    setError(null);
    try {
      const timestamp = Date.now();
      const proof = await session.signPayload(collectionResyncMessage(chain, policyId, timestamp));
      await publicAPI.resync({ path: { chain, policy: policyId }, body: { ...proof, timestamp } });
      router.refresh();
    } catch (signError) {
      setError(signError instanceof Error ? signError.message : "Re-sync failed");
    } finally {
      setPending(false);
    }
  }

  return (
    <span
      data-testid="collection-sync"
      data-complete={canResync ? "true" : "false"}
      data-busy={busy ? "true" : "false"}
      className="inline-flex min-w-0 max-w-full items-center gap-1 whitespace-nowrap"
    >
      <span
        className={`min-w-0 truncate ${canResync ? "text-up" : "text-muted"}`}
        title={tooltip}
      >
        {status}
        {error ? <span className="sr-only">{error}</span> : null}
      </span>
      <button
        type="button"
        className="btn-ghost btn-inline shrink-0 p-1 disabled:opacity-40"
        aria-label="Re-sync collection"
        title={resyncButtonTooltip(canResync, syncStatus)}
        data-testid="collection-resync"
        disabled={!canResync}
        onClick={() => {
          void resync();
        }}
      >
        <ResyncGlyph className="h-3.5 w-3.5" />
      </button>
    </span>
  );
}
