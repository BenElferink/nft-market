import { Address, Assets, Data, DatumHash, KeyHash, ScriptHash, Time, TransactionHash, mainnet, type Transaction, type UTxO } from "@evolution-sdk/evolution";
import type { Listing } from "@aggro/types";
import { transactionValidityDeadline } from "./transaction-validity.ts";
import type { ProtocolParameters } from "@evolution-sdk/evolution/sdk/provider/Provider";
import type { BuildWallet } from "./build-tx.ts";
import type { ChainClient } from "./evolution.ts";
import { authenticateDatum, datumWitnessPreimages, serializeDatumTransaction, transactionRedeemers, type AuthenticatedDatum } from "./datum-witness.ts";
import { assertPreparedForeignTerms, type ForeignSettlement } from "./foreign-settlement.ts";
import { jpgValuePaymentKey, jpgValueSourceFromUtxo } from "./jpg-value-ask.ts";
import { parseJpgV3Basket, planJpgV3Basket, type JpgV3Basket } from "./jpg-v3-basket.ts";
import { marketOrderManifestKey } from "./market-order-manifest.ts";
import { parseVenueValue, planVenueValue, type VenueValueOrder } from "./venue-value.ts";
import { feeQuoteServiceFee } from "./fees.ts";
import { contractRelease } from "./scripts.ts";
import { wayupCancellationAuthority } from "./wayup-market.ts";
import { approvedFeeAuthorizationKeys } from "./approved-release.ts";
import { legacyFeePolicy } from "./legacy-fee-authorization.ts";

export type ComposableValueBasket = { kind: "jpg-v3"; order: JpgV3Basket } | { kind: "wayup"; order: VenueValueOrder };
const id = (ref: { transactionId: TransactionHash.TransactionHash; index: bigint }) => `${TransactionHash.toHex(ref.transactionId)}#${ref.index}`;
const rawValue = (value: Assets.Assets) => JSON.stringify(Assets.getUnits(value).sort().map(unit => [unit, Assets.getByUnit(value, unit).toString()]));
const ordinary = (u: UTxO.UTxO, w: BuildWallet) => !u.datumOption && !u.scriptRef && u.address.networkId === 1 && jpgValuePaymentKey(Address.toBech32(u.address)) !== null && [w.changeAddress, ...w.addresses ?? []].some(a => jpgValuePaymentKey(a) === jpgValuePaymentKey(Address.toBech32(u.address)));

export function resolveComposableValueBasket(source: UTxO.UTxO, witness: AuthenticatedDatum | undefined, profile: string): ComposableValueBasket {
  const raw = jpgValueSourceFromUtxo(source, witness);
  if (profile === "jpg-v3-ask") return { kind: "jpg-v3", order: parseJpgV3Basket(raw) };
  const order = parseVenueValue(raw);
  if (profile !== "wayup-ask" || order.manifest.profile !== profile || !order.wayup) throw new Error("Only matrix-approved V3/Wayup complete sources compose.");
  return { kind: "wayup", order };
}

export function checkComposableValueListing(listing: Listing, basket: ComposableValueBasket): void {
  const order = basket.order, manifest = order.manifest, given = listing.marketOrder && structuredClone(listing.marketOrder);
  if (!given) throw new Error("Complete basket needs its authenticated source manifest.");
  delete given.sourceAllocations; delete given.walletFunding;
  // Wayup owner exits resolve the complete Value to the chosen owner wallet.
  if (basket.kind === "wayup" && given.offered.length === 0) { given.offered = manifest.offered; given.refundAddress = manifest.refundAddress; }
  if (marketOrderManifestKey(given) !== marketOrderManifestKey(manifest) || listing.recoveryOnly || listing.nativePrice || listing.priceAssets?.length || listing.priceLovelace !== order.price.toString() || listing.marketOwnerKey !== manifest.makerAuthority || listing.seller !== manifest.refundAddress || listing.asset.unit !== listing.asset.policyId + listing.asset.assetName || listing.collectionPolicyId !== listing.asset.policyId || !manifest.offered.some(a => a.unit === listing.asset.unit && a.quantity === listing.asset.quantity)) throw new Error("Complete basket source, raw focused quantity or economics changed.");
}

export function checkComposableValueWallet(basket: ComposableValueBasket, wallet: BuildWallet): void {
  const keys = new Set([wallet.changeAddress, ...wallet.addresses ?? []].map(jpgValuePaymentKey)), release = contractRelease("mainnet"), order = basket.order;
  if (keys.has(order.manifest.makerAuthority) || basket.kind === "wayup" && [wallet.changeAddress, ...wallet.addresses ?? []].some(a => wayupCancellationAuthority(basket.order.wayup!, a)) || order.manifest.obligations.some(p => { const key = jpgValuePaymentKey(p.address); return key !== null && (keys.has(key) || key === release.feeAuthorizationKeyHash); })) throw new Error("Composed basket maker/payout aliases this wallet or private authority.");
  const forbidden = approvedFeeAuthorizationKeys("mainnet").map(legacyFeePolicy);
  if (order.manifest.offered.some(a => forbidden.some(p => a.unit.startsWith(p)))) throw new Error("Composed basket cannot trade fee receipt assets.");
}

