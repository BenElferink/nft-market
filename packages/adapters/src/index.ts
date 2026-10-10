import type { ChainId, Listing, Offer, TxIntent, Venue } from "@aggro/types";
import {
  assetKindFromQuantity,
  displayAssetName,
  CNFTIO_ADDRESSES,
  CRASHR_ADDRESSES,
  FLIPR_ADDRESSES,
  GENESISHOUSE_ADDRESSES,
  JAMONBREAD_ADDRESSES,
  JAMONBREAD_OFFER_ADDRESSES,
  JPG_V3_ADDRESSES,
  TOKENRIOT_ADDRESSES,
  TOKHUN_ADDRESSES,
  VENUE_ADDRESSES,
  VENUE_LABEL,
  WAYUP_ADDRESSES,
  isVenueScriptAddress,
  venueFromAddress,
} from "@aggro/types";
import {
  buyIntent,
  migrateIntent,
  offerIntent,
  readAppNetwork,
  unlistIntent,
  type OfferTarget,
  type SaleRoyalty,
} from "@aggro/tx";
import { decodeAskDatum, decodeBidDatum, decodeEscrowListingDatum, normalizeMarketDatum } from "@aggro/tx/plutus-data";
import { addressFromPaymentStake, enterpriseFromKeyHashHex } from "@aggro/tx/scripts";

export type RawUtxo = {
  address: string;
  txHash: string;
  index: number;
  lovelace: string;
  assets: Array<{ unit: string; quantity: string }>;
  datum?: unknown;
};

export type Adapter = {
  venue: Venue;
  addresses: string[];
  decodeListing(utxo: RawUtxo): Listing | null;
  decodeOffer(utxo: RawUtxo): Offer | null;
  buildBuy(
    listing: Listing,
    royaltyBps?: bigint,
    royaltyAddress?: string,
  ): TxIntent;
  buildUnlist(listing: Listing): TxIntent;
  buildMigrate(listing: Listing): TxIntent;
  buildOffer(
    amountLovelace: string,
    target: OfferTarget,
    parties?: {
      offeror?: string;
      ownerAddress?: string;
      sellerAddress?: string;
      royalty?: SaleRoyalty;
      quantity?: string;
      chain?: ChainId;
    },
  ): TxIntent;
};

function unitFromAssets(
  assets: RawUtxo["assets"],
): {
  policyId: string;
  assetName: string;
  unit: string;
  quantity: string;
} | null {
  const live = assets.filter(
    (a) =>
      a.unit !== "lovelace" &&
      a.unit.length >= 56 &&
      assetKindFromQuantity(a.quantity) !== "burned",
  );
  if (!live.length) return null;
  const picked = live.find((a) => a.quantity === "1") ?? live[0];
  return {
    unit: picked.unit,
    policyId: picked.unit.slice(0, 56),
    assetName: picked.unit.slice(56),
    quantity: picked.quantity,
  };
}

function baseListing(
  venue: Venue,
  utxo: RawUtxo,
  price: string,
  seller: string,
): Listing | null {
  const asset = unitFromAssets(utxo.assets);
  if (!asset) return null;
  return {
    id: `${venue}:${utxo.txHash}#${utxo.index}`,
    venue,
    chain: "cardano",
    utxo: { txHash: utxo.txHash, index: utxo.index },
    asset,
    name: displayAssetName(asset.assetName, asset.unit.slice(-16)),
    image: "",
    priceLovelace: price,
    seller,
    collectionPolicyId: asset.policyId,
  };
}

type ListingDatum = {
  owner?: string;
  seller?: string;
  beneficier?: string;
  price?: string;
  amount?: string | number;
  payouts?: Array<{ amount?: string }>;
};

function listingSeller(datum: ListingDatum): string {
  const candidate = [datum.beneficier, datum.owner, datum.seller].find(
    (value) =>
      typeof value === "string" &&
      value.trim() &&
      !isVenueScriptAddress(value.trim()),
  );
  return candidate?.trim() ?? "unknown";
}

function listingPrice(utxo: RawUtxo): { price: string; seller: string } | null {
  const datum = normalizeMarketDatum(utxo.datum) as ListingDatum;
  const fromPayouts = datum.payouts?.reduce(
    (s, p) => s + BigInt(p.amount ?? "0"),
    0n,
  );
  const price =
    (datum.amount != null ? String(datum.amount) : undefined) ??
    datum.price ??
    (fromPayouts && fromPayouts > 0n ? fromPayouts.toString() : undefined);
  if (!price) return null;
  return { price, seller: listingSeller(datum) };
}

