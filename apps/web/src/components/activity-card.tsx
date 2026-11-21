"use client";

import { assetPath, collectionPath } from "@aggro/types";
import type { ActivityEvent } from "@/lib/catalog-types";
import { ActivityKindBadge, OfferIcon } from "@/components/activity-kind-badge";
import { Badge, badgeIconClass } from "@/components/badge";
import { AssetCard, AssetCardPrice } from "@/components/asset-card";
import { EventAgo } from "@/components/time-ago";
import { VenueBadge } from "@/components/venue-badge";
import { apiMediaUrl, isAssetUnit } from "@/lib/api-media";
import { NativeAssets, NativeListingPrice } from "@/components/native-assets";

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
    quote={event.nativePrice ? <NativeListingPrice price={event.nativePrice} /> : event.amountAssets?.length ? <div className="min-w-0 space-y-1"><p className="text-[11px] text-muted">{rawPeer ? "Raw assets exchanged" : orderTotal ? "Order total" : event.kind === "sale" ? "Sold for" : "Native consideration"}</p><NativeAssets assets={event.amountAssets} />{event.amountLovelace && /^[1-9][0-9]*$/.test(event.amountLovelace) ? <AssetCardPrice label="ADA consideration" amount={event.amountLovelace} chain={event.chain} /> : null}</div> : <AssetCardPrice
      label={unknownPrice ? "Settlement price unavailable" : orderTotal ? "Order total" : event.kind === "sale" ? "Sold for" : event.kind === "list" ? "Listed at" : event.kind === "update-price" ? "Updated to" : event.kind === "unlist" ? "Listing removed" : "Offer amount"}
      amount={event.kind === "unlist" ? undefined : event.amountLovelace}
      previous={event.kind === "update-price" ? event.previousAmountLovelace : undefined}
      chain={event.chain}
      amountTestId="activity-card-amount"
    />}
    metadata={<>{orderTotal && event.members?.length ? <span className="break-words text-[11px] text-muted">{event.members.length} asset {event.members.length === 1 ? "type" : "types"} · {unknownPrice ? "transferred" : "price for the complete order"}</span> : null}<VenueBadge venue={event.venue} chain={event.chain} size="s" />
      <time className="tabular shrink-0 text-[11px] text-muted" dateTime={validDate ? date.toISOString() : undefined}><EventAgo event={event} /></time></>}
  />;
}
