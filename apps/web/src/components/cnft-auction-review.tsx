import type { Listing, TxIntent } from "@aggro/types";
import { formatAda } from "@aggro/tx";
import { NativeAssets } from "./native-assets";

function deadline(raw: string): string {
  if (!/^[0-9]+$/.test(raw)) return "Unavailable";
  const value = BigInt(raw);
  return value <= 8640000000000000n ? new Date(Number(value)).toISOString() : `${raw} milliseconds since Unix epoch`;
}
export function CnftAuctionReview({ listing, intent }: { listing: Listing; intent?: TxIntent }) {
  const auction = listing.auction;
  if (!auction) return null;
  const build = intent?.build?.action === "settle-auction" ? intent.build : undefined;
  return <div className="min-w-0 space-y-2 text-sm" data-testid="cnft-auction-review">
    <p className="font-medium">Existing auction · {auction.highest ? `highest bid ${formatAda(auction.highest.amountLovelace, "cardano")} ADA` : `reserve ${formatAda(auction.reserveLovelace, "cardano")} ADA`}</p>
    <NativeAssets assets={auction.advertisedValue.assets ?? []} label="Complete auction advertised assets" />
    {auction.advertisedValue.lovelace !== "0" ? <p>Advertised ADA delivery: {formatAda(auction.advertisedValue.lovelace, "cardano")}</p> : null}
    <p className="break-words text-xs text-muted">Bid deadline: {deadline(auction.deadlineMs)}<br />Close after: {deadline(auction.batcherDeadlineMs)}</p>
    {auction.highest ? <p className="break-all text-xs">Current winning payment key: {auction.highest.ownerKeyHash}</p> : null}
    {build?.auctionAction === "collect-bids" ? <p>Collect {build.bids?.length ?? 0} selected existing bids. The advertised assets remain locked until a separate close.</p> : build?.auctionAction === "emergency-close" ? <p>Recover the remaining source assets to the seller and refund the current highest bid.</p> : build ? <p>{auction.highest ? "Deliver the complete advertised Value to the current winner and settle the winning bid once." : "Return the complete source to its seller. No sale is recorded."}</p> : null}
    {listing.marketOrder?.walletFunding?.length ? <div className="space-y-1"><p>Additional native delivery from the connected wallet</p>{listing.marketOrder.walletFunding.map((row, i) => <NativeAssets key={i} assets={row.value.assets ?? []} label="Additional wallet-funded assets" />)}</div> : null}
  </div>;
}
