"use client";

import { assetPath, collectionPath } from "@aggro/types";
import type { ActivityEvent } from "@/lib/catalog-types";
import { ActivityKindBadge, OfferIcon } from "@/components/activity-kind-badge";
import { Badge, badgeIconClass } from "@/components/badge";
import { AssetCard, AssetCardPrice } from "@/components/asset-card";
import { EventAgo } from "@/components/time-ago";
import { VenueBadge } from "@/components/venue-badge";
import { apiMediaUrl, isAssetUnit } from "@/lib/api-media";
import { nativeSummary } from "@/components/native-assets";

export function ActivityCard({ event }: { event: ActivityEvent }) {
  const collectionOffer = event.offerKind === "collection";
  const title = (collectionOffer ? event.collectionTitle : event.title) || (collectionOffer ? "Collection offer" : "Unnamed asset");
  // A collection offer shows the collection logo through its catalogue unit.
  const logoUnit = collectionOffer && isAssetUnit(event.collectionLogoUnit) ? event.collectionLogoUnit : undefined;
  const href = collectionOffer
    ? event.policyId ? collectionPath(event.policyId, event.chain) : undefined
    : event.unit ? assetPath(event.unit, event.chain) : undefined;
  const date = new Date(event.at);
  const validDate = Number.isFinite(date.getTime());
  const orderTotal = event.priceScope === "order";
  const rawPeer = Boolean(event.targetSourceOrder);
  const unknownPrice = event.kind === "accept" && !event.amountLovelace && !event.amountAssets?.length;
  const summary = nativeSummary({ nativePrice: event.nativePrice, assets: event.amountAssets, lovelace: event.amountLovelace, chain: event.chain });
  const label = unknownPrice ? "Settlement price unavailable"
    : event.amountAssets?.length && rawPeer ? "Raw assets exchanged"
    : orderTotal ? "Order total"
    : event.kind === "sale" ? "Sold for"
    : event.amountAssets?.length ? "Native consideration"
    : event.kind === "list" ? "Listed at" : event.kind === "update-price" ? "Updated to" : event.kind === "unlist" ? "Listing removed" : "Offer amount";
  return <AssetCard
    href={href}
    linkWholeCard
    title={title}
    mediaSeed={event.unit || event.policyId || event.id}
    image={logoUnit ? apiMediaUrl(logoUnit, "thumb256") : event.image}
    unit={collectionOffer ? undefined : event.unit}
    mediaKind={collectionOffer ? "logo" : "token"}
    data-testid="activity-card"
    data-event-id={event.id}
    badge={<ActivityKindBadge kind={event.kind} size="s" data-testid="activity-card-kind" />}
    subtitle={collectionOffer
      ? <Badge size="s" variant="accent" className="max-w-full" data-testid="activity-card-offer-scope" icon={<OfferIcon className={badgeIconClass("s")} />}>Collection offer</Badge>
      : <p className="truncate" title={event.collectionTitle}>{event.collectionTitle || "Recorded activity"}</p>}
    aside={<VenueBadge venue={event.venue} chain={event.chain} size="s" />}
    quote={<>
      <AssetCardPrice
        label={label}
        age={<time className="tabular" dateTime={validDate ? date.toISOString() : undefined}><EventAgo event={event} /></time>}
        amount={event.kind === "unlist" ? null : event.amountLovelace}
        summary={event.kind === "unlist" ? undefined : summary}
        previous={event.kind === "update-price" ? event.previousAmountLovelace : undefined}
        chain={event.chain}
        amountTestId="activity-card-amount"
      />
      {orderTotal && event.members?.length ? <p className="break-words text-[11px] text-muted">{event.members.length} asset {event.members.length === 1 ? "type" : "types"} · {unknownPrice ? "transferred" : "price for the complete order"}</p> : null}
    </>}
  />;
}
