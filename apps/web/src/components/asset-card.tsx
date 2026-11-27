"use client";

import type { HTMLAttributes, ReactNode } from "react";
import Link from "next/link";
import { chainCurrencySymbol, formatTokenAmount, type ChainId } from "@aggro/types";
import type { ArtKind } from "@/lib/art";
import { NftMedia } from "@/components/nft-media";

type AssetCardProps = Omit<HTMLAttributes<HTMLElement>, "title" | "children"> & {
  title: string;
  href?: string;
  mediaSeed: string;
  image?: string;
  /** Catalogue unit for API-served thumbnails. */
  unit?: string;
  mediaKind?: ArtKind;
  sizes?: string;
  badge?: ReactNode;
  cornerBadge?: ReactNode;
  subtitle?: ReactNode;
  /** Sits to the right of the title and subtitle; wraps below them when a narrow card has no room. */
  aside?: ReactNode;
  quote?: ReactNode;
  metadata?: ReactNode;
} & (
  | { linkWholeCard: true; actions?: never }
  | { linkWholeCard?: false; actions?: ReactNode }
);

/** Shared asset presentation; callers retain history, eligibility, and action logic. */
export function AssetCard({
  title,
  href,
  mediaSeed,
  image,
  unit,
  mediaKind = "token",
  sizes = "(max-width: 639px) 50vw, (max-width: 1023px) 33vw, 25vw",
  badge,
  cornerBadge,
  subtitle,
  aside,
  quote,
  metadata,
  actions,
  linkWholeCard = false,
  className = "",
  ...attributes
}: AssetCardProps) {
  const media = <div className="relative aspect-square">
    <NftMedia seed={mediaSeed} name={title} image={image} unit={unit} kind={mediaKind} compact={false} sizes={sizes} />
    {badge || cornerBadge ? <div className="badge-row absolute inset-x-2 top-2 z-10 items-start justify-between gap-1.5" data-testid="asset-card-badges">
      {badge ? <span className={`min-w-0 shrink-0 ${cornerBadge ? "max-w-[75%]" : "max-w-full"}`}>{badge}</span> : null}
      {cornerBadge ? <span className="ml-auto flex min-w-0 flex-1 justify-end">{cornerBadge}</span> : null}
    </div> : null}
  </div>;
  const titleClass = "block truncate text-sm font-semibold tracking-tight";
  const content = <>
    {href && !linkWholeCard ? <Link href={href} className="block" aria-label={`View ${title}`}>{media}</Link> : media}
    <div className="flex min-w-0 flex-1 flex-col gap-2 p-3">
      <div className="@container flex min-w-0 flex-wrap items-center gap-2">
        <div className="min-w-0 grow basis-24">
          {href && !linkWholeCard ? <Link href={href} className={titleClass} title={title}>{title}</Link>
            : <p className={titleClass} title={title}>{title}</p>}
          {subtitle != null ? <div className="min-w-0 text-xs text-muted">{subtitle}</div> : null}
        </div>
        {aside != null ? <div className="shrink-0">{aside}</div> : null}
      </div>
      {quote != null ? <div className="mt-auto min-w-0 empty:hidden">{quote}</div> : null}
      {metadata != null ? <div className="badge-row justify-between gap-1.5 pt-1">{metadata}</div> : null}
      {actions != null ? <div className="min-w-0">{actions}</div> : null}
    </div>
  </>;
  const classes = `asset-card card-hover group glass market-card flex h-full min-w-0 flex-col overflow-hidden rounded-2xl ${className}`;
  return href && linkWholeCard ? <Link {...attributes} href={href} className={classes} data-asset-card="true">{content}</Link>
    : <article {...attributes} className={classes} data-asset-card="true">{content}</article>;
}

/** Card quotes keep integer-string precision rather than shortening large amounts. */
export function AssetCardPrice({ label, amount, summary, previous, chain, amountTestId }: {
  label: ReactNode;
  amount?: string;
  /** Wording that replaces the amount, kept to one line. */
  summary?: string;
  previous?: string;
  chain?: ChainId;
  amountTestId?: string;
}) {
  const display = (raw?: string) => raw && /^\d+$/.test(raw) ? `${chainCurrencySymbol(chain)}${formatTokenAmount(raw, 6)}` : undefined;
  const old = display(previous);
  return <>
    <p className="text-[11px] text-muted">{label}</p>
    <div className="flex min-w-0 flex-wrap items-baseline gap-x-2 gap-y-0.5 tabular">
      <p className={`text-sm font-semibold tabular ${summary ? "min-w-0 max-w-full truncate" : "break-all"}`} title={summary} data-testid={amountTestId}>{summary ?? (display(amount) || "—")}</p>
      {old ? <span className="break-all text-xs text-muted"><span className="sr-only">Previously </span><s>{old}</s></span> : null}
    </div>
  </>;
}
