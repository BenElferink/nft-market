"use client";

import Link from "next/link";
import { formatAgo } from "@aggro/tx";
import { assetPath, chainCurrencySymbol, collectionPath, formatTokenAmount } from "@aggro/types";
import type { ActivityEvent } from "@/lib/catalog-types";
import { Badge, type BadgeVariant } from "@/components/badge";
import { NftMedia } from "@/components/nft-media";
import { VenueBadge } from "@/components/venue-badge";

const EVENT_META: Record<ActivityEvent["kind"], { label: string; variant: BadgeVariant }> = {
  list: { label: "Listed", variant: "cardano" },
  sale: { label: "Sold", variant: "up" },
  "update-price": { label: "Price updated", variant: "accent" },
  unlist: { label: "Unlisted", variant: "down" },
  bid: { label: "Offer placed", variant: "accent" },
  accept: { label: "Offer accepted", variant: "up" },
  reject: { label: "Offer rejected", variant: "down" },
  cancel: { label: "Offer cancelled", variant: "default" },
};

export function ActivityCard({ event }: { event: ActivityEvent }) {
  const meta = EVENT_META[event.kind];
  const collectionOffer = event.offerKind === "collection";
  const title = (collectionOffer ? event.collectionTitle : event.title) || (collectionOffer ? "Collection offer" : "Unnamed asset");
  const href = collectionOffer
    ? event.policyId ? collectionPath(event.policyId, event.chain) : undefined
    : event.unit ? assetPath(event.unit, event.chain) : undefined;
  const formatAmount = (raw: string) => `${chainCurrencySymbol(event.chain)}${formatTokenAmount(raw, 6)}`;
  const amount = event.amountLovelace && /^\d+$/.test(event.amountLovelace) && event.kind !== "unlist" ? formatAmount(event.amountLovelace) : undefined;
  const previous = event.kind === "update-price" && event.previousAmountLovelace && /^\d+$/.test(event.previousAmountLovelace) ? formatAmount(event.previousAmountLovelace) : undefined;
  const date = new Date(event.at);
  const validDate = Number.isFinite(date.getTime());
  const className = "card-hover group glass market-card flex h-full min-w-0 flex-col overflow-hidden rounded-2xl";
  const content = <>
    <div className="relative aspect-square">
      <NftMedia seed={event.unit || event.policyId || event.id} name={title} image={event.image} kind={collectionOffer ? "logo" : "token"} compact={false} sizes="(max-width: 639px) 50vw, (max-width: 1023px) 33vw, 25vw" />
      <span className="absolute left-2 top-2 z-10 max-w-[calc(100%-1rem)]">
        <Badge size="s" variant={meta.variant} data-testid="activity-card-kind">{meta.label}</Badge>
      </span>
    </div>
    <div className="flex flex-1 flex-col gap-2 p-3">
      <div className="min-w-0">
        <p className="truncate text-sm font-semibold tracking-tight" title={title}>{title}</p>
        <p className="truncate text-xs text-muted">{collectionOffer ? "Collection offer" : event.collectionTitle || "Recorded activity"}</p>
      </div>
      <div className="mt-auto min-w-0">
        <p className="text-[11px] text-muted">{event.kind === "sale" ? "Sold for" : event.kind === "list" ? "Listed at" : event.kind === "update-price" ? "Updated to" : event.kind === "unlist" ? "Listing removed" : "Offer amount"}</p>
        <div className="flex min-w-0 flex-wrap items-baseline gap-x-2 gap-y-0.5 tabular">
          <p className="break-all text-sm font-semibold" data-testid="activity-card-amount">{amount || "—"}</p>
          {previous ? <span className="break-all text-xs text-muted"><span className="sr-only">Previously </span><s>{previous}</s></span> : null}
        </div>
      </div>
      <div className="flex flex-wrap items-center justify-between gap-1.5 pt-1">
        <VenueBadge venue={event.venue} chain={event.chain} size="s" />
        <time className="text-[11px] text-muted" dateTime={validDate ? date.toISOString() : undefined} suppressHydrationWarning>{validDate ? formatAgo(event.at) : event.ago}</time>
      </div>
    </div>
  </>;
  return href ? <Link href={href} className={className} data-testid="activity-card" data-event-id={event.id}>{content}</Link>
    : <article className={className} data-testid="activity-card" data-event-id={event.id}>{content}</article>;
}
