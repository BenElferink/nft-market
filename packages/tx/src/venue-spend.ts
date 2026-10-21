import { Address, Assets, Bytes, Data, DatumHash, PlutusV1, PlutusV2, PlutusV3, ScriptHash, type UTxO } from "@evolution-sdk/evolution";
import { marketProfileByHash, marketProfileCan, type Listing, type MarketAction, type MarketProfile } from "@aggro/types";
import type { ChainClient } from "./evolution.ts";
import type { NetworkId } from "./network.ts";
import { parseAskDatum } from "./plutus-data.ts";
import { addressFromPaymentStake } from "./scripts.ts";
import { authenticateDatum, type AuthenticatedDatum } from "./datum-witness.ts";
import { classifyJpgOrder, parseJpgDatum, type JpgDatum, type JpgOrder } from "./jpg-market.ts";
import { jabAddressToBech32, jabOrderAddressMatches, parseJabInstantBuyDatum, parseJabOfferDatum, planJabBuy, type JabInstantBuyDatum, type JabOfferDatum } from "./jab-market.ts";

export type ListingFields = { sellerVkh: string; policyId: string; assetName: string; price: bigint; sellerAddress?: string; stakeHex?: string | null; maxRoyaltyBps?: bigint };
export type VenueScript = PlutusV1.PlutusV1 | PlutusV2.PlutusV2 | PlutusV3.PlutusV3;
export type VenueScriptCache = Map<string, VenueScript>;
export type ResolvedVenueOrder = { profile: MarketProfile; script: VenueScript; data: Data.Data; datumWitness?: AuthenticatedDatum; jpgDatum?: JpgDatum; jpg?: JpgOrder; jabAsk?: JabInstantBuyDatum; jabOffer?: JabOfferDatum };

function fail(message: string): never { throw new Error(message); }

function withListingAsset(fields: ListingFields, listing: Listing): ListingFields {
  if (fields.assetName !== listing.asset.assetName || fields.policyId !== listing.asset.policyId || listing.asset.unit !== fields.policyId + fields.assetName) fail("The listing asset does not match the live datum.");
  return fields;
}

export function listingFieldsFrom(utxo: UTxO.UTxO, listing: Listing, resolved?: ResolvedVenueOrder): ListingFields {
  if (listing.venue === "aggro") {
    const data = utxo.datumOption?._tag === "InlineDatum" ? utxo.datumOption.data : null;
    if (!data) fail("Listing has no inline datum. Refusing to use the request body.");
    const ask = parseAskDatum(data);
    if (!ask) fail("Aggro ask datum could not be read.");
    if (ask.price !== BigInt(listing.priceLovelace)) fail(`Listing price changed. Live price: ${ask.price} lovelace.`);
    return withListingAsset({ ...ask }, listing);
  }
  if (!resolved) fail("A foreign listing requires an authenticated script-specific spending profile.");
  if (resolved.jpg) {
    if (resolved.jpg.kind !== "ask") fail("This live output is an offer, not a single-NFT listing.");
    const order = resolved.jpg;
    const sellerAddress = order.payouts.find(payout => {
      const credential = Address.fromBech32(payout.address).paymentCredential;
      return credential._tag === "KeyHash" && Bytes.toHex(credential.hash) === order.owner;
    })?.address;
    return withListingAsset({ sellerVkh: order.owner, sellerAddress, policyId: order.unit.slice(0, 56), assetName: order.unit.slice(56), price: order.price }, listing);
  }
  if (resolved.jabAsk) {
    const plan = planJabBuy({ datum: resolved.jabAsk, inputLovelace: Assets.lovelaceOf(utxo.assets), inputAssets: Assets.getUnits(utxo.assets).filter(unit => unit !== "lovelace").map(unit => ({ unit, quantity: Assets.getByUnit(utxo.assets, unit) })) });
    return withListingAsset({ sellerVkh: resolved.jabAsk.seller.payment.hash, sellerAddress: plan.sellerAddress, policyId: plan.asset.policyId, assetName: plan.asset.assetName, price: plan.price }, listing);
  }
  fail("This script's listing ABI has no verified transaction adapter.");
}

export function sellerPayAddress(fields: ListingFields, _listing: Listing, network: NetworkId): string { return fields.sellerAddress ?? addressFromPaymentStake(fields.sellerVkh, fields.stakeHex, network); }

export function paymentScriptHash(utxo: UTxO.UTxO): string {
  const credential = utxo.address.paymentCredential;
  if (credential._tag !== "ScriptHash") fail("That UTxO is not locked at a marketplace script.");
  return ScriptHash.toHex(credential);
}

export function scriptFromCbor(hex: string, type: "plutusV1" | "plutusV2" | "plutusV3"): VenueScript {
  const bytes = Bytes.fromHex(hex.trim());
  if (type === "plutusV1") return new PlutusV1.PlutusV1({ bytes });
  if (type === "plutusV2") return new PlutusV2.PlutusV2({ bytes });
  if (type === "plutusV3") return new PlutusV3.PlutusV3({ bytes });
  fail("Unsupported marketplace script language.");
}

