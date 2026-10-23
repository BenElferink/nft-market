/**
 * Cardano Evolution intents. Other UTXO chains must not reuse these builders;
 * they need PSBT constructors behind `signConnectorFor`.
 */
import { paymentKeyHashHex, stakeKeyHex } from "./address.ts";
import type { ChainId, CollectionRecord, Listing, Offer, Payout, TxIntent, Venue } from "@aggro/types";
import {
  SERVICE_ADDRESS,
  NFT_OUTPUT_LOVELACE,
  BULK_TX_ASSET_CAP,
  VENUE_LABEL,
  assetKindActionReason,
  assetKindFromQuantity,
  isVenueScriptAddress,
  venueActionUnavailable,
  venueCan,
  type VenueAction,
  marketOrderCan,
  marketComposition,
  sourceOfferCompatibility,
  type MarketAction,
} from "@aggro/types";
import {
  aggroServiceFee,
  royaltyAmount,
  parseRoyaltyBps,
  TX_SERVICE_FEE,
  formatAda,
} from "./fees.ts";

function cap(n: number): void {
  if (n > BULK_TX_ASSET_CAP) {
    throw new Error(`bulk cap is ${BULK_TX_ASSET_CAP} assets per transaction`);
  }
}

function requireVenue(venue: Venue, action: VenueAction): void {
  if (!venueCan(venue, action)) {
    throw new Error(venueActionUnavailable(venue, action));
  }
}

function requireMarketOrder(order: Listing | Offer, action: MarketAction): void {
  if (order.venue === "aggro" && action === "migrate") throw new Error(venueActionUnavailable("aggro", "migrate"));
  if (!marketOrderCan(order, action)) throw new Error("This contract action is awaiting verification.");
}

export function intentHasForeignOrders(intent: TxIntent): boolean {
  const spec = intent.build;
  if (!spec) return false;
  if (spec.action === "buy" || spec.action === "unlist") return spec.listings.some(listing => listing.venue !== "aggro");
  if (spec.action === "settle-auction" || spec.action === "redeem-activity") return true;
  if (spec.action === "migrate") return spec.listing.venue !== "aggro";
  if (spec.action === "accept-offer" || spec.action === "reject-offer") return spec.offer.venue !== "aggro" || Boolean(spec.listing && spec.listing.venue !== "aggro");
  return spec.action === "cancel-offer" && spec.offer.venue !== "aggro";
}

/** Source escrow independently bound by the live preparation and body validator. */
export function escrowContribution(intent: TxIntent): bigint {
  const spec = intent.build;
  if (spec?.action === "buy") return spec.listings.reduce((sum, listing) => sum + BigInt(listing.marketTerms?.escrowLovelace ?? "0"), 0n);
  if (spec?.action === "accept-offer" && spec.offer.venue !== "aggro") return BigInt(spec.offer.marketTerms?.escrowLovelace ?? "0") + BigInt(spec.listing?.marketTerms?.escrowLovelace ?? spec.sourceOrder?.source.value.lovelace ?? "0");
  if (spec?.action === "migrate") return BigInt(spec.listing.marketTerms?.escrowLovelace ?? "0");
  return 0n;
}

/** Financial components need not correspond one-to-one to ledger outputs. */
export function intentSettlementAmounts(intent: TxIntent): { seller: bigint; royalty: bigint; venueFee: bigint; nftDeposit: bigint } {
  const shown = (label: string) => intent.payouts.reduce((sum, row) => sum + (row.label === label ? BigInt(row.lovelace) : 0n), 0n);
  const spec = intent.build;
  const foreignTerms = spec?.action === "buy" && spec.listings.some(listing => listing.venue !== "aggro") ? spec.listings.map(listing => listing.marketTerms) : spec?.action === "accept-offer" && spec.offer.venue !== "aggro" ? [spec.offer.marketTerms, ...(spec.listing ? [spec.listing.marketTerms] : [])] : [];
  if (foreignTerms.length) {
    if (foreignTerms.some(terms => !terms)) throw new Error("Refresh this order to review its live settlement.");
    return foreignTerms.reduce((sum, terms) => ({ seller: sum.seller + BigInt(terms!.sellerLovelace), royalty: sum.royalty + BigInt(terms!.royaltyLovelace), venueFee: sum.venueFee + BigInt(terms!.venueFeeLovelace), nftDeposit: sum.nftDeposit + BigInt(terms!.nftDepositLovelace) }), { seller: 0n, royalty: 0n, venueFee: 0n, nftDeposit: 0n });
  }
  return { seller: shown("Seller") + shown("Sellers"), royalty: shown("Collection royalties") + shown("Collections royalties"), venueFee: shown("Venue fee"), nftDeposit: shown(intent.kind === "accept-offer" ? "ADA with the offeror's NFT" : "ADA with your NFT") };
}

