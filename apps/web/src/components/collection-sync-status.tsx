"use client";

import { useRouter } from "next/navigation";
import { useState } from "react";
import type { ChainId, CollectionRecord } from "@aggro/types";
import { formatAgo } from "@aggro/tx";
import { ResyncGlyph } from "@/components/brand-marks";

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
  const [pending, setPending] = useState(false);
  const busy = syncBusy({ syncStatus }) || pending;
  const canResync = assetsComplete && !busy;
  const lastSyncMs = lastSyncedAt ? Date.parse(lastSyncedAt) : NaN;
  const lastSyncText = Number.isFinite(lastSyncMs) ? formatAgo(lastSyncMs) : "";
  const status = syncLabel({ assetsComplete, syncStatus });

  async function resync(): Promise<void> {
    if (!canResync) return;
    setPending(true);
    try {
      const response = await fetch(
        `/api/collections/${chain}/${policyId}/resync`,
        {
          method: "POST",
        },
      );
      if (!response.ok) {
        const body = (await response.json().catch(() => null)) as {
          error?: string;
        } | null;
        console.warn(
          "collection resync failed",
          body?.error ?? response.status,
        );
      }
      router.refresh();
    } finally {
      setPending(false);
    }
  }

  return (
    <span
      data-testid="collection-sync"
      data-complete={canResync ? "true" : "false"}
      data-busy={busy ? "true" : "false"}
      className="inline-flex min-w-0 items-center gap-1.5 overflow-hidden whitespace-nowrap"
    >
      <span
        className="truncate"
        title={lastSyncText ? `Last sync ${lastSyncText}` : status}
      >
        <span className={canResync ? "text-up" : "text-down"}>{status}</span>
        {lastSyncText && <span className="text-muted"> • {lastSyncText}</span>}
      </span>
      <button
        type="button"
        className="btn-ghost shrink-0 rounded-md p-1 disabled:opacity-40"
        aria-label="Re-sync collection"
        title="Re-sync collection"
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