export async function resolveVenueScript(client: ChainClient, utxo: UTxO.UTxO, cache: VenueScriptCache, network: NetworkId): Promise<VenueScript> {
  if (utxo.address.networkId !== (network === "mainnet" ? 1 : 0)) fail("Marketplace output belongs to another network.");
  const hash = paymentScriptHash(utxo), hit = cache.get(hash);
  if (hit) return hit;
  const ref = utxo.scriptRef;
  let script: VenueScript;
  if (ref && (ref._tag === "PlutusV1" || ref._tag === "PlutusV2" || ref._tag === "PlutusV3")) script = scriptFromCbor(Bytes.toHex(ref.bytes), ref._tag === "PlutusV1" ? "plutusV1" : ref._tag === "PlutusV2" ? "plutusV2" : "plutusV3");
  else {
    const resolved = await client.scriptByHash(hash);
    if (resolved.language !== "PlutusV1" && resolved.language !== "PlutusV2" && resolved.language !== "PlutusV3") fail("Unsupported marketplace script language.");
    script = scriptFromCbor(resolved.cbor, resolved.language === "PlutusV1" ? "plutusV1" : resolved.language === "PlutusV2" ? "plutusV2" : "plutusV3");
  }
  if (ScriptHash.toHex(ScriptHash.fromScript(script)) !== hash) fail("Marketplace script hash mismatch.");
  cache.set(hash, script);
  return script;
}

/** Match actual address/hash/language before consulting catalog capabilities. Request fields cannot select an ABI. */
export async function resolveVenueOrder(client: ChainClient, utxo: UTxO.UTxO, expected: { venue: string; marketProfile?: string; marketAddress?: string }, network: NetworkId, action: MarketAction, cache: VenueScriptCache): Promise<ResolvedVenueOrder> {
  const script = await resolveVenueScript(client, utxo, cache, network), hash = paymentScriptHash(utxo);
  const profile = marketProfileByHash(hash, script._tag, network);
  if (!profile || profile.venue !== expected.venue || (expected.marketProfile && profile.id !== expected.marketProfile) || (expected.marketAddress && Address.toBech32(utxo.address) !== expected.marketAddress)) fail("The live marketplace output does not match its script-specific profile.");
  if (!marketProfileCan(profile.id, action)) fail(`This venue action remains disabled: ${profile.id} has no verified ${action} acceptance evidence.`);
  let data: Data.Data, datumWitness: AuthenticatedDatum | undefined;
  if (utxo.datumOption?._tag === "InlineDatum") data = utxo.datumOption.data;
  else if (utxo.datumOption?._tag === "DatumHash") {
    if (!client.datumByHash) fail("This provider cannot return original authenticated datum CBOR.");
    const hash = DatumHash.toHex(utxo.datumOption);
    datumWitness = authenticateDatum((await client.datumByHash(hash)).cbor, hash);
    data = datumWitness.data;
  } else fail("Marketplace output has no spending datum.");
  const result: ResolvedVenueOrder = { profile, script, data, datumWitness };
  if (profile.abi === "jpg-v2-swap" || profile.abi === "jpg-v3-ask") {
    const datum = parseJpgDatum(data, profile.abi, network);
    if (!datum) fail("The live JPG datum does not match its pinned ABI.");
    const jpg = classifyJpgOrder(datum, utxo.assets);
    if (!jpg && action !== "unlist") fail("This JPG output is a bundle, token swap, or ambiguous order; its actions remain disabled.");
    result.jpgDatum = datum;
    if (jpg) result.jpg = jpg;
  } else if (profile.abi === "jab-v2-ib") {
    if (!jabOrderAddressMatches(Address.toBech32(utxo.address), "buy")) fail("JOB listing has an unsupported script address.");
    const datum = parseJabInstantBuyDatum(data);
    if (!datum) fail("The live JOB listing datum does not match its pinned ABI.");
    result.jabAsk = datum;
  } else if (profile.abi === "jab-v2-offer") {
    if (!jabOrderAddressMatches(Address.toBech32(utxo.address), "offer")) fail("JOB offer has an unsupported script address.");
    const datum = parseJabOfferDatum(data);
    if (!datum) fail("The live JOB offer datum does not match its pinned ABI.");
    result.jabOffer = datum;
  } else fail("This script's transaction adapter remains disabled pending independent acceptance evidence.");
  return result;
}

export function venueOrderOwner(resolved: ResolvedVenueOrder): { key: string; address?: string } {
  const jpg = resolved.jpgDatum ?? resolved.jpg;
  if (jpg) return { key: jpg.owner, address: jpg.payouts.find(payout => { const credential = Address.fromBech32(payout.address).paymentCredential; return credential._tag === "KeyHash" && Bytes.toHex(credential.hash) === jpg.owner; })?.address };
  const owner = resolved.jabAsk?.seller ?? resolved.jabOffer?.offeror;
  if (owner) return { key: owner.payment.hash, address: jabAddressToBech32(owner) };
  fail("Marketplace owner could not be derived from its authenticated datum.");
}