function requireNotBurned(quantity: string | undefined, action: "buy" | "offer" | "list" | "migrate" | "updatePrice"): void {
  // Preview-only callers may omit supply. The builder independently reads live
  // quantities and never treats an unknown chain quantity as one NFT.
  if (quantity === undefined) return;
  const reason = assetKindActionReason(assetKindFromQuantity(quantity), action);
  if (reason) throw new Error(reason);
}

function needItems(n: number, verb: string): void {
  if (n < 1) {
    throw new Error(`${verb} requires at least one asset`);
  }
  cap(n);
}

function pay(
  address: string,
  lovelace: bigint | string,
  label: string,
  side?: Payout["side"],
): Payout {
  return {
    address,
    lovelace: String(lovelace),
    label,
    ...(side ? { side } : {}),
  };
}

function servicePay(lovelace: bigint | string = TX_SERVICE_FEE): Payout {
  return pay(SERVICE_ADDRESS, lovelace, "Aggro service fee");
}

export type SaleRoyalty = {
  bps: bigint;
  address: string;
};

function saleSplit(
  price: bigint,
  sellerAddress: string,
  royalty: SaleRoyalty,
  sides?: Payout["side"] | { seller?: Payout["side"]; royalty?: Payout["side"] },
): Payout[] {
  const royaltyAmt = royaltyAmount(price, royalty.bps);
  const sellerGets = price - royaltyAmt;
  if (sellerGets <= 0n) {
    throw new Error("fees exceed price");
  }
  const sellerSide = typeof sides === "string" ? sides : sides?.seller;
  const royaltySide = typeof sides === "string" ? sides : sides?.royalty;
  const payouts: Payout[] = [pay(sellerAddress, sellerGets, "Seller", sellerSide)];
  if (royaltyAmt > 0n) {
    payouts.push(
      pay(royalty.address || sellerAddress, royaltyAmt, "Collection royalties", royaltySide),
    );
  }
  return payouts;
}

/** ADA counted for a checkout side. Missing `side` is debit. */
export function payoutSum(
  payouts: readonly Payout[],
  side: NonNullable<Payout["side"]> = "debit",
): bigint {
  return payouts.reduce((sum, payout) => {
    if ((payout.side ?? "debit") !== side) return sum;
    return sum + BigInt(payout.lovelace);
  }, 0n);
}

function resolvedRoyalty(input?: SaleRoyalty): SaleRoyalty {
  return {
    bps: parseRoyaltyBps(input?.bps),
    address: input?.address ?? "",
  };
}

export function updatePriceIntent(listing: Listing, newPriceLovelace: string): TxIntent {
  requireVenue(listing.venue, "updatePrice");
  requireNotBurned(listing.asset.quantity, "updatePrice");
  if (BigInt(newPriceLovelace) <= 0n) {
    throw new Error("price must be positive");
  }
  const next = BigInt(newPriceLovelace);
  const price = formatAda(next, listing.chain);
  const ask = pay("", next, "New ask", "info");
  return {
    kind: "update-price",
    venue: "aggro",
    chain: listing.chain,
    description: `Update ${listing.name} to ${price}`,
    aggroService: true,
    payouts: [ask, servicePay()],
    notes: [
      "Ask Update redeemer writes the new price on the same UTxO",
      "Requires the seller signature",
    ],
    build: { action: "update-price", listing, newPriceLovelace },
  };
}

export function listIntent(
  listings: {
    priceLovelace: string;
    name: string;
    quantity?: string;
    chain?: ChainId;
    unit?: string;
    sourceUtxo?: { txHash: string; index: number };
    maxRoyaltyBps?: string;
  }[],
): TxIntent {
  needItems(listings.length, "list");
  requireVenue("aggro", "list");
  for (const item of listings) {
    requireNotBurned(item.quantity, "list");
  }
  const ask = listings.reduce((sum, item) => sum + BigInt(item.priceLovelace), 0n);
  const tokens = listings.filter((item) => assetKindFromQuantity(item.quantity) === "token");
  const items = listings.flatMap((item) =>
    item.unit
      ? [{ unit: item.unit, priceLovelace: item.priceLovelace, quantity: item.quantity, name: item.name, ...(item.sourceUtxo ? { sourceUtxo: item.sourceUtxo } : {}), ...(item.maxRoyaltyBps !== undefined ? { maxRoyaltyBps: item.maxRoyaltyBps } : {}) }]
      : [],
  );
  return {
    kind: "list",
    venue: "aggro",
    chain: listings[0]?.chain,
    description:
      listings.length === 1
        ? `List ${listings[0].name}`
        : `List ${listings.length} assets`,
    aggroService: true,
    payouts: [
      pay("", ask, listings.length === 1 ? "Ask" : "Asks", "info"),
      servicePay(aggroServiceFee(listings.length)),
    ],
    notes: tokens.length ? ["Locks the full token quantity in this UTxO"] : [],
    ...(items.length === listings.length ? { build: { action: "list" as const, items } } : {}),
  };
}

