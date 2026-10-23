"use client";

import { Check, X, Ban } from "lucide-react";
import { isValueOffer, isTokenRiotCompleteOffer, isTokenRiotRawPeerOffer } from "@aggro/tx";
import { TokenRiotRawPeerActions } from "./tokenriot-raw-peer-actions";
import { JpgPairedValueActions } from "./jpg-paired-value-actions";
import { ValueOfferActions } from "./value-offer-actions";
import { TokenRiotCompleteOfferActions } from "./tokenriot-complete-offer-actions";

import { useWalletSession } from "@/components/wallet-session";
import { connectedNetworkError } from "@/lib/listing-access";
import type { ChainId, Venue, Offer, Listing } from "@aggro/types";
import { VenueBadge } from "@/components/venue-badge";

import { CnftValueActions,isCnftValueOrder } from "./cnft-value-actions";

export function OfferRowActions({
  venue,
  chain,
  offer,
  target,
  onAccept,
  onReject,
  onCancel,
}: {
  venue: Venue;
  offer?: Offer;
  target?: Listing;
  chain?: ChainId;
  onAccept?: () => void;
  onReject?: () => void;
  onCancel?: () => void;
}) {
  const networkError = connectedNetworkError(useWalletSession());
  if (offer && isCnftValueOrder(offer)) return <CnftValueActions order={offer}/>;
  if (offer && isTokenRiotRawPeerOffer(offer)) return <TokenRiotRawPeerActions offer={offer}/>;
  if (offer && isTokenRiotCompleteOffer(offer)) return <TokenRiotCompleteOfferActions offer={offer} target={target} />;
  if (offer && isValueOffer(offer)) return <><ValueOfferActions offer={offer} /><JpgPairedValueActions offer={offer} target={target} /></>;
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
