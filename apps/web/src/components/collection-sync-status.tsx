"use client";

import { useRouter } from "next/navigation";
import { useState } from "react";
import type { ChainId, CollectionRecord } from "@aggro/types";
import { formatAgo } from "@aggro/tx";
import { ResyncGlyph } from "@/components/brand-marks";
import { useWalletSession } from "@/components/wallet-session";
import { collectionResyncMessage } from "@/lib/cip30-sign";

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
      "Manual re-sync in progress: chain catalog refresh for this policy.",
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
  lines.push("Re-sync marks the catalog incomplete and reruns chain policy sync for this policy only.");
  return lines.join(" ");
}

function resyncButtonTooltip(canResync: boolean, syncStatus?: CollectionRecord["syncStatus"]): string {
  if (canResync) {
    return "Re-sync this collection (chain catalog only — marks incomplete and reruns policy sync)";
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
  const lastSyncText = Number.isFinite(lastSyncMs) ? formatAgo(lastSyncMs) : "";
  const status = syncLabel({ assetsComplete, syncStatus });
  const tooltip = syncStatusTooltip({ status, assetsComplete, syncStatus, lastSyncText });

  async function resync(): Promise<void> {
    if (!canResync) return;
    setPending(true);
    setError(null);
    try {
      const proof = await session.signPayload(collectionResyncMessage(chain, policyId));
      const response = await fetch(
        `/api/collections/${chain}/${policyId}/resync`,
        {
          method: "POST",
          headers: { "content-type": "application/json" },
          body: JSON.stringify(proof),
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
        setError(body?.error ?? "Re-sync failed");
        return;
      }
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
        className={`min-w-0 truncate ${canResync ? "text-up" : "text-down"}`}
        title={tooltip}
      >
        {status}
        {error ? <span className="sr-only">{error}</span> : null}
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