export function unlistIntent(listings: Listing[]): TxIntent {
  if (listings.every(listing => listing.venue === "aggro")) listings = listings.map(({ marketTerms: _prepared, ...listing }) => listing);
  needItems(listings.length, "unlist");
  const composition = marketComposition(listings, "unlist");
  if (!composition.compatible) throw new Error(composition.reason);
  for (const listing of listings) {
    requireMarketOrder(listing, "unlist");
  }
  const foreign = listings.filter((l) => l.venue !== "aggro");
  const aggro = listings.some((l) => l.venue === "aggro");
  const ask = listings.reduce((sum, item) => sum + BigInt(item.priceLovelace), 0n);
  return {
    kind: "unlist",
    venue: listings[0]?.venue ?? "aggro",
    chain: listings[0]?.chain,
    description:
      listings.length === 1
        ? `Unlist ${listings[0].name}`
        : `Unlist ${listings.length} assets`,
    aggroService: aggro,
    payouts: [
      pay("", ask, listings.length === 1 ? "Ask" : "Asks", "info"),
      ...(aggro ? [servicePay(aggroServiceFee(listings.length))] : []),
    ],
    notes: foreign.map(
      (listing) =>
        `Unlist from the ${VENUE_LABEL[listing.venue]} contract uses that contract’s cancel redeemer`,
    ),
    build: { action: "unlist", listings },
  };
}

/** Policy royalty. Missing collection, missing bps, or 0 means no royalty. */
export function policyRoyalty(
  collection?: Pick<CollectionRecord, "royaltyBps" | "ownerAddress"> | null,
): SaleRoyalty {
  return {
    bps: parseRoyaltyBps(collection?.royaltyBps),
    address: collection?.ownerAddress ?? "",
  };
}

/** Policy royalty for a listing. Missing collection, missing bps, or 0 means no royalty. */
export function collectionRoyalty(
  listing: Pick<Listing, "collectionPolicyId" | "seller">,
  collections: readonly Pick<CollectionRecord, "policyId" | "royaltyBps" | "ownerAddress">[],
): SaleRoyalty {
  const collection = collections.find((item) => item.policyId === listing.collectionPolicyId);
  const royalty = policyRoyalty(collection);
  return {
    bps: royalty.bps,
    address: royalty.address || listing.seller,
  };
}

type RoyaltyInput = SaleRoyalty | ((listing: Listing) => SaleRoyalty);

function resolveRoyalty(listing: Listing, royalty: RoyaltyInput): SaleRoyalty {
  const resolved = typeof royalty === "function" ? royalty(listing) : royalty;
  return {
    bps: parseRoyaltyBps(resolved?.bps),
    address: resolved?.address || listing.seller,
  };
}

