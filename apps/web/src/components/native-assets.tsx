import { displayAssetName } from "@aggro/types";
import type { Listing, Payout } from "@aggro/types";
import { formatAda } from "@aggro/tx";

/** Raw quantities and exact policy identity; token decimals are never guessed. */
export function NativeAssets({ assets, label }: { assets: NonNullable<Payout["assets"]>; label?: string }) {
  if (!assets.length) return null;
  return <ul aria-label={label ?? "Native asset amounts"} className="min-w-0 space-y-1 text-xs">
    {assets.map(asset => <li key={asset.unit} className="min-w-0 break-all" title={asset.unit}>
      <span className="font-medium tabular">{asset.quantity}</span>{" raw units of "}
      <span>{displayAssetName(asset.unit.slice(56), "Empty asset name")}</span>{" · "}
      <span className="text-muted">{asset.unit.slice(0, 56)}</span>
      <span className="block text-muted">Asset name (hex): {asset.unit.slice(56) || "(empty)"}</span>
    </li>)}
  </ul>;
}

export function NativeListingPrice({ price }: { price: NonNullable<Listing["nativePrice"]> }) {
  return <span className="min-w-0 break-all text-sm font-semibold" data-testid="native-price">
    {price.quantity}{" raw units of "}{price.anyToken ? "a token you choose" : displayAssetName(price.assetName, "Empty asset name")}
    <span className="mt-1 block text-xs font-normal text-muted">Policy: {price.policyId}</span>
    {!price.anyToken ? <span className="block text-xs font-normal text-muted">Asset name (hex): {price.assetName || "(empty)"}</span> : null}
  </span>;
}

export function ListingNativeConsideration({ listing }: { listing: Pick<Listing, "nativePrice" | "priceAssets" | "priceLovelace" | "chain" | "marketOrder"> }) {
  return <div className="min-w-0 space-y-1">
    {listing.marketOrder ? <div className="min-w-0 space-y-1">
      <p className="text-xs font-medium">Complete order · {listing.marketOrder.offered.length} asset {listing.marketOrder.offered.length === 1 ? "type" : "types"}</p>
      <NativeAssets assets={listing.marketOrder.offered} label="Assets included in this order" />
      <p className="text-xs font-medium">Order total</p>
      {listing.marketOrder.obligations.flatMap(row => (row.wildcards ?? []).map(w => <p key={`${row.payoutIndex}:${w.policyId}`} className="break-all text-xs">Plus {w.quantity} raw units you choose under policy {w.policyId}, paid to {row.address}</p>))}
    </div> : null}
    {listing.nativePrice ? <NativeListingPrice price={listing.nativePrice} /> : listing.priceAssets?.length ? <NativeAssets assets={listing.priceAssets} label="Required native consideration" /> : null}
    {/^[1-9][0-9]*$/.test(listing.priceLovelace) ? <p className="text-xs tabular">{formatAda(listing.priceLovelace, listing.chain)} ADA consideration</p> : null}
  </div>;
}
