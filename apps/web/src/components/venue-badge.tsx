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
import { ChainMark } from "@/components/brand-marks";

export function ChainBadge({ chain }: { chain?: ChainId }) {
  const id = resolveChain(chain);
  return (
    <span data-testid="chain-badge" data-chain={id} className={`chip chip-${CHAIN_TONE[id]}`}>
      <ChainMark chain={id} className="h-3 w-3" />
      {CHAIN_LABEL[id]}
    </span>
  );
}

export function VenueBadge({ venue }: { venue: Venue }) {
  return (
    <span data-testid="venue-badge" data-venue={venue} className="chip">
      {VENUE_LABEL[venue]}
    </span>
  );
}

export function AssetKindBadge({ quantity, decimals }: { quantity?: string; decimals?: number }) {
  const kind = assetKindFromQuantity(quantity);
  if (kind === "nft") return null;
  const qty = parseAssetQuantity(quantity);
  const formatted =
    kind === "token" ? formatTokenAmount(qty, tokenDecimalsOrDefault(decimals)) : undefined;
  return (
    <span
      data-testid="asset-kind-badge"
      data-kind={kind}
      title={formatted ? `Quantity ${formatted}` : undefined}
      className="chip"
    >
      {kind === "token" && formatted ? `${assetKindLabel(kind)} • ${formatted}` : assetKindLabel(kind)}
    </span>
  );
}

export function ListingBadges({
  venue,
  quantity,
  decimals,
  chain,
  stacked = false,
  showChain = true,
}: {
  venue: Venue;
  quantity?: string;
  decimals?: number;
  chain?: ChainId;
  stacked?: boolean;
  showChain?: boolean;
}) {
  return (
    <div
      className={stacked ? "flex flex-col items-end gap-1.5" : "flex flex-wrap gap-1.5"}
      data-testid="listing-badges"
      data-stacked={stacked ? "true" : undefined}
    >
      {showChain ? <ChainBadge chain={chain} /> : null}
      <VenueBadge venue={venue} />
      <AssetKindBadge quantity={quantity} decimals={decimals} />
    </div>
  );
}
