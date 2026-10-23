import { resolveComposableValueBasket, checkComposableValueListing, type ComposableValueBasket } from "./composable-value-basket.ts";
import { parseJpgValueAsk, jpgValueSourceFromUtxo, jpgValueAskDatum } from "./jpg-value-ask.ts";
import { parseJpgGeneralValue } from "./jpg-general-value.ts";
import { Address, Assets, Bytes, Data, DatumHash, PlutusV1, PlutusV2, PlutusV3, ScriptHash, TransactionHash, TransactionInput, type UTxO } from "@evolution-sdk/evolution";
import { marketProfileByHash, marketProfileCan, type Listing, type MarketAction, type MarketProfile } from "@aggro/types";
import type { ChainClient } from "./evolution.ts";
import type { NetworkId } from "./network.ts";
import { parseAskDatum } from "./plutus-data.ts";
import { addressFromPaymentStake } from "./scripts.ts";
import { authenticateDatum, type AuthenticatedDatum } from "./datum-witness.ts";
import { classifyJpgOrder, parseJpgDatum, type JpgDatum, type JpgOrder } from "./jpg-market.ts";
import { jabAddressToBech32, jabOrderAddressMatches, parseJabInstantBuyDatum, parseJabOfferDatum, planJabBuy, type JabInstantBuyDatum, type JabOfferDatum } from "./jab-market.ts";
import { classifyWayupOrder, parseWayupDatum, wayupOrderAddressMatches, type WayupDatum, type WayupOrder } from "./wayup-market.ts";
import { TOKENRIOT_CONFIG_HASH, TOKENRIOT_CONFIG_UNIT, authenticateTokenRiotConfig, authenticateTokenRiotOrder, tokenRiotPayToAddress, type TokenRiotAuthenticatedConfig, type TokenRiotAuthenticatedOrder, type TokenRiotInput } from "./tokenriot-market.ts";
import { rawInlineDatum } from "./public-provider.ts";
import { parseForeignRecovery, type ForeignRecovery } from "./foreign-recovery.ts";
import { legacyNamedOrder } from "./legacy-named-value.ts";
import { marketOrderManifestKey } from "./market-order-manifest.ts";
import { legacyMarketAskPrice, legacyMarketProfileForAddress, parseLegacyMarketDatum, parseLegacyJpgOrder, planLegacyBuy, type LegacyMarketDatum } from "./legacy-market.ts";

