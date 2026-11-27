"use client";

import type { ChainId, Venue } from "@aggro/types";
import {
  CHAIN_LABEL,
  CHAIN_TONE,
  VENUE_LABEL,
  assetKindFromQuantity,
  assetKindLabel,
  chainCurrencySymbol,
  formatTokenAmount,
  parseAssetQuantity,
  resolveChain,
  tokenDecimalsOrDefault,
} from "@aggro/types";
import { Badge, badgeIconClass, type BadgeSize, type BadgeVariant } from "@/components/badge";
import { useChainFilter } from "@/components/chain-filter";
import { useWalletSession } from "@/components/wallet-session";
import { venueBadgeShowsChainStyle } from "@/lib/venue-badge-style";

function chainVariant(chain: ChainId): BadgeVariant {
  return CHAIN_TONE[chain] as BadgeVariant;
}

function ChainCurrencyMark({ chain, size }: { chain: ChainId; size: BadgeSize }) {
  return <span className={`chain-currency-symbol ${badgeIconClass(size)}`} data-chain={chain} aria-hidden="true">{chainCurrencySymbol(chain)}</span>;
}

function useVenueBadgeShowChainStyle(showChainStyle?: boolean): boolean {
  const session = useWalletSession();
  const [filterChain] = useChainFilter();
  if (showChainStyle !== undefined) return showChainStyle;
  return venueBadgeShowsChainStyle(filterChain, session);
}

/** `iconWhenNarrow` leaves only the currency mark when the surrounding `@container` is too narrow for a name beside it. */
export function ChainBadge({ chain, size = "s", iconWhenNarrow = false }: { chain?: ChainId; size?: "s" | "m" | "l"; iconWhenNarrow?: boolean }) {
  const id = resolveChain(chain);
  return (
    <Badge
      data-testid="chain-badge"
      data-chain={id}
      size={size}
      icon={<ChainCurrencyMark chain={id} size={size} />}
      variant={chainVariant(id)}
      title={iconWhenNarrow ? CHAIN_LABEL[id] : undefined}
    >
      {iconWhenNarrow ? <span className="@max-[13rem]:sr-only">{CHAIN_LABEL[id]}</span> : CHAIN_LABEL[id]}
    </Badge>
  );
}

export function VenueBadge({
  venue,
  chain,
  size = "s",
  showChainStyle,
}: {
  venue: Venue;
  chain?: ChainId;
  size?: "s" | "m" | "l";
  showChainStyle?: boolean;
}) {
  const id = resolveChain(chain);
  const styled = useVenueBadgeShowChainStyle(showChainStyle);
  return (
    <Badge
      data-testid="venue-badge"
      data-venue={venue}
      data-chain={id}
      data-chain-styled={styled ? "true" : "false"}
      size={size}
      icon={styled ? <ChainCurrencyMark chain={id} size={size} /> : undefined}
      variant={styled ? chainVariant(id) : "default"}
    >
      {VENUE_LABEL[venue]}
    </Badge>
  );
}

export function AssetKindBadge({
  quantity,
  decimals,
  size = "s",
  truncate = false,
}: {
  quantity?: string;
  decimals?: number;
  size?: "s" | "m" | "l";
  truncate?: boolean;
}) {
  const kind = assetKindFromQuantity(quantity);
  if (kind === "nft") return null;
  const qty = parseAssetQuantity(quantity);
  const formatted =
    kind === "token" ? formatTokenAmount(qty, tokenDecimalsOrDefault(decimals)) : undefined;
  const label = kind === "token" && formatted ? `${assetKindLabel(kind)} • ${formatted}` : assetKindLabel(kind);
  return (
    <Badge
      data-testid="asset-kind-badge"
      data-kind={kind}
      size={size}
      title={formatted ? `Quantity ${formatted}` : truncate ? label : undefined}
    >
      {truncate ? <span className="min-w-0 truncate">{label}</span> : label}
    </Badge>
  );
}

export function ListingBadges({
  venue,
  quantity,
  decimals,
  chain,
  stacked = false,
  size = "s",
  showChainStyle,
}: {
  venue: Venue;
  quantity?: string;
  decimals?: number;
  chain?: ChainId;
  stacked?: boolean;
  size?: "s" | "m" | "l";
  showChainStyle?: boolean;
}) {
  return (
    <div
      className={stacked ? "flex flex-col items-end gap-1.5" : "badge-row gap-1.5"}
      data-testid="listing-badges"
      data-stacked={stacked ? "true" : undefined}
    >
      <VenueBadge venue={venue} chain={chain} size={size} showChainStyle={showChainStyle} />
      <AssetKindBadge quantity={quantity} decimals={decimals} size={size} />
    </div>
  );
}

export { venueBadgeShowsChainStyle };
