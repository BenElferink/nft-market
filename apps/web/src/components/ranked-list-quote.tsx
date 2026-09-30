import type { ChainId } from "@aggro/types";
import { CHAIN_LABEL, CHAIN_TONE, resolveChain } from "@aggro/types";
import { formatAgo } from "@aggro/tx";
import { ChainMark } from "@/components/brand-marks";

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

export function soldAgoLabel(soldAt: string): string {
  const at = Date.parse(soldAt);
  if (!Number.isFinite(at)) return "recently";
  return formatAgo(at);
}

export function SoldAgoQuote({ soldAt }: { soldAt: string }) {
  return (
    <div className="ranked-list-quote" data-testid="sale-sold-at">
      <p className="ranked-list-quote-label">Sold</p>
      <p className="ranked-list-quote-value tabular" suppressHydrationWarning>
        {soldAgoLabel(soldAt)}
      </p>
    </div>
  );
}
