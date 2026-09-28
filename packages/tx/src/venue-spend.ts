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
import { bytesToHex } from "./hex.ts";
import { marketDatumFromData } from "./market-datum.ts";
import { blockfrostBaseUrl, blockfrostProjectId, type NetworkId } from "./network.ts";
import {
  cnftioRedeemer,
  marketRedeemer,
  parseAskDatum,
  parseEscrowListingDatum,
  tokhunRedeemer,
} from "./plutus-data.ts";
import { enterpriseFromKeyHashHex, paymentKeyHashHex } from "./scripts.ts";

export type ListingFields = {
  sellerVkh: string;
  policyId: string;
  assetName: string;
  price: bigint;
  sellerAddress?: string;
};

export type VenueSpendProfile = "escrow" | "payout" | "tokhun";

export type VenueRedeemerProfile = "market" | "cnftio" | "tokhun";

type VenueSpendConfig = {
  spend: VenueSpendProfile;
  redeemer: VenueRedeemerProfile;
};

const ESCROW_VENUES = new Set<Venue>(["flipr", "cnftio"]);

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

function asConstr(data: Data.Data): Data.Constr | null {
  return data instanceof Data.Constr ? data : null;
}

function hexField(data: Data.Data): string | null {
  return data instanceof Uint8Array ? bytesToHex(data) : null;
}

function inlineDatumData(utxo: UTxO.UTxO): Data.Data | null {
  const option = utxo.datumOption;
  if (option && option._tag === "InlineDatum") return option.data;
  return null;
}

function payoutFields(data: Data.Data): ListingFields | null {
  const mapped = marketDatumFromData(data);
  const price = mapped.price ?? mapped.amount;
  if (!price || BigInt(price) <= 0n) return null;
  const sellerAddress = mapped.owner ?? mapped.seller ?? mapped.beneficier;
  if (!sellerAddress) return null;
  const body = asConstr(data);
  let policyId = mapped.policyId ?? "";
  let assetName = mapped.assetName ?? "";
  if ((!policyId || assetName === "") && body) {
    for (const field of body.fields) {
      const hex = hexField(field);
      if (!hex) continue;
      if (hex.length === 56 && !policyId) policyId = hex;
      else if (hex.length > 0 && hex.length < 56 && !assetName) assetName = hex;
    }
  }
  if (!policyId) return null;
  let sellerVkh = "";
  try {
    sellerVkh = paymentKeyHashHex(sellerAddress);
  } catch {
    const vkh = body
      ? body.fields.map(hexField).find((hex) => hex?.length === 56)
      : null;
    if (!vkh) return null;
    sellerVkh = vkh;
  }
  return {
    sellerVkh,
    policyId,
    assetName,
    price: BigInt(price),
    sellerAddress,
  };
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

function fallbackFields(listing: Listing): ListingFields {
  try {
    return {
      sellerVkh: paymentKeyHashHex(listing.seller),
      policyId: listing.asset.policyId,
      assetName: listing.asset.assetName,
      price: BigInt(listing.priceLovelace),
      sellerAddress: listing.seller.startsWith("addr") ? listing.seller : undefined,
    };
  } catch {
    fail("Listing datum is missing a seller payment key.");
  }
}

export function venueSpendConfig(venue: Venue): VenueSpendConfig {
  const config = VENUE_SPEND[venue];
  if (!config) fail(`Cannot spend ${venue} listings with this builder.`);
  return config;
}

function withListingAsset(fields: ListingFields, listing: Listing): ListingFields {
  return {
    ...fields,
    policyId: fields.policyId || listing.asset.policyId,
    assetName: fields.assetName || listing.asset.assetName,
  };
}

export function listingFieldsFrom(utxo: UTxO.UTxO, listing: Listing): ListingFields {
  const data = inlineDatumData(utxo);
  if (data) {
    if (listing.venue === "aggro") {
      const ask = parseAskDatum(data);
      if (ask) {
        return withListingAsset(
          {
            sellerVkh: ask.sellerVkh,
            policyId: ask.policyId,
            assetName: ask.assetName,
            price: ask.price,
          },
          listing,
        );
      }
    }
    const config = venueSpendConfig(listing.venue);
    if (config.spend === "escrow" || ESCROW_VENUES.has(listing.venue)) {
      const escrow = escrowFields(data);
      if (escrow) return withListingAsset(escrow, listing);
    }
    const payout = payoutFields(data);
    if (payout) return withListingAsset(payout, listing);
  }
  return fallbackFields(listing);
}

export function sellerPayAddress(
  fields: ListingFields,
  listing: Listing,
  network: NetworkId,
): string {
  if (fields.sellerAddress?.startsWith("addr")) return fields.sellerAddress;
  if (listing.seller.startsWith("addr")) return listing.seller;
  return enterpriseFromKeyHashHex(fields.sellerVkh, network);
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

function scriptVersionByte(cbor: Uint8Array): number {
  if (cbor[0] === 0x59) return cbor[3] ?? 1;
  if (cbor[0] === 0x58) return cbor[2] ?? 1;
  return cbor[0] ?? 1;
}

export function scriptFromBlockfrostCbor(hex: string): PlutusV2.PlutusV2 | PlutusV3.PlutusV3 {
  const bytes = Bytes.fromHex(hex.trim());
  const version = scriptVersionByte(bytes);
  if (version >= 2) {
    return new PlutusV3.PlutusV3({ bytes });
  }
  return new PlutusV2.PlutusV2({ bytes });
}

type ScriptCache = Map<string, PlutusV2.PlutusV2 | PlutusV3.PlutusV3>;

async function fetchScriptCbor(
  network: NetworkId,
  scriptHash: string,
): Promise<string> {
  const projectId = blockfrostProjectId(network)?.trim();
  const baseUrl = blockfrostBaseUrl(network);
  if (!projectId) {
    fail("Cannot resolve marketplace script without Blockfrost access.");
  }
  const res = await fetch(`${baseUrl}/scripts/${scriptHash}/cbor`, {
    headers: { project_id: projectId },
    cache: "no-store",
  });
  if (!res.ok) {
    fail("Could not load the marketplace script for this listing.");
  }
  const body = (await res.json()) as { cbor?: string };
  const cbor = body.cbor?.trim();
  if (!cbor) fail("Could not load the marketplace script for this listing.");
  return cbor;
}

function scriptFromRef(
  ref: PlutusV2.PlutusV2 | PlutusV3.PlutusV3,
): PlutusV2.PlutusV2 | PlutusV3.PlutusV3 {
  if (ref._tag === "PlutusV3") {
    return new PlutusV3.PlutusV3({ bytes: ref.bytes });
  }
  return new PlutusV2.PlutusV2({ bytes: ref.bytes });
}

export async function resolveVenueScript(
  _client: ChainClient,
  utxo: UTxO.UTxO,
  cache: ScriptCache,
  network: NetworkId,
): Promise<PlutusV2.PlutusV2 | PlutusV3.PlutusV3> {
  const ref = utxo.scriptRef;
  if (ref && (ref._tag === "PlutusV2" || ref._tag === "PlutusV3")) {
    return scriptFromRef(ref);
  }
  const hash = paymentScriptHash(utxo);
  const hit = cache.get(hash);
  if (hit) return hit;
  const script = scriptFromBlockfrostCbor(await fetchScriptCbor(network, hash));
  cache.set(hash, script);
  return script;
}
