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
      ? [{ unit: item.unit, priceLovelace: item.priceLovelace, quantity: item.quantity, name: item.name }]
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
  needItems(listings.length, "unlist");
  for (const listing of listings) {
    requireVenue(listing.venue, "unlist");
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
  needItems(listings.length, "buy");
  const royalty: RoyaltyInput =
    royaltyBpsOrRoyalty === undefined
      ? { bps: 0n, address: "" }
      : typeof royaltyBpsOrRoyalty === "bigint"
        ? { bps: royaltyBpsOrRoyalty, address: royaltyAddress ?? "" }
        : royaltyBpsOrRoyalty;
  const payouts: TxIntent["payouts"] = [];
  const notes: string[] = [];

  for (const listing of listings) {
    requireVenue(listing.venue, "buy");
    requireNotBurned(listing.asset.quantity, "buy");
    const price = BigInt(listing.priceLovelace);
    const { bps, address } = resolveRoyalty(listing, royalty);
    const split = listing.venue === "aggro" ? { bps, address } : { bps: 0n, address: "" };
    payouts.push(...saleSplit(price, listing.seller, split));
    if (listing.venue !== "aggro") {
      notes.push(`Buy on the ${VENUE_LABEL[listing.venue]} third-party contract: their payouts only`);
    }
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
    if (!target.assetName) {
      throw new Error("asset offer requires an asset name");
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
      ...(offer.venue === "aggro" ? [servicePay(opts?.listing ? 2n * TX_SERVICE_FEE : TX_SERVICE_FEE)] : []),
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
      ...saleSplit(amount, seller, royalty, { seller: "credit", royalty: "info" }),
      ...(offer.venue === "aggro" ? [pay(offer.offeror, 2_000_000n, "ADA with the offeror's NFT", "debit")] : []),
      ...(offer.venue === "aggro" ? [servicePay(opts?.listing ? 2n * TX_SERVICE_FEE : TX_SERVICE_FEE)] : []),
    ],
    notes: [
      "NFT goes to the offeror",
      "Paid to the current holder minus collection royalties",
    ],
    build: { action: "accept-offer", offer, listing: opts?.listing, assetUnit: opts?.assetUnit },
  };
}

export function migrateIntent(listing: Listing): TxIntent {
  requireVenue(listing.venue, "migrate");
  requireNotBurned(listing.asset.quantity, "migrate");
  return {
    kind: "migrate",
    venue: listing.venue,
    chain: listing.chain,
    description: `Migrate ${listing.name} onto Aggro`,
    aggroService: true,
    payouts: [
      pay("", listing.priceLovelace, "Ask", "info"),
      servicePay(),
    ],
    notes: [`Unlist on the ${VENUE_LABEL[listing.venue]} contract and relist on Aggro`],
    build: { action: "migrate", listing },
  };
}
