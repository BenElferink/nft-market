import type { TxIntent } from "@aggro/types";
import { formatAda } from "@aggro/tx";
import { NativeAssets } from "./native-assets";

/** Prepared C0 refunds show owned source Value, never an offer's requested NFT. */
export function JpgOwnerCancelReview({ intent }: { intent: TxIntent }) {
  const build = intent.build;
  if (build?.action !== "cancel-offer" || build.offer.venue !== "jpg-v2" || build.offer.marketProfile !== "jpg-v2-swap" || !build.jpgCancelSource && !build.offers?.length) return null;
  const sources = (build.offers ?? [build.offer]).flatMap(offer => offer.marketOrder
    ? [{ label: "Existing ADA offer", order: offer.marketOrder }]
    : []);
  if (build.jpgCancelSource) sources.push({ label: "Original native source", order: build.jpgCancelSource });
  if (sources.length !== 2) return null;
  return <section className="min-w-0 space-y-3" aria-label="Selected JPG owner returns" data-testid="jpg-owner-cancel-source-review">
    <p className="text-sm font-medium">Two complete existing sources to recover</p>
    <ol className="min-w-0 space-y-3">{sources.map(({ label, order }, index) => <li key={order.orderId} className="min-w-0 space-y-2 rounded-lg border border-border p-3" data-testid="jpg-owner-cancel-source">
      <h3 className="text-sm font-medium">{label}</h3>
      <p className="break-all text-xs">Source: {order.source.ref.txHash}#{order.source.ref.index}</p>
      <p className="text-xs tabular">Original source ADA: {formatAda(order.source.value.lovelace, "cardano")} ADA</p>
      {order.source.value.assets?.length
        ? <NativeAssets assets={order.source.value.assets} label={`Original JPG source ${index + 1} native assets`} />
        : <p className="text-xs text-muted">ADA-only source; no NFT listing</p>}
      {order.sourceAllocations?.map((allocation, row) => <div key={row} className="min-w-0 space-y-1">
        <p className="break-all text-xs">Complete owner refund: {allocation.address}</p>
        <p className="text-xs tabular">{formatAda(allocation.value.lovelace, "cardano")} ADA</p>
        <NativeAssets assets={allocation.value.assets ?? []} label={`JPG source ${index + 1} refund assets`} />
      </div>)}
    </li>)}</ol>
    <p className="text-xs text-muted">Requested offer assets are not owned source assets. Current output funding and network fees are shown separately below.</p>
  </section>;
}
