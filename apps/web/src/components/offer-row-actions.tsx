"use client";

import { Check, X, Ban } from "lucide-react";

import { useWalletSession } from "@/components/wallet-session";
import { connectedNetworkError } from "@/lib/listing-access";
import type { ChainId, Venue } from "@aggro/types";
import { VenueBadge } from "@/components/venue-badge";

export function OfferRowActions({
  venue,
  chain,
  onAccept,
  onReject,
  onCancel,
}: {
  venue: Venue;
  chain?: ChainId;
  onAccept?: () => void;
  onReject?: () => void;
  onCancel?: () => void;
}) {
  const networkError = connectedNetworkError(useWalletSession());
  return (
    <span data-testid="offer-row-actions" className="ml-auto flex shrink-0 items-center gap-2">
      {onAccept ? (
        <button type="button" className="btn-up px-3 py-1.5 text-xs" disabled={Boolean(networkError)} title={networkError ?? undefined} onClick={onAccept}>
          <Check className="size-3.5 shrink-0" aria-hidden="true" />Accept
        </button>
      ) : null}
      {onReject ? (
        <button type="button" className="btn-down px-3 py-1.5 text-xs" disabled={Boolean(networkError)} title={networkError ?? undefined} onClick={onReject}>
          <X className="size-3.5 shrink-0" aria-hidden="true" />Reject
        </button>
      ) : null}
      {onCancel ? (
        <button type="button" className="btn-down px-3 py-1.5 text-xs" disabled={Boolean(networkError)} title={networkError ?? undefined} onClick={onCancel}>
          <Ban className="size-3.5 shrink-0" aria-hidden="true" />Cancel
        </button>
      ) : null}
      <VenueBadge venue={venue} chain={chain} />
    </span>
  );
}
