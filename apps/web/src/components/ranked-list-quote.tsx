import type { ChainId } from "@aggro/types";
import { CHAIN_LABEL, CHAIN_TONE, resolveChain } from "@aggro/types";
import { formatAda } from "@aggro/tx";
import { ChainMark } from "@/components/brand-marks";
import { TimeAgo } from "@/components/time-ago";

export function SalePriceQuote({
  priceLovelace,
  chain,
  featured = false,
}: {
  priceLovelace: string;
  chain?: ChainId;
  featured?: boolean;
}) {
  const price = formatAda(priceLovelace, chain);
  return (
    <div
      className={`market-quote sale-price-quote ${featured ? "sale-price-quote-featured" : "sale-price-quote-compact"}`}
      data-testid="sale-price-quote"
      data-quote="price"
      data-chain={resolveChain(chain)}
      data-size={featured ? "featured" : "compact"}
      role="group"
      aria-label={`Sale price ${price}`}
    >
      <p className="market-quote-label">{featured ? "Sold for" : "Price"}</p>
      <p className="market-quote-value sale-price-value tabular">{price}</p>
    </div>
  );
}

export function ChainListQuote({ chain }: { chain?: ChainId }) {
  const id = resolveChain(chain);
  return (
    <div
      data-testid="chain-list-quote"
      data-chain={id}
      className={`ranked-list-quote ranked-list-quote-chain ranked-list-quote-chain-${CHAIN_TONE[id]}`}
    >
      <p className="ranked-list-quote-label">Chain</p>
      <p className="ranked-list-quote-value ranked-list-quote-value-chain inline-flex items-center gap-1">
        <ChainMark chain={id} className="h-3 w-3 shrink-0" />
        <span>{CHAIN_LABEL[id]}</span>
      </p>
    </div>
  );
}

export function SoldAgo({ soldAt }: { soldAt: string }) {
  const at = Date.parse(soldAt);
  return Number.isFinite(at) ? <TimeAgo at={at} /> : "recently";
}

export function SoldAgoQuote({ soldAt }: { soldAt: string }) {
  return (
    <div
      className="market-quote market-quote-sold ranked-list-quote uppercase text-muted"
      data-quote="sold"
      data-testid="sale-sold-at"
    >
      <p className="market-quote-label ranked-list-quote-label">Sold</p>
      <p className="market-quote-value tabular">
        <SoldAgo soldAt={soldAt} />
      </p>
    </div>
  );
}
