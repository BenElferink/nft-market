import type { Listing } from "@aggro/types";
import { isAggroFeeReceiptUnit } from "./fee-receipts";

type CartOrder = Pick<Listing, "marketOrder" | "marketProfile">;

/** Native choices remain bound to each original ordered JPG recipient row. */
export function isJpgValueCartListing(listing: CartOrder): boolean {
  const order = listing.marketOrder;
  return listing.marketProfile === "jpg-v2-swap" && order?.profile === "jpg-v2-swap" && order.network === "mainnet" &&
    order.offered.length > 0 && !order.offered.some(a => isAggroFeeReceiptUnit(a.unit)) &&
    order.obligations.some(p => /^[1-9][0-9]*$/.test(p.exact.lovelace) || p.exact.assets?.length || p.wildcards?.length);
}

/** Each profile retains its configured source-order composition bound. */
export function marketOrderFitsCart(listing: CartOrder): boolean {
  const order = listing.marketOrder;
  if (!order) return true;
  if (isJpgValueCartListing(listing)) return true;
  return ["jpg-v3-ask", "wayup-ask"].includes(listing.marketProfile ?? "") && order.profile === listing.marketProfile && order.offered.length > 0 &&
    !order.offered.some(a => isAggroFeeReceiptUnit(a.unit)) && order.obligations.length > 0 &&
    order.obligations.every(p => !p.wildcards?.length && !p.exact.assets?.length && /^(0|[1-9][0-9]*)$/.test(p.exact.lovelace));
}
