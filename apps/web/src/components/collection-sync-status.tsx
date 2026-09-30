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

function syncStatusTooltip(input: {
  status: string;
  assetsComplete?: boolean;
  syncStatus?: CollectionRecord["syncStatus"];
  lastSyncText: string;
}): string {
  const lines: string[] = [];
  if (input.syncStatus === "queued" || input.syncStatus === "processing") {
    lines.push(
      "Manual re-sync in progress: chain catalog refresh, then market listings, offers, and sales for this policy.",
    );
  } else if (input.assetsComplete === true) {
    lines.push(
      "Chain indexer: catalog complete (all assets indexed for this policy).",
    );
    if (input.lastSyncText) {
      lines.push(
        `Last full sync (chain catalog + market): ${input.lastSyncText}.`,
      );
    } else {
      lines.push(
        "Market indexer: floor, bids, and volume update on each full re-sync.",
      );
    }
  } else {
    lines.push(
      "Chain indexer: catalog still indexing assets under this policy.",
    );
  }
  lines.push("Re-sync runs chain catalog and market replay for this policy only.");
  return lines.join(" ");
}

function resyncButtonTooltip(canResync: boolean, syncStatus?: CollectionRecord["syncStatus"]): string {
  if (canResync) {
    return "Re-sync this collection (chain catalog + market listings, offers, and sales)";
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
  const [pending, setPending] = useState(false);
  const busy = syncBusy({ syncStatus }) || pending;
  const canResync = assetsComplete === true && !busy;
  const lastSyncMs = lastSyncedAt ? Date.parse(lastSyncedAt) : NaN;
  const lastSyncText = Number.isFinite(lastSyncMs) ? formatAgo(lastSyncMs) : "";
  const status = syncLabel({ assetsComplete, syncStatus });
  const tooltip = syncStatusTooltip({ status, assetsComplete, syncStatus, lastSyncText });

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
      className="inline-flex min-w-0 max-w-full items-center gap-1 whitespace-nowrap"
    >
      <span
        className={`min-w-0 truncate ${canResync ? "text-up" : "text-down"}`}
        title={tooltip}
      >
        {status}
      </span>
      <button
        type="button"
        className="btn-ghost shrink-0 rounded-md p-1 disabled:opacity-40"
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