export function planComposableValueBasket(basket: ComposableValueBasket, listing: Listing, wallet: string, protocol: ProtocolParameters, action: "buy" | "unlist"): ForeignSettlement {
  checkComposableValueListing(listing, basket);
  const plan = basket.kind === "jpg-v3" ? planJpgV3Basket(basket.order.source, wallet, protocol, action) : planVenueValue(basket.order.source, action, wallet, protocol);
  if (marketOrderManifestKey(listing.marketOrder!) !== marketOrderManifestKey(plan.manifest)) throw new Error("Prepared complete source allocations changed.");
  assertPreparedForeignTerms(listing, plan);
  return plan;
}

export function composableValueRedeemer(action: "buy" | "cancel", offset: number): Data.Data {
  if (!Number.isSafeInteger(offset) || offset < 0 || offset > 255) throw new Error("Invalid ordered complete-basket payout offset.");
  return new Data.Constr({ index: action === "buy" ? 0n : 1n, fields: action === "buy" ? [BigInt(offset)] : [] });
}

export type ComposedValueSource = { source: UTxO.UTxO; witness?: AuthenticatedDatum; owner: string; profile: string; basket?: ComposableValueBasket; offset: number };
export type ComposedValueFinal = { sources: ComposedValueSource[]; action: "buy" | "unlist"; prefixOutputs: number; registryRefs: string[]; signers: string[]; session: string; from: bigint; until: bigint };
export const composedValueSession = (w: BuildWallet) => JSON.stringify([w.changeAddress, w.addresses ?? [], w.feeQuote ?? null, w.expectedServiceAddress, w.expectedServiceLovelace?.toString(), w.operationServiceRequired]);

export async function prepareComposedValueFinal(client: ChainClient, wallet: BuildWallet, action: "buy" | "unlist", count: number): Promise<ComposedValueFinal> {
  const release = contractRelease("mainnet"), charged = wallet.operationServiceRequired === true;
  if (release.serviceFeeVersion !== "holder-v1" || wallet.expectedServiceAddress !== release.serviceAddress || (charged ? !wallet.feeQuote || wallet.feeQuote.feeAuthorizationKeyHash !== release.feeAuthorizationKeyHash || wallet.expectedServiceLovelace !== feeQuoteServiceFee(wallet.feeQuote, { assetCount: count, network: "mainnet", releaseId: release.id, changeAddress: wallet.changeAddress, action }) : wallet.feeQuote !== undefined || wallet.expectedServiceLovelace !== 0n)) throw new Error("Composed baskets require the source-count quote or their service-free exit policy.");
  if (!client.getCurrentTime) throw new Error("Composed baskets require authoritative chain time.");
  const now = await client.getCurrentTime(), from = now / 1000n * 1000n, expiry = transactionValidityDeadline(now, wallet.feeQuote, "mainnet"), until = expiry / 1000n * 1000n;
  if (until <= now) throw new Error("Composed basket quote expired.");
  wallet.operationValidity = { from, until };
  return { sources: [], action, prefixOutputs: 0, registryRefs: [], signers: [], session: composedValueSession(wallet), from, until };
}

/** Existing mixed construction and exact output checks remain in use. This
 * additional final proof binds complete source Values across every component. */
