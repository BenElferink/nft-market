import type { ChainId, Venue } from "@aggro/types";
import {
  CHAIN_LABEL,
  CHAIN_TONE,
  VENUE_LABEL,
  assetKindFromQuantity,
  assetKindLabel,
  formatTokenAmount,
  parseAssetQuantity,
  resolveChain,
  tokenDecimalsOrDefault,
} from "@aggro/types";
import { Badge, badgeIconClass, type BadgeVariant } from "@/components/badge";
import { ChainMark } from "@/components/brand-marks";

function chainVariant(chain: ChainId): BadgeVariant {
  return CHAIN_TONE[chain] as BadgeVariant;
}

export function ChainBadge({ chain, size = "s" }: { chain?: ChainId; size?: "s" | "m" | "l" }) {
  const id = resolveChain(chain);
  return (
    <Badge
      data-testid="chain-badge"
      data-chain={id}
      size={size}
      variant={chainVariant(id)}
    >
      <ChainMark chain={id} className={badgeIconClass(size)} />
      {CHAIN_LABEL[id]}
    </Badge>
  );
}

export function VenueBadge({
  venue,
  chain,
  size = "s",
}: {
  venue: Venue;
  chain?: ChainId;
  size?: "s" | "m" | "l";
}) {
  const id = resolveChain(chain);
  return (
    <Badge
      data-testid="venue-badge"
      data-venue={venue}
      data-chain={id}
      size={size}
      variant={chainVariant(id)}
    >
      <ChainMark chain={id} className={badgeIconClass(size)} />
      {VENUE_LABEL[venue]}
    </Badge>
  );
}

export function AssetKindBadge({
  quantity,
  decimals,
  size = "s",
}: {
  quantity?: string;
  decimals?: number;
  size?: "s" | "m" | "l";
}) {
  const kind = assetKindFromQuantity(quantity);
  if (kind === "nft") return null;
  const qty = parseAssetQuantity(quantity);
  const formatted =
    kind === "token" ? formatTokenAmount(qty, tokenDecimalsOrDefault(decimals)) : undefined;
  return (
    <Badge
      data-testid="asset-kind-badge"
      data-kind={kind}
      size={size}
      title={formatted ? `Quantity ${formatted}` : undefined}
    >
      {kind === "token" && formatted ? `${assetKindLabel(kind)} • ${formatted}` : assetKindLabel(kind)}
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
}: {
  venue: Venue;
  quantity?: string;
  decimals?: number;
  chain?: ChainId;
  stacked?: boolean;
  size?: "s" | "m" | "l";
}) {
  return (
    <div
      className={stacked ? "flex flex-col items-end gap-1.5" : "flex flex-wrap gap-1.5"}
      data-testid="listing-badges"
      data-stacked={stacked ? "true" : undefined}
    >
      <VenueBadge venue={venue} chain={chain} size={size} />
      <AssetKindBadge quantity={quantity} decimals={decimals} size={size} />
    </div>
  );
}
