import type { Listing, Payout, TxIntent, Venue } from "@aggro/types";
import { NFT_OUTPUT_LOVELACE, resolveChain } from "@aggro/types";
import { orderSourceKey } from "./order-source";

export type OrderReview = {
  key: string;
  name: string;
  venue: Venue;
  unit: string;
  rows: Payout[];
};

type Terms = NonNullable<Listing["marketTerms"]>;
const amountFields = ["sellerLovelace", "royaltyLovelace", "venueFeeLovelace", "depositLovelace", "escrowLovelace", "nftDepositLovelace"] as const;

function validTerms(terms: Terms | undefined): terms is Terms {
  return Boolean(terms && amountFields.every(field => typeof terms[field] === "string" && /^[0-9]+$/.test(terms[field])));
}

function row(label: string, lovelace: string, side: Payout["side"] = "info"): Payout {
  return { address: "", label, lovelace, side };
}

function saleRows(terms: Terms, selling: boolean): Payout[] {
  const rows = [row(selling ? "Sale proceeds" : "Seller", terms.sellerLovelace, selling ? "credit" : "debit")];
  if (BigInt(terms.royaltyLovelace) > 0n) rows.push(row("Collection royalties", terms.royaltyLovelace, selling ? "info" : "debit"));
  if (BigInt(terms.venueFeeLovelace) > 0n) rows.push(row("Venue fee", terms.venueFeeLovelace, selling ? "info" : "debit"));
  if (!selling && BigInt(terms.depositLovelace) > 0n) rows.push(row("Source escrow returned to owner", terms.depositLovelace, "debit"));
  if (BigInt(terms.nftDepositLovelace) > 0n) rows.push(row(selling ? "ADA with the offeror's NFT" : "ADA with your NFT", terms.nftDepositLovelace, selling ? "info" : "debit"));
  rows.push(row(selling ? "ADA already locked in the offer" : "ADA already locked in this source", terms.escrowLovelace));
  return rows;
}

/** Mixed reviews require a canonical amount for every selected source. */
export function assertPreparedOrderReview(draft: TxIntent, prepared: TxIntent): void {
  const before = draft.build, after = prepared.build;
  const sameAction = prepared.kind === draft.kind && resolveChain(prepared.chain) === resolveChain(draft.chain) && prepared.aggroService === draft.aggroService;
  if ((before?.action === "buy" || before?.action === "unlist") && before.listings.length > 1 && before.listings.some(source => source.venue !== "aggro")) {
    if (!sameAction || (after?.action !== "buy" && after?.action !== "unlist") || after.action !== before.action || after.listings.length !== before.listings.length || after.listings.some((source, index) => {
      const original = before.listings[index];
      return orderSourceKey(source) !== orderSourceKey(original) || source.asset.unit !== original.asset.unit || source.venue !== original.venue || source.marketProfile !== original.marketProfile;
    })) throw new Error("The selected sources changed during preparation. Select their current outputs and review again.");
    if (!after.listings.every(source => validTerms(source.marketTerms))) throw new Error("Current settlement amounts are unavailable for a selected source. Refresh and review again.");
  }
  if (before?.action === "accept-offer" && before.listing && before.offer.venue !== "aggro") {
    if (!sameAction || after?.action !== "accept-offer" || !after.listing || orderSourceKey(before.listing) !== orderSourceKey(after.listing) || orderSourceKey(before.offer) !== orderSourceKey(after.offer) || before.listing.asset.unit !== after.listing.asset.unit || (before.assetUnit ?? before.listing.asset.unit) !== (after.assetUnit ?? after.listing.asset.unit) || before.offer.venue !== after.offer.venue || before.listing.venue !== after.listing.venue || before.listing.marketProfile !== after.listing.marketProfile || before.offer.marketProfile !== after.offer.marketProfile) throw new Error("The selected NFT or offer source changed. Open a fresh offer review.");
    if (!validTerms(after.offer.marketTerms) || !validTerms(after.listing.marketTerms)) throw new Error("Current offer proceeds or source refund are unavailable. Refresh and review again.");
  }
}

/** Pure Aggro previews retain their ordered sale split before preparation. */
function aggroBuyReviews(intent: TxIntent, listings: Listing[]): OrderReview[] {
  const splits = intent.payouts.filter(payout => payout.label === "Seller" || payout.label === "Collection royalties");
  let index = 0;
  const groups: OrderReview[] = [];
  for (const source of listings) {
    const seller = splits[index++];
    if (seller?.label !== "Seller" || seller.address !== source.seller) return [];
    const rows = [seller];
    if (splits[index]?.label === "Collection royalties") rows.push(splits[index++]);
    if (rows.reduce((sum, payout) => sum + BigInt(payout.lovelace), 0n) !== BigInt(source.priceLovelace)) return [];
    rows.push(row("ADA with your NFT", NFT_OUTPUT_LOVELACE.toString(), "debit"));
    groups.push({ key: orderSourceKey(source), name: source.name, venue: source.venue, unit: source.asset.unit, rows });
  }
  return index === splits.length ? groups : [];
}

export function orderReviews(intent: TxIntent): OrderReview[] {
  const spec = intent.build;
  if (spec?.action === "buy") {
    if (spec.listings.every(source => source.venue === "aggro")) return aggroBuyReviews(intent, spec.listings);
    if (!spec.listings.every(source => validTerms(source.marketTerms))) return [];
    return spec.listings.map(source => ({ key: orderSourceKey(source), name: source.name, venue: source.venue, unit: source.asset.unit, rows: saleRows(source.marketTerms!, false) }));
  }
  if (spec?.action === "unlist" && spec.listings.some(source => source.venue !== "aggro") && spec.listings.every(source => validTerms(source.marketTerms))) {
    return spec.listings.map(source => {
      const terms = source.marketTerms!;
      const rows = [row("Returned to you", terms.depositLovelace), row("Ask", source.priceLovelace), row("ADA already locked in this source", terms.escrowLovelace)];
      const additional = BigInt(terms.depositLovelace) - BigInt(terms.escrowLovelace);
      if (additional > 0n) rows.push(row("Additional output funding", additional.toString(), "debit"));
      return { key: orderSourceKey(source), name: source.name, venue: source.venue, unit: source.asset.unit, rows };
    });
  }
  if (spec?.action === "accept-offer" && spec.offer.venue !== "aggro" && validTerms(spec.offer.marketTerms)) {
    const unit = spec.listing?.asset.unit ?? spec.assetUnit ?? spec.offer.policyId + (spec.offer.assetName ?? "");
    const groups: OrderReview[] = [{ key: orderSourceKey(spec.offer), name: "Existing offer", venue: spec.offer.venue, unit, rows: saleRows(spec.offer.marketTerms, true) }];
    if (spec.listing && validTerms(spec.listing.marketTerms)) groups.push({ key: orderSourceKey(spec.listing), name: spec.listing.name, venue: spec.listing.venue, unit, rows: [row("Original listing ADA returned", spec.listing.marketTerms.depositLovelace)] });
    return groups;
  }
  return [];
}

export const ORDER_FINANCIAL_LABELS = new Set(["Seller", "Sellers", "Collection royalties", "Collections royalties", "Venue fee", "Venue fee and royalties", "Venue fees and treasury funding", "Source escrow returned to owner", "ADA with your NFT", "ADA with the offeror's NFT", "ADA already locked in the order"]);