export function buyIntent(listings: Listing[]): TxIntent;
export function buyIntent(
  listings: Listing[],
  royaltyBps: bigint,
  royaltyAddress?: string,
): TxIntent;
export function buyIntent(
  listings: Listing[],
  royalty: RoyaltyInput,
): TxIntent;
export function buyIntent(
  listings: Listing[],
  royaltyBpsOrRoyalty?: bigint | RoyaltyInput,
  royaltyAddress?: string,
): TxIntent {
  if (listings.every(listing => listing.venue === "aggro")) listings = listings.map(({ marketTerms: _prepared, ...listing }) => listing);
  needItems(listings.length, "buy");
  const royalty: RoyaltyInput =
    royaltyBpsOrRoyalty === undefined
      ? { bps: 0n, address: "" }
      : typeof royaltyBpsOrRoyalty === "bigint"
        ? { bps: royaltyBpsOrRoyalty, address: royaltyAddress ?? "" }
        : royaltyBpsOrRoyalty;
  const payouts: TxIntent["payouts"] = [];
  const notes: string[] = [];
  const composition = marketComposition(listings, "buy");
  if (!composition.compatible) throw new Error(composition.reason);

  for (const listing of listings) {
    requireMarketOrder(listing, "buy");
    requireNotBurned(listing.asset.quantity, "buy");
    const price = BigInt(listing.priceLovelace);
    if (listing.venue !== "aggro") {
      payouts.push(...(listing.marketTerms?.payouts ?? []));
      notes.push(`Payments follow the existing ${VENUE_LABEL[listing.venue]} order. Its locked ADA contributes to these outputs.`);
      continue;
    }
    const { bps, address } = resolveRoyalty(listing, royalty);
    const split = listing.venue === "aggro" ? { bps, address } : { bps: 0n, address: "" };
    payouts.push(...saleSplit(price, listing.seller, split));
    if (assetKindFromQuantity(listing.asset.quantity) === "token") {
      notes.push("Buy transfers the full token quantity in this UTxO");
    }
  }

  payouts.push(servicePay(aggroServiceFee(listings.length)));
  payouts.push(pay("", NFT_OUTPUT_LOVELACE * BigInt(listings.length), "ADA with your NFT"));
  notes.push("You receive this ADA with your NFT. The seller also receives their existing listing deposit back.");

  return {
    kind: "buy",
    venue: listings[0]?.venue ?? "aggro",
    chain: listings[0]?.chain,
    description:
      listings.length === 1
        ? `Buy ${listings[0].name}`
        : `Buy ${listings.length} assets`,
    aggroService: true,
    payouts,
    notes,
    build: { action: "buy", listings },
  };
}

export type OfferTarget =
  | { kind: "collection"; policyId: string }
  | { kind: "asset"; policyId: string; assetName: string; name?: string };

function sameAddr(a?: string, b?: string): boolean {
  if (!a || !b) return false;
  if (a.trim().toLowerCase() === b.trim().toLowerCase()) return true;
  try {
    const leftStake = stakeKeyHex(a), rightStake = stakeKeyHex(b);
    if (leftStake && rightStake) return leftStake === rightStake;
    return paymentKeyHashHex(a) === paymentKeyHashHex(b);
  } catch { return false; }
}

/** ADA payee for a fill. Never the Ask/venue script currently locking the NFT. */
function walletPayee(address?: string): string {
  const value = address?.trim() ?? "";
  if (!value || value === "unknown" || isVenueScriptAddress(value)) return "";
  return value;
}

/** New asset and collection bids always lock on Aggro Bid. `parties.venue` is ignored. */
export function offerIntent(
  amountLovelace: string,
  target: OfferTarget,
  parties?: {
    offeror?: string;
    ownerAddress?: string;
    sellerAddress?: string;
    royalty?: SaleRoyalty;
    venue?: Venue;
    quantity?: string;
    chain?: ChainId;
  },
): TxIntent {
  const venue: Venue = "aggro";
  requireVenue(venue, target.kind === "collection" ? "collectionOffer" : "offer");
  if (target.kind === "asset") {
    requireNotBurned(parties?.quantity, "offer");
  }
  const amount = BigInt(amountLovelace);
  if (amount <= 0n) {
    throw new Error("offer amount must be positive");
  }
  if (!target.policyId) {
    throw new Error("offer requires a policy");
  }
  if (target.kind === "asset") {
    if (!/^(?:[a-f0-9]{2}){0,32}$/.test(target.assetName)) {
      throw new Error("asset offer requires a valid asset name");
    }
    if (sameAddr(parties?.offeror, parties?.ownerAddress)) {
      throw new Error("asset owner cannot place an offer");
    }
  }
  const royalty = resolvedRoyalty(parties?.royalty);
  const seller = walletPayee(parties?.sellerAddress || parties?.ownerAddress || "");
  const description =
    target.kind === "collection"
      ? "Collection offer"
      : target.name
        ? `Offer on ${target.name}`
        : "Asset offer";
  const fillNote =
    target.kind === "asset"
      ? "Only this NFT can fill the bid"
      : "Any NFT under this policy can fill the bid";
  return {
    kind: "offer",
    venue,
    chain: parties?.chain,
    description,
    aggroService: true,
    payouts: [...saleSplit(amount, seller, royalty), servicePay()],
    notes: [`Lock ${formatAda(amount, parties?.chain)} until accepted`, fillNote],
    build: {
      action: "offer",
      amountLovelace,
      target:
        target.kind === "collection"
          ? { kind: "collection", policyId: target.policyId }
          : { kind: "asset", policyId: target.policyId, assetName: target.assetName },
      offeror: parties?.offeror,
    },
  };
}