export async function assertComposedValueFinal(client: ChainClient, tx: Transaction.Transaction, wallet: BuildWallet, proof: ComposedValueFinal): Promise<void> {
  if (composedValueSession(wallet) !== proof.session || tx.body.mint || tx.witnessSet.nativeScripts?.length || tx.body.validityIntervalStart == null || tx.body.ttl == null || Time.slotToUnixTime(tx.body.validityIntervalStart, mainnet.slotConfig) !== proof.from || Time.slotToUnixTime(tx.body.ttl, mainnet.slotConfig) !== proof.until) throw new Error("Composed basket final session, mint or validity changed.");
  const signers = tx.body.requiredSigners?.map(k => KeyHash.toHex(k)) ?? [];
  if (signers.length !== proof.signers.length || signers.some(k => !proof.signers.includes(k))) throw new Error("Composed basket signer roles changed.");
  const sourceIds = new Set(proof.sources.map(e => id(e.source)));
  if (sourceIds.size !== proof.sources.length || new Set(tx.body.inputs.map(id)).size !== tx.body.inputs.length) throw new Error("Each composed source requires one unique outref.");
  const refs = [...new Map([...tx.body.inputs, ...tx.body.collateralInputs ?? [], ...tx.body.referenceInputs ?? []].map(r => [id(r), r])).values()], live = await client.getUtxosByOutRef(refs);
  if (live.length !== refs.length || new Set(live.map(id)).size !== refs.length || live.some(u => !refs.some(r => id(r) === id(u)))) throw new Error("Composed input liveness changed.");
  const datums: string[] = [], programs = new Set<string>();
  for (const entry of proof.sources) {
    const source = live.find(u => id(u) === id(entry.source));
    if (!source || !tx.body.inputs.some(r => id(r) === id(source)) || tx.body.collateralInputs?.some(r => id(r) === id(source)) || source.scriptRef || Address.toBech32(source.address) !== Address.toBech32(entry.source.address) || rawValue(source.assets) !== rawValue(entry.source.assets) || source.datumOption?._tag !== entry.source.datumOption?._tag || source.address.paymentCredential._tag !== "ScriptHash") throw new Error("Original composed source identity or complete Value changed.");
    programs.add(ScriptHash.toHex(source.address.paymentCredential));
    const raw = jpgValueSourceFromUtxo(source, entry.witness), old = jpgValueSourceFromUtxo(entry.source, entry.witness);
    if (raw.datumCbor !== old.datumCbor || raw.datumHash !== old.datumHash) throw new Error("Original composed source datum bytes changed.");
    if (source.datumOption?._tag === "DatumHash") {
      if (!client.datumByHash || authenticateDatum((await client.datumByHash(DatumHash.toHex(source.datumOption))).cbor, DatumHash.toHex(source.datumOption)).cbor !== raw.datumCbor) throw new Error("Composed original datum preimage changed.");
      if (!datums.includes(raw.datumCbor)) datums.push(raw.datumCbor);
    }
    if (entry.basket) {
      const fresh = resolveComposableValueBasket(source, entry.witness, entry.profile);
      if (marketOrderManifestKey(fresh.order.manifest) !== marketOrderManifestKey(entry.basket.order.manifest)) throw new Error("Composed authenticated basket changed.");
      const r = transactionRedeemers(tx).find(r => r.tag === "spend" && r.index === BigInt(tx.body.inputs.findIndex(i => id(i) === id(source))));
      if (!r || !Data.equals(r.data, composableValueRedeemer(proof.action === "buy" ? "buy" : "cancel", entry.offset))) throw new Error("Per-source ordered basket offset or branch changed.");
    }
  }
  if ([...tx.body.inputs, ...tx.body.collateralInputs ?? []].some(r => !sourceIds.has(id(r)) && !ordinary(live.find(u => id(u) === id(r))!, wallet))) throw new Error("Composed funding/collateral must be ordinary connected-wallet Value.");
  if (tx.body.referenceInputs?.some(r => sourceIds.has(id(r)) || !proof.registryRefs.includes(id(r)) && !(wallet.feeQuote?.holderEvidence ?? []).some(e => `${e.outRef.txHash}#${e.outRef.index}` === id(r)))) throw new Error("Composed transaction contains an unrelated reference input.");
  if (tx.body.outputs.slice(proof.prefixOutputs).some(o => Address.toBech32(o.address) !== wallet.changeAddress || o.datumOption || o.scriptRef) || tx.body.outputs.some(o => o.scriptRef)) throw new Error("Unused composed funding must remain ordinary wallet change.");
  const witnesses = [...tx.witnessSet.plutusV2Scripts ?? [], ...tx.witnessSet.plutusV3Scripts ?? []].map(s => ScriptHash.toHex(ScriptHash.fromScript(s)));
  if (tx.witnessSet.plutusV1Scripts?.length || witnesses.length !== programs.size || witnesses.some(h => !programs.has(h)) || transactionRedeemers(tx).length !== proof.sources.length) throw new Error("Composed original programs/redeemers changed.");
  const actualDatums = datumWitnessPreimages(serializeDatumTransaction(tx));
  if (actualDatums.length !== datums.length || actualDatums.some(d => !datums.includes(d))) throw new Error("Composed original datum witnesses changed.");
  const balance = new Map<string, bigint>(), maximum = 0xffffffffffffffffn, add = (value: Assets.Assets, sign: bigint) => { for (const unit of Assets.getUnits(value)) { const q = Assets.getByUnit(value, unit); if (q < 0n || q > maximum || unit !== "lovelace" && q === 0n) throw new Error("Composed physical Value exceeds ledger bounds."); balance.set(unit, (balance.get(unit) ?? 0n) + sign * q); } };
  for (const r of tx.body.inputs) add(live.find(u => id(u) === id(r))!.assets, 1n);
  for (const o of tx.body.outputs) add(o.assets, -1n);
  balance.set("lovelace", (balance.get("lovelace") ?? 0n) - tx.body.fee);
  if ([...balance.values()].some(q => q !== 0n)) throw new Error("Composed complete ADA/native Values do not conserve.");
}
