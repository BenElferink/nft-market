"use client";

import { useMemo, useState } from "react";
import type { Listing, Offer } from "@aggro/types";
import { listingHasAsk, marketOrderCan, sourceOfferCompatibility } from "@aggro/types";
import {
  acceptOfferIntent,
  cancelOfferIntent,
  formatAda,
  rejectOfferIntent,
  type SaleRoyalty,
} from "@aggro/tx";
import { listingAccessForSession } from "@/lib/listing-access";
import { assetOwnerAddress } from "@/lib/asset-owner";
import { offerFillPayoutAddress, sessionCanFillOffer } from "@/lib/offer-fill";
import { sessionHoldsUnit } from "@/lib/wallet-balance";
import { isAggroFeeReceiptUnit } from "@/lib/fee-receipts";
import { controlsPayment, sessionIdentity } from "@/lib/cardano-address";
import { offersForAsset } from "@/lib/offers";
import {CnftEscrowBatchActions} from "./cnft-escrow-batch-actions";
import { OfferForm } from "@/components/offer-form";
import { TxConfirmDrawer } from "@/components/tx-confirm-drawer";
import { TruncatedAddress } from "@/components/truncated-address";
import { OfferRowActions } from "@/components/offer-row-actions";
import { useWalletSession } from "@/components/wallet-session";
import { NativeAssets } from "@/components/native-assets";

type OfferAction = "accept" | "reject" | "cancel";

function aggroAsk(listing?: Listing): Listing | undefined {
  if (!listing || listing.venue !== "aggro") return undefined;
  if (!listing.seller || listing.priceLovelace === "0") return undefined;
  return listing;
}

function confirmLabel(action: OfferAction): string {
  if (action === "accept") return "Confirm accept";
  if (action === "reject") return "Confirm reject";
  return "Confirm cancel";
}

export function AssetOffers({
  listing,
  offers,
  royalty,
  existingOnly = false,
}: {
  listing: Listing;
  offers: Offer[];
  royalty?: SaleRoyalty;
  /** A raw target's requested quantity is not evidence for a new NFT offer. */
  existingOnly?: boolean;
}) {
  const session = useWalletSession();
  const identity = sessionIdentity(session);
  const access = listingAccessForSession(listing, session);
  const holdsAsset = sessionHoldsUnit(session.heldUnits, listing.asset.unit);
  const canFill = !isAggroFeeReceiptUnit(listing.asset.unit) && sessionCanFillOffer({
    identity,
    connectedChain: session.connectedChain,
    chain: listing.chain,
    listingSeller: listing.seller,
    holdsAsset,
  });
  const ownerAddress = canFill
    ? offerFillPayoutAddress({ identity, listingSeller: listing.seller, holdsAsset })
    : assetOwnerAddress(listing);
  const rows = useMemo(
    () => offersForAsset(offers, listing.asset),
    [offers, listing.asset],
  );
  const source = !holdsAsset && listingHasAsk(listing) && access.canUnlist ? listing : undefined;
  const [pending, setPending] = useState<{ action: OfferAction; offer: Offer; source?: Listing; assetUnit?: string; sellerAddress?: string } | null>(null);
  const intent = pending
    ? pending.action === "accept"
      ? acceptOfferIntent(pending.offer, {
          sellerAddress: pending.sellerAddress ?? ownerAddress,
          royalty,
          listing: pending.source,
          assetUnit: pending.assetUnit ?? listing.asset.unit,
        })
      : pending.action === "reject"
        ? rejectOfferIntent(pending.offer, { listing: aggroAsk(listing) })
        : cancelOfferIntent(pending.offer)
    : null;

  return (
    <section className="space-y-4" data-testid="asset-offers">
      <div>
        <h2 className="text-sm font-semibold tracking-tight">Offers</h2>
      </div>
      {!existingOnly && access.showOffer && !canFill ? (
        <OfferForm
          policyId={listing.asset.policyId}
          assetName={listing.asset.assetName}
          assetLabel={listing.name}
          ownerAddress={ownerAddress}
          sellerAddress={ownerAddress}
          royalty={royalty}
          quantity={listing.asset.quantity}
          chain={listing.chain}
          disabled={!access.canOffer}
          disabledReason={access.offerDisabledReason}
        />
      ) : null}
      <CnftEscrowBatchActions offers={rows}/>
      {rows.length === 0 ? (
        <p className="text-sm text-muted">No offers on this asset yet.</p>
      ) : (
        <ul className="space-y-2">
          {rows.map((offer) => {
            const isOfferor = controlsPayment(identity, offer.offeror);
            const aggroBid = offer.venue === "aggro";
            const compatibility = sourceOfferCompatibility(!holdsAsset && listingHasAsk(listing) ? listing : undefined, offer);
            const canAccept = marketOrderCan(offer, "acceptOffer") && canFill && !isOfferor && (holdsAsset || Boolean(source)) && compatibility.compatible;
            return (
              <li
                key={offer.projectionId ?? offer.id}
                data-testid="asset-offer"
                className="glass flex flex-wrap items-center justify-between gap-2 rounded-2xl px-4 py-3 text-sm"
              >
                <div className="flex min-w-0 flex-wrap items-baseline gap-2">
                  <span>{formatAda(offer.amountLovelace, offer.chain ?? listing.chain)}</span>
                  {offer.amountAssets ? <NativeAssets assets={offer.amountAssets} label="Native offer proceeds" /> : null}
                  <TruncatedAddress address={offer.offeror} />
                </div>
                <OfferRowActions
                  offer={offer}
                  target={listing}
                  venue={offer.venue}
                  chain={offer.chain ?? listing.chain}
                  onAccept={
                    canAccept ? () => setPending({ action: "accept", offer, source, assetUnit: listing.asset.unit, sellerAddress: ownerAddress }) : undefined
                  }
                  onReject={
                    aggroBid && canFill && (holdsAsset || listing.venue === "aggro") ? () => setPending({ action: "reject", offer }) : undefined
                  }
                  onCancel={
                    marketOrderCan(offer, "cancelOffer") && isOfferor
                      ? () => setPending({ action: "cancel", offer })
                      : undefined
                  }
                />
                {canFill && !holdsAsset && !isOfferor && !compatibility.compatible ? <p data-testid="offer-source-unavailable" className="basis-full break-words text-xs text-muted">{compatibility.reason}{marketOrderCan(offer, "acceptOffer") ? " For a supported recovery, return the NFT to your wallet first, then open a new offer review if the offer still applies. Each transaction needs your confirmation." : ""}</p> : null}
              </li>
            );
          })}
        </ul>
      )}
      <TxConfirmDrawer
        open={pending !== null}
        onClose={() => setPending(null)}
        intent={intent}
        confirmLabel={pending ? confirmLabel(pending.action) : "Confirm"}
      />
    </section>
  );
}