export function cancelOfferIntent(offer: Offer): TxIntent {
  requireMarketOrder(offer, "cancelOffer");
  const amount = BigInt(offer.amountLovelace);
  return {
    kind: "cancel-offer",
    venue: offer.venue,
    chain: offer.chain,
    description: "Cancel offer",
    aggroService: offer.venue === "aggro",
    payouts: [
      pay(offer.offeror, amount, "Returned to you", "info"),
      ...(offer.venue === "aggro" ? [servicePay()] : []),
    ],
    notes: ["Returned to the offeror"],
    build: { action: "cancel-offer", offer },
  };
}

export function rejectOfferIntent(
  offer: Offer,
  opts?: { listing?: Listing },
): TxIntent {
  if (offer.venue !== "aggro") throw new Error("This venue does not support rejecting offers.");
  if (offer.kind === "collection") {
    throw new Error("collection offers can be accepted or canceled, not rejected");
  }
  const amount = BigInt(offer.amountLovelace);
  if (amount <= 0n) {
    throw new Error("offer amount must be positive");
  }
  return {
    kind: "reject-offer",
    venue: offer.venue,
    chain: offer.chain,
    description: offer.kind === "asset" ? "Reject asset offer" : "Reject collection offer",
    aggroService: offer.venue === "aggro",
    payouts: [
      pay(offer.offeror, amount, "Returned to offeror", "info"),
      ...(offer.venue === "aggro" ? [servicePay()] : []),
    ],
    notes: [
      "Returned to the offeror",
      "Requires the current holder of a matching NFT",
    ],
    build: { action: "reject-offer", offer, listing: opts?.listing },
  };
}

export function acceptOfferIntent(
  offer: Offer,
  opts?: { sellerAddress?: string; royalty?: SaleRoyalty; listing?: Listing; assetUnit?: string },
): TxIntent {
  requireMarketOrder(offer, "acceptOffer");
  const composition = sourceOfferCompatibility(opts?.listing, offer);
  if (!composition.compatible) throw new Error(composition.reason);
  const amount = BigInt(offer.amountLovelace);
  if (amount <= 0n) {
    throw new Error("offer amount must be positive");
  }
  const royalty = resolvedRoyalty(opts?.royalty);
  const seller = walletPayee(opts?.sellerAddress);
  return {
    kind: "accept-offer",
    venue: offer.venue,
    chain: offer.chain,
    description: opts?.listing?.name
      ? `Accept offer for ${opts.listing.name}`
      : offer.kind === "asset"
        ? "Accept asset offer"
        : "Accept collection offer",
    aggroService: offer.venue === "aggro",
    payouts: [
      ...(offer.venue === "aggro" ? saleSplit(amount, seller, royalty, { seller: "credit", royalty: "info" }) : (offer.marketTerms?.payouts ?? []).map(payout => ({ ...payout, side: payout.label === "Seller" ? "credit" as const : "info" as const }))),
      ...(offer.venue === "aggro" ? [pay(offer.offeror, 2_000_000n, "ADA with the offeror's NFT", "debit")] : []),
      ...(offer.venue === "aggro" ? [servicePay()] : []),
    ],
    notes: [
      "NFT goes to the offeror",
      "Paid to the current holder minus collection royalties",
    ],
    build: { action: "accept-offer", offer, listing: opts?.listing, assetUnit: opts?.assetUnit },
  };
}

export function migrateIntent(listing: Listing, items?: Extract<NonNullable<TxIntent["build"]>,{action:"migrate"}>["items"]): TxIntent {
  requireMarketOrder(listing, "migrate");
  requireNotBurned(listing.asset.quantity, "migrate");
  return {
    kind: "migrate",
    venue: listing.venue,
    chain: listing.chain,
    description: `Migrate ${listing.name} onto Aggro`,
    aggroService: true,
    payouts: [
      ...(items?.length ? items.map(item => ({...pay("",item.priceLovelace,"Ask","info"),assets:[{unit:item.unit,quantity:"1"}]})) : [pay("", listing.priceLovelace, "Ask", "info")]),
      servicePay(aggroServiceFee(items?.length ?? 1)),
    ],
    notes: [`Unlist on the ${VENUE_LABEL[listing.venue]} contract and relist the explicitly selected NFTs on Aggro`],
    build: { action: "migrate", listing, ...(items?.length ? {items} : {}) },
  };
}