function listingFromEscrowDatum(venue: Venue, utxo: RawUtxo): Listing | null {
  const escrow = decodeEscrowListingDatum(utxo.datum);
  if (!escrow) return null;
  const network = readAppNetwork(process.env.NEXT_PUBLIC_NETWORK);
  return baseListing(
    venue,
    utxo,
    escrow.price.toString(),
    enterpriseFromKeyHashHex(escrow.sellerVkh, network),
  );
}

function txFns() {
  return {
    buildBuy: (listing: Listing, royaltyBps = 0n, royaltyAddress = "") =>
      buyIntent([listing], royaltyBps, royaltyAddress),
    buildUnlist: (listing: Listing) => unlistIntent([listing]),
    buildMigrate: (listing: Listing) => migrateIntent(listing),
    buildOffer: (
      amountLovelace: string,
      target: OfferTarget,
      parties?: {
        offeror?: string;
        ownerAddress?: string;
        sellerAddress?: string;
        royalty?: SaleRoyalty;
        quantity?: string;
        chain?: ChainId;
      },
    ) => offerIntent(amountLovelace, target, parties),
  };
}

/** Ask scripts are watched on every venue. Only these payment addresses lock bids. */
const OFFER_SCRIPT_ADDRESSES: Partial<Record<Venue, ReadonlySet<string>>> = {
  "jpg-v2": new Set([
    VENUE_ADDRESSES["jpg-v2-offers-v1"],
    VENUE_ADDRESSES["jpg-v2-offers-v1-enterprise"],
  ]),
  jamonbread: new Set(JAMONBREAD_OFFER_ADDRESSES),
};

/** True when the watch address is a bid/offer script (not a listing ask script). */
export function isOfferScriptAddress(address: string): boolean {
  for (const set of Object.values(OFFER_SCRIPT_ADDRESSES)) {
    if (set?.has(address)) return true;
  }
  return false;
}

function p2pAdapter(venue: Venue, addresses: string[]): Adapter {
  return {
    venue,
    addresses,
    decodeListing(utxo) {
      const parsed = listingPrice(utxo);
      if (!parsed) return null;
      return baseListing(venue, utxo, parsed.price, parsed.seller);
    },
    decodeOffer(utxo) {
      // A listing UTxO holds the NFT on an ask script. Treating that as a bid
      // records the ask price twice: once as a list, once as a bid.
      if (!OFFER_SCRIPT_ADDRESSES[venue]?.has(utxo.address)) return null;
      const datum = normalizeMarketDatum(utxo.datum) as ListingDatum & {
        assetName?: string;
        policyId?: string;
      };
      const fromUnit = utxo.assets[0]?.unit;
      const policyId = datum.policyId ?? fromUnit?.slice(0, 56) ?? "";
      if (!policyId) return null;
      const assetName =
        datum.assetName ??
        (fromUnit && fromUnit.length > 56 ? fromUnit.slice(56) : undefined);
      const amountLovelace =
        datum.amount != null ? String(datum.amount) : datum.price != null ? String(datum.price) : null;
      if (!amountLovelace) return null;
      return {
        id: `${venue}-offer:${utxo.txHash}#${utxo.index}`,
        venue,
        chain: "cardano",
        utxo: { txHash: utxo.txHash, index: utxo.index },
        kind: "asset",
        policyId,
        assetName,
        amountLovelace,
        offeror: datum.beneficier ?? datum.owner ?? "unknown",
      };
    },
    ...txFns(),
  };
}

function escrowMarketAdapter(venue: Venue, addresses: string[]): Adapter {
  const base = p2pAdapter(venue, addresses);
  return {
    ...base,
    decodeListing(utxo) {
      return listingFromEscrowDatum(venue, utxo) ?? base.decodeListing(utxo);
    },
  };
}

export const jpgV2: Adapter = p2pAdapter("jpg-v2", [
  VENUE_ADDRESSES["jpg-v2"],
  VENUE_ADDRESSES["jpg-v2-enterprise"],
  VENUE_ADDRESSES["jpg-v2-buysell"],
  VENUE_ADDRESSES["jpg-v2-offers-v1"],
  VENUE_ADDRESSES["jpg-v2-offers-v1-enterprise"],
]);