export type ListingFields = { sellerVkh: string; policyId: string; assetName: string; price: bigint; sellerAddress?: string; stakeHex?: string | null; maxRoyaltyBps?: bigint };
export type VenueScript = PlutusV1.PlutusV1 | PlutusV2.PlutusV2 | PlutusV3.PlutusV3;
export type VenueScriptCache = Map<string, VenueScript>;
export type ResolvedVenueOrder = { valueBasket?: ComposableValueBasket; profile: MarketProfile; script: VenueScript; data: Data.Data; datumWitness?: AuthenticatedDatum; recovery?: ForeignRecovery; jpgDatum?: JpgDatum; jpg?: JpgOrder; jabAsk?: JabInstantBuyDatum; jabOffer?: JabOfferDatum; wayupDatum?: WayupDatum; wayup?: WayupOrder; tokenRiot?: TokenRiotAuthenticatedOrder; tokenRiotConfiguration?: { utxo: UTxO.UTxO; authenticated: TokenRiotAuthenticatedConfig }; legacy?: LegacyMarketDatum; legacyAsk?: { unit: string; price: bigint } };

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
  if(resolved.valueBasket){checkComposableValueListing(listing,resolved.valueBasket);const o=resolved.valueBasket.order;return withListingAsset({sellerVkh:o.manifest.makerAuthority,sellerAddress:o.manifest.refundAddress,policyId:listing.asset.policyId,assetName:listing.asset.assetName,price:o.price},listing);}
  if (resolved.legacyAsk && resolved.legacy) {
    const { unit, price } = resolved.legacyAsk;
    return withListingAsset({ sellerVkh: resolved.legacy.owner, policyId: unit.slice(0, 56), assetName: unit.slice(56), price }, listing);
  }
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
  if (resolved.wayup) {
    const order = resolved.wayup, payment = Address.fromBech32(order.sellerAddress).paymentCredential;
    if (payment._tag !== "KeyHash") fail("Wayup seller payout requires a payment-key address.");
    // The seller payment key is deliberately separate from the datum's cancel
    // owner, which can be this address's stake key.
    return withListingAsset({ sellerVkh: Bytes.toHex(payment.hash), sellerAddress: order.sellerAddress, policyId: order.unit.slice(0, 56), assetName: order.unit.slice(56), price: order.price }, listing);
  }
  if (resolved.tokenRiot) {
    const order = resolved.tokenRiot;
    if (order.datum.kind !== "ask" || order.input.assets.length !== 1 || BigInt(order.input.assets[0]!.quantity) !== 1n) fail("Token Riot requires a single-NFT Swappable ask.");
    const unit = order.input.assets[0]!.unit;
    return withListingAsset({ sellerVkh: order.datum.owner.payment, sellerAddress: tokenRiotPayToAddress(order.datum.owner), policyId: unit.slice(0, 56), assetName: unit.slice(56), price: order.datum.payment.policyId === "" ? order.datum.payment.amount : 0n }, listing);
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

/** Only the public provider's original chain CBOR can authenticate these inline datums. */
export function tokenRiotInputFromUtxo(utxo: UTxO.UTxO): TokenRiotInput {
  const raw = rawInlineDatum(utxo);
  if (utxo.datumOption?._tag !== "InlineDatum" || !raw) fail("Token Riot requires original authenticated inline datum CBOR from the chain provider.");
  return { txHash: TransactionHash.toHex(utxo.transactionId), index: Number(utxo.index), address: Address.toBech32(utxo.address), lovelace: Assets.lovelaceOf(utxo.assets), assets: Assets.getUnits(utxo.assets).filter(unit => unit !== "lovelace").map(unit => ({ unit, quantity: Assets.getByUnit(utxo.assets, unit) })), datumType: "inline", datumCbor: raw.cbor, ...(raw.hash ? { datumHash: raw.hash } : {}) };
}

/** Resolve the singleton by unit, then authenticate a fresh exact-outref read. */
export async function resolveTokenRiotConfiguration(client: ChainClient, network: NetworkId, cache: VenueScriptCache): Promise<{ utxo: UTxO.UTxO; authenticated: TokenRiotAuthenticatedConfig }> {
  const discovered = await client.getUtxoByUnit(TOKENRIOT_CONFIG_UNIT);
  const first = authenticateTokenRiotConfig(tokenRiotInputFromUtxo(discovered), network);
  const rows = await client.getUtxosByOutRef([new TransactionInput.TransactionInput({ transactionId: discovered.transactionId, index: discovered.index })]);
  if (rows.length !== 1) fail("Token Riot configuration reference is no longer live.");
  const utxo = rows[0]!, authenticated = authenticateTokenRiotConfig(tokenRiotInputFromUtxo(utxo), network);
  if (authenticated.input.txHash !== first.input.txHash || authenticated.input.index !== first.input.index || authenticated.input.address !== first.input.address || authenticated.input.lovelace !== first.input.lovelace || authenticated.datumCbor !== first.datumCbor || authenticated.datumHash !== first.datumHash) fail("Token Riot configuration changed during resolution. Refresh before signing.");
  const script = await resolveVenueScript(client, utxo, cache, network);
  if (script._tag !== "PlutusV2" || paymentScriptHash(utxo) !== TOKENRIOT_CONFIG_HASH) fail("Token Riot configuration script identity differs from its immutable deployment.");
  return { utxo, authenticated };
}

/** Match actual address/hash/language before consulting catalog capabilities. Request fields cannot select an ABI. */
export async function resolveVenueOrder(client: ChainClient, utxo: UTxO.UTxO, expected: { venue: string; marketProfile?: string; marketAddress?: string; marketOwnerKey?: string; marketOrder?: Listing["marketOrder"]; recoveryOnly?: boolean }, network: NetworkId, action: MarketAction, cache: VenueScriptCache): Promise<ResolvedVenueOrder> {
  if (expected.recoveryOnly && action !== "unlist" && action !== "cancelOffer") fail("This source permits full-value owner recovery only.");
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
  if(!expected.recoveryOnly && expected.marketOrder && (profile.id==="jpg-v3-ask"||profile.id==="wayup-ask") && (action==="buy"||action==="unlist")){result.valueBasket=resolveComposableValueBasket(utxo,datumWitness,profile.id);if(result.valueBasket.kind==="wayup")result.wayupDatum=result.valueBasket.order.wayup;return result;}
  if (expected.recoveryOnly && !legacyMarketProfileForAddress(Address.toBech32(utxo.address), network)) {
    const recovery = parseForeignRecovery(data, profile.id, network);
    if (!recovery || expected.marketOwnerKey !== undefined && expected.marketOwnerKey !== recovery.owner) fail("The source has no authenticated owner recovery branch.");
    result.recovery = recovery;
    if (recovery.authority === "payment-or-stake") result.wayupDatum = { owner: recovery.owner, payouts: [] };
    return result;
  }
  const legacyProfile = legacyMarketProfileForAddress(Address.toBech32(utxo.address), network);
  if (legacyProfile) {
    if (utxo.index < 0n || utxo.index > 65535n) fail("Legacy source output index exceeds the supported bound.");
    const settlement = (action === "buy" && ["jpg-legacy-buysell", "jpg-legacy-offers", "genesis-v1", "genesis-v2", "genesis-v3", "genesis-v4", "flipr-v1", "flipr-v2"].includes(legacyProfile)) || (action === "acceptOffer" && legacyProfile === "jpg-legacy-offers");
    if (script._tag !== "PlutusV1" || utxo.datumOption?._tag !== "DatumHash" || !datumWitness || legacyProfile !== profile.id || (!settlement && action !== "unlist" && action !== "cancelOffer")) fail("This legacy action has no verified V1 settlement adapter.");
    const datum = parseLegacyMarketDatum(data, legacyProfile);
    if (!datum) fail("The live legacy datum does not match its exact versioned ABI.");
    result.legacy = datum;
    if (expected.marketOwnerKey !== undefined && expected.marketOwnerKey !== datum.owner) fail("Legacy owner changed. Refresh the source order before signing.");
    if (legacyProfile === "jpg-legacy-offers") {
      const order = parseLegacyJpgOrder({ profile: legacyProfile, sourceAddress: Address.toBech32(utxo.address), datumType: "hash", datumCbor: datumWitness.cbor, datumHash: datumWitness.hash, inputLovelace: Assets.lovelaceOf(utxo.assets), inputAssets: Assets.getUnits(utxo.assets).filter(unit => unit !== "lovelace").map(unit => ({ unit, quantity: Assets.getByUnit(utxo.assets, unit).toString() })), network }), parsed = order;
      if (!parsed || !order || (action === "cancelOffer" || action === "acceptOffer" ? order.kind !== "offer" : order.kind !== "ask")) fail("This legacy JPG order is not the requested existing ask or offer.");
      result.jpgDatum = parsed;
      result.jpg = order;
      if (order.kind === "ask") result.legacyAsk = { unit: order.unit, price: order.price };
    } else {
      const assets = Assets.getUnits(utxo.assets).filter(unit => unit !== "lovelace").map(unit => ({ unit, quantity: Assets.getByUnit(utxo.assets, unit).toString() }));
      const price = action === "buy" ? planLegacyBuy({ datum, inputLovelace: Assets.lovelaceOf(utxo.assets), inputAssets: assets }).price : legacyMarketAskPrice(data, legacyProfile, assets);
      if ((action !== "unlist" && action !== "buy") || price === null) fail("This legacy action requires its reviewed single-NFT ADA ask form.");
      result.legacyAsk = { unit: datum.sale ? datum.sale.policyId+datum.sale.assetName : assets[0]!.unit, price };
      if (datum.sale && assets.length>1) {
       const {manifest,recoveryOnly}=legacyNamedOrder(utxo,datumWitness.cbor,datum);
       if(!!expected.recoveryOnly!==recoveryOnly)fail("Legacy named recovery mode differs from its authenticated source.");
       if (!expected.marketOrder || marketOrderManifestKey(expected.marketOrder)!==marketOrderManifestKey(manifest)) fail("Legacy named NFT complete source review differs.");
      }
    }
  } else if (profile.abi === "jpg-v2-swap" || profile.abi === "jpg-v3-ask") {
    let datum = parseJpgDatum(data, profile.abi, network);
    if (!datum && action === "unlist" && profile.id === "jpg-v2-swap" && expected.marketOrder) {
      const order = parseJpgGeneralValue(jpgValueSourceFromUtxo(utxo, datumWitness));
      datum = { abi: "jpg-v2-swap", owner: order.manifest.makerAuthority, payouts: order.manifest.obligations.map(row => ({ address: row.address, lovelace: BigInt(row.exact.lovelace), tokens: new Map((row.exact.assets ?? []).map(a => [a.unit, BigInt(a.quantity)])), wildcards: new Map((row.wildcards ?? []).map(w => [w.policyId, BigInt(w.quantity)])) })) };
    }
    if (!datum && action === "unlist" && profile.id === "jpg-v2-swap") {
      datum = jpgValueAskDatum(parseJpgValueAsk(jpgValueSourceFromUtxo(utxo,datumWitness)));
    }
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
  } else if (profile.abi === "wayup-v2") {
    if (!wayupOrderAddressMatches(Address.toBech32(utxo.address), network)) fail("Wayup listing has an unsupported script address.");
    const datum = parseWayupDatum(data, network);
    if (!datum) fail("The live Wayup datum does not match its pinned ABI.");
    const order = classifyWayupOrder(datum, utxo.assets);
    if (!order || (action !== "buy" && action !== "unlist" && action !== "migrate")) fail("Wayup supports only the reviewed single-NFT ADA buy and owner recovery forms.");
    result.wayupDatum = datum;
    result.wayup = order;
    if (expected.marketOwnerKey !== undefined && expected.marketOwnerKey !== datum.owner) fail("Wayup owner changed. Refresh the live order before signing.");
  } else if (profile.abi === "tokenriot-v2") {
    const order = authenticateTokenRiotOrder(tokenRiotInputFromUtxo(utxo), network);
    const d = order.datum;
    if (d.kind === "ask") {
      if ((action !== "buy" && action !== "unlist" && action !== "acceptOffer") || order.input.assets.length !== 1 || BigInt(order.input.assets[0]!.quantity) !== 1n || d.payment.amount <= 0n || (d.payment.policyId === "" && (d.payment.assetName !== "" || d.payment.anyToken !== 0n))) fail("Token Riot requires a positive single-NFT Swappable ask.");
    } else if (action !== "acceptOffer" && action !== "cancelOffer") fail("Token Riot bound Offering requires paired acceptance or owner cancellation.");
    if (expected.marketOwnerKey !== undefined && expected.marketOwnerKey !== d.owner.payment) fail("Token Riot owner changed. Refresh before signing.");
    result.tokenRiot = order;
    if (action === "buy" || action === "acceptOffer") result.tokenRiotConfiguration = await resolveTokenRiotConfiguration(client, network, cache);
  } else fail("This script's transaction adapter remains disabled pending independent acceptance evidence.");
  return result;
}

export function venueOrderOwner(resolved: ResolvedVenueOrder): { key: string; address?: string } {
  if(resolved.valueBasket)return {key:resolved.valueBasket.order.manifest.makerAuthority,address:resolved.valueBasket.order.manifest.refundAddress};
  if (resolved.recovery) return { key: resolved.recovery.owner, address: resolved.recovery.address };
  if (resolved.legacy) return { key: resolved.legacy.owner };
  if (resolved.tokenRiot) return { key: resolved.tokenRiot.datum.owner.payment, address: tokenRiotPayToAddress(resolved.tokenRiot.datum.owner) };
  if (resolved.wayup) return { key: resolved.wayup.owner, address: resolved.wayup.sellerAddress };
  const jpg = resolved.jpgDatum ?? resolved.jpg;
  if (jpg) return { key: jpg.owner, address: jpg.payouts.find(payout => { const credential = Address.fromBech32(payout.address).paymentCredential; return credential._tag === "KeyHash" && Bytes.toHex(credential.hash) === jpg.owner; })?.address };
  const owner = resolved.jabAsk?.seller ?? resolved.jabOffer?.offeror;
  if (owner) return { key: owner.payment.hash, address: jabAddressToBech32(owner) };
  fail("Marketplace owner could not be derived from its authenticated datum.");
}
