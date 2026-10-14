import {
  Bytes,
  Data,
  PlutusV2,
  PlutusV3,
  ScriptHash,
  type UTxO,
} from "@evolution-sdk/evolution";
import type { Listing, Venue } from "@aggro/types";
import type { ChainClient } from "./evolution.ts";
import type { NetworkId } from "./network.ts";
import {
  cnftioRedeemer,
  marketRedeemer,
  parseAskDatum,
  parseEscrowListingDatum,
  tokhunRedeemer,
} from "./plutus-data.ts";
import { addressFromPaymentStake } from "./scripts.ts";

export type ListingFields = {
  sellerVkh: string;
  policyId: string;
  assetName: string;
  price: bigint;
  sellerAddress?: string;
  stakeHex?: string | null;
  maxRoyaltyBps?: bigint;
};

export type VenueSpendProfile = "escrow" | "payout" | "tokhun";

export type VenueRedeemerProfile = "market" | "cnftio" | "tokhun";

type VenueSpendConfig = {
  spend: VenueSpendProfile;
  redeemer: VenueRedeemerProfile;
};

const VENUE_SPEND: Record<Venue, VenueSpendConfig | null> = {
  aggro: null,
  "jpg-v2": { spend: "payout", redeemer: "market" },
  "jpg-v3": { spend: "payout", redeemer: "market" },
  wayup: { spend: "payout", redeemer: "market" },
  flipr: { spend: "escrow", redeemer: "market" },
  jamonbread: { spend: "payout", redeemer: "market" },
  crashr: { spend: "payout", redeemer: "market" },
  tokhun: { spend: "payout", redeemer: "tokhun" },
  cnftio: { spend: "escrow", redeemer: "cnftio" },
  genesishouse: { spend: "payout", redeemer: "market" },
  tokenriot: { spend: "payout", redeemer: "market" },
};

function fail(message: string): never {
  throw new Error(message);
}

function inlineDatumData(utxo: UTxO.UTxO): Data.Data | null {
  const option = utxo.datumOption;
  if (option && option._tag === "InlineDatum") return option.data;
  return null;
}

function escrowFields(data: Data.Data): ListingFields | null {
  const parsed = parseEscrowListingDatum(data);
  if (!parsed) return null;
  return {
    sellerVkh: parsed.sellerVkh,
    policyId: parsed.policyId,
    assetName: parsed.assetName,
    price: parsed.price,
  };
}

export function venueSpendConfig(venue: Venue): VenueSpendConfig {
  const config = VENUE_SPEND[venue];
  if (!config) fail(`Cannot spend ${venue} listings with this builder.`);
  return config;
}

function withListingAsset(fields: ListingFields, listing: Listing): ListingFields {
  if (!fields.assetName || !fields.policyId || fields.assetName !== listing.asset.assetName || fields.policyId !== listing.asset.policyId) {
    fail("The listing asset does not match the live datum.");
  }
  return fields;
}

export function listingFieldsFrom(utxo: UTxO.UTxO, listing: Listing): ListingFields {
  const data = inlineDatumData(utxo);
  if (!data) fail("Listing has no inline datum. Refusing to use the request body.");
  if (listing.venue === "aggro") {
    const ask = parseAskDatum(data);
    if (!ask) fail("Aggro ask datum could not be read.");
    if (ask.price !== BigInt(listing.priceLovelace)) {
      fail(`Listing price changed. Live price: ${ask.price} lovelace.`);
    }
    return withListingAsset(
      {
        sellerVkh: ask.sellerVkh,
        policyId: ask.policyId,
        assetName: ask.assetName,
        price: ask.price,
        stakeHex: ask.stakeHex,
        maxRoyaltyBps: ask.maxRoyaltyBps,
      },
      listing,
    );
  }
  const config = venueSpendConfig(listing.venue);
  if (config.spend === "payout" || config.spend === "tokhun") {
    fail(
      "Buy, unlist, and migrate on this venue stay off until its datum layout is pinned to the script.",
    );
  }
  const escrow = escrowFields(data);
  if (!escrow) fail("Escrow datum does not include the seller and price.");
  if (escrow.price !== BigInt(listing.priceLovelace)) {
    fail(`Listing price changed. Live price: ${escrow.price} lovelace.`);
  }
  return withListingAsset(escrow, listing);
}

export function sellerPayAddress(fields: ListingFields, _listing: Listing, network: NetworkId): string {
  return addressFromPaymentStake(fields.sellerVkh, fields.stakeHex, network);
}

export function venueRedeemer(
  venue: Venue,
  action: "buy" | "cancel",
): Data.Data {
  const profile = venueSpendConfig(venue).redeemer;
  if (profile === "cnftio") {
    return action === "buy" ? cnftioRedeemer.buy() : cnftioRedeemer.cancel();
  }
  if (profile === "tokhun") {
    return action === "buy" ? tokhunRedeemer.buy() : tokhunRedeemer.cancel();
  }
  return action === "buy" ? marketRedeemer.buy() : marketRedeemer.cancel();
}

export function paymentScriptHash(utxo: UTxO.UTxO): string {
  const credential = utxo.address.paymentCredential;
  if (credential._tag !== "ScriptHash") {
    fail("That UTxO is not locked at a marketplace script.");
  }
  return ScriptHash.toHex(credential);
}

export function scriptFromCbor(hex: string, type: "plutusV2" | "plutusV3"): PlutusV2.PlutusV2 | PlutusV3.PlutusV3 {
  const bytes = Bytes.fromHex(hex.trim());
  if (type === "plutusV3") return new PlutusV3.PlutusV3({ bytes });
  if (type === "plutusV2") return new PlutusV2.PlutusV2({ bytes });
  fail("Unsupported marketplace script language.");
}

type ScriptCache = Map<string, PlutusV2.PlutusV2 | PlutusV3.PlutusV3>;

function scriptFromRef(
  ref: PlutusV2.PlutusV2 | PlutusV3.PlutusV3,
): PlutusV2.PlutusV2 | PlutusV3.PlutusV3 {
  if (ref._tag === "PlutusV3") {
    return new PlutusV3.PlutusV3({ bytes: ref.bytes });
  }
  return new PlutusV2.PlutusV2({ bytes: ref.bytes });
}

export async function resolveVenueScript(
  client: ChainClient,
  utxo: UTxO.UTxO,
  cache: ScriptCache,
  _network: NetworkId,
): Promise<PlutusV2.PlutusV2 | PlutusV3.PlutusV3> {
  const hash = paymentScriptHash(utxo);
  const ref = utxo.scriptRef;
  if (ref && (ref._tag === "PlutusV2" || ref._tag === "PlutusV3")) {
    if (ScriptHash.toHex(ScriptHash.fromScript(ref)) !== hash) fail("Reference script does not match the spent address.");
    return scriptFromRef(ref);
  }
  const hit = cache.get(hash);
  if (hit) return hit;
  const resolved = await client.scriptByHash(hash);
  if (resolved.language !== "PlutusV2" && resolved.language !== "PlutusV3") fail("Unsupported marketplace script language.");
  const script = scriptFromCbor(resolved.cbor, resolved.language === "PlutusV3" ? "plutusV3" : "plutusV2");
  if (ScriptHash.toHex(ScriptHash.fromScript(script)) !== hash) fail("Marketplace script hash mismatch.");
  cache.set(hash, script);
  return script;
}