export const jpgV3: Adapter = {
  ...p2pAdapter("jpg-v3", [...JPG_V3_ADDRESSES]),
};

export const wayup: Adapter = p2pAdapter("wayup", [...WAYUP_ADDRESSES]);

export const flipr: Adapter = escrowMarketAdapter("flipr", [...FLIPR_ADDRESSES]);

export const jamonbread: Adapter = p2pAdapter("jamonbread", [
  ...JAMONBREAD_ADDRESSES,
]);

export const crashr: Adapter = p2pAdapter("crashr", [...CRASHR_ADDRESSES]);

export const tokhun: Adapter = p2pAdapter("tokhun", [...TOKHUN_ADDRESSES]);

export const cnftio: Adapter = escrowMarketAdapter("cnftio", [...CNFTIO_ADDRESSES]);

export const genesishouse: Adapter = p2pAdapter("genesishouse", [
  ...GENESISHOUSE_ADDRESSES,
]);

export const tokenriot: Adapter = p2pAdapter("tokenriot", [
  ...TOKENRIOT_ADDRESSES,
]);

export const aggro: Adapter = {
  venue: "aggro",
  addresses: [],
  decodeListing(utxo) {
    const chain = decodeAskDatum(utxo.datum);
    if (chain) {
      const network = readAppNetwork(process.env.NEXT_PUBLIC_NETWORK);
      return baseListing(
        "aggro",
        utxo,
        chain.price.toString(),
        addressFromPaymentStake(chain.sellerVkh, chain.stakeHex, network),
      );
    }
    const datum = normalizeMarketDatum(utxo.datum) as ListingDatum;
    if (!datum.seller && !datum.owner && datum.price == null && datum.amount == null) {
      return null;
    }
    const parsed = listingPrice(utxo);
    if (!parsed) return null;
    return baseListing("aggro", utxo, parsed.price, parsed.seller);
  },
  decodeOffer(utxo) {
    const chain = decodeBidDatum(utxo.datum);
    if (chain) {
      const network = readAppNetwork(process.env.NEXT_PUBLIC_NETWORK);
      return {
        id: `aggro-offer:${utxo.txHash}#${utxo.index}`,
        venue: "aggro" as const,
        chain: "cardano" as const,
        utxo: { txHash: utxo.txHash, index: utxo.index },
        kind: chain.kind,
        policyId: chain.policyId,
        assetName: chain.kind === "asset" ? chain.assetName : undefined,
        amountLovelace: chain.amount.toString(),
        offeror: addressFromPaymentStake(chain.offerorVkh, chain.stakeHex, network),
      };
    }
    const datum = normalizeMarketDatum(utxo.datum) as {
      offeror?: string;
      policyId?: string;
      assetName?: string;
      amount?: string | number;
      kind?: "asset" | "collection";
    };
    if (!datum.offeror || !datum.policyId) return null;
    const amountLovelace = datum.amount != null ? String(datum.amount) : null;
    if (!amountLovelace) return null;
    return {
      id: `aggro-offer:${utxo.txHash}#${utxo.index}`,
      venue: "aggro",
      chain: "cardano",
      utxo: { txHash: utxo.txHash, index: utxo.index },
      kind: datum.kind ?? "asset",
      policyId: datum.policyId,
      assetName: datum.assetName,
      amountLovelace,
      offeror: datum.offeror,
    };
  },
  ...txFns(),
};

export const adapters: Record<Venue, Adapter> = {
  aggro,
  "jpg-v2": jpgV2,
  "jpg-v3": jpgV3,
  wayup,
  flipr,
  jamonbread,
  crashr,
  tokhun,
  cnftio,
  genesishouse,
  tokenriot,
};

export function adapterForAddress(address: string): Adapter | null {
  const venue = venueFromAddress(address);
  if (venue) return adapters[venue];
  return (
    Object.values(adapters).find((a) => a.addresses.includes(address)) ?? null
  );
}

/**
 * Cardano venue adapters only. Bitcoin / Dogecoin get their own
 * decoder maps (PSBT listings) registered beside this - never
 * routed through CIP-30 or these Plutus script addresses.
 */
export function adaptersForChain(
  chain: ChainId,
): Record<Venue, Adapter> | null {
  return chain === "cardano" ? adapters : null;
}

export function describeVenue(venue: Venue): string {
  return VENUE_LABEL[venue];
}
