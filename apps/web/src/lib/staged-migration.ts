import { marketOrderCan, marketProfileById, VENUE_LABEL, type Listing, type MarketOrderManifest, type MarketOrderValue, type MarketSourceAllocation, type Venue } from "@aggro/types";
import { assertMarketOrderManifest, cardanoBech32ToHex, marketRawQuantity, type NetworkId } from "@aggro/tx";
import { paymentKeyHashHex } from "@aggro/tx/scripts";
import { parseStagedRecoveryReview, type StagedRecoveryReview } from "@aggro/tx/staged-recovery";
import type { WalletSession } from "@/components/wallet-session";
import { isAggroFeeReceiptUnit } from "./fee-receipts";
import type { PendingTransaction } from "./pending-transaction";

export const STAGED_MIGRATION_CHANGED = "aggro-staged-migration-changed";
export type StagedBody = { hash: string; cbor: string; wallet: { changeAddress: string; addresses: string[] }; recoveryReview?: StagedRecoveryReview };
export type StagedMigration = {
  version: 1;
  id: string;
  revision: number;
  network: NetworkId;
  source: Listing;
  priceLovelace: string;
  recovery?: StagedBody;
  /** A progress hint only. Fresh node and CIP-30 proofs precede every review. */
  recovered: boolean;
  listing?: StagedBody;
  complete: boolean;
};

const hash = /^[a-f0-9]{64}$/;
const unitPattern = /^[a-f0-9]{56}(?:[a-f0-9]{2}){0,32}$/;
const policyPattern = /^[a-f0-9]{56}$/;
const pricePattern = /^[1-9][0-9]{0,16}$/;
const word64Maximum = 0xffffffffffffffffn;
const aggregateMaximum = 256n * word64Maximum;
const journalMaximum = 240_000;
const keyFor = (unit: string, network: NetworkId) => `aggro.staged-migration.v1:${network}:${unit}`;
function object(value: unknown): value is Record<string, unknown> { return typeof value === "object" && value !== null && !Array.isArray(value); }
function venue(value: unknown): value is Venue { return typeof value === "string" && Object.hasOwn(VENUE_LABEL, value); }
function text(value: unknown, max: number): value is string { return typeof value === "string" && value.length <= max; }
export function stagedPrice(value: unknown): value is string { return typeof value === "string" && pricePattern.test(value) && BigInt(value) <= 45_000_000_000_000_000n; }

function invalidSource(): never { throw new Error("Saved recovery source is invalid."); }
function quantity(value: unknown, positive = false, maximum = word64Maximum): string {
  if (!text(value, 24)) return invalidSource();
  marketRawQuantity(value, positive, maximum);
  return value;
}
function rows<T>(value: unknown, maximum: number, parseRow: (row: unknown) => T): T[] {
  if (!Array.isArray(value) || value.length > maximum) return invalidSource();
  return value.map(parseRow);
}
function assets(value: unknown, maximum = aggregateMaximum): { unit: string; quantity: string }[] {
  const seen = new Set<string>();
  return rows(value, 256, row => {
    if (!object(row) || typeof row.unit !== "string" || !unitPattern.test(row.unit) || seen.has(row.unit)) return invalidSource();
    seen.add(row.unit);
    return { unit: row.unit, quantity: quantity(row.quantity, true, maximum) };
  });
}
function marketValue(value: unknown, maximum = word64Maximum): MarketOrderValue {
  if (!object(value)) return invalidSource();
  return { lovelace: quantity(value.lovelace), ...(value.assets === undefined ? {} : { assets: assets(value.assets, maximum) }) };
}
function reference(value: unknown): Listing["utxo"] {
  if (!object(value) || typeof value.txHash !== "string" || !hash.test(value.txHash) || typeof value.index !== "number" || !Number.isSafeInteger(value.index) || value.index < 0 || value.index > 65535) return invalidSource();
  return { txHash: value.txHash, index: value.index };
}
function allocationRole(value: unknown): value is MarketSourceAllocation["role"] { return value === "taker" || value === "maker" || value === "protocol" || value === "continuation" || value === "burn"; }
function manifest(value: unknown): MarketOrderManifest | undefined {
  if (value === undefined) return undefined;
  if (!object(value) || value.version !== 1 || !text(value.orderId, 150) || value.network !== "mainnet" && value.network !== "preprod" && value.network !== "preview" || !text(value.profile, 100) || !object(value.source) || !text(value.source.address, 200) || typeof value.source.datumHash !== "string" || !hash.test(value.source.datumHash) || typeof value.makerAuthority !== "string" || !policyPattern.test(value.makerAuthority) || !text(value.refundAddress, 200)) return invalidSource();
  const result: MarketOrderManifest = {
    version: 1, orderId: value.orderId, network: value.network, profile: value.profile,
    source: { ref: reference(value.source.ref), address: value.source.address, datumHash: value.source.datumHash, value: marketValue(value.source.value) },
    makerAuthority: value.makerAuthority, refundAddress: value.refundAddress, offered: assets(value.offered),
    obligations: rows(value.obligations, 80, row => {
      if (!object(row) || typeof row.payoutIndex !== "number" || !Number.isSafeInteger(row.payoutIndex) || row.payoutIndex < 0 || row.payoutIndex >= 80 || !text(row.address, 200)) return invalidSource();
      return { payoutIndex: row.payoutIndex, address: row.address, exact: marketValue(row.exact, aggregateMaximum), ...(row.wildcards === undefined ? {} : { wildcards: rows(row.wildcards, 256, wildcard => {
        if (!object(wildcard) || typeof wildcard.policyId !== "string" || !policyPattern.test(wildcard.policyId)) return invalidSource();
        return { policyId: wildcard.policyId, quantity: quantity(wildcard.quantity, true, aggregateMaximum) };
      }) }) };
    }),
    ...(value.sourceAllocations === undefined ? {} : { sourceAllocations: rows(value.sourceAllocations, 80, row => {
      if (!object(row) || !allocationRole(row.role) || row.address !== undefined && !text(row.address, 200)) return invalidSource();
      return { role: row.role, ...(row.address === undefined ? {} : { address: row.address }), value: marketValue(row.value) };
    }) }),
    ...(value.walletFunding === undefined ? {} : { walletFunding: rows(value.walletFunding, 80, row => {
      if (!object(row) || !text(row.address, 200)) return invalidSource();
      return { address: row.address, value: marketValue(row.value, aggregateMaximum) };
    }) }),
  };
  // This checks shape and arithmetic only. Restoration never authenticates a live source.
  assertMarketOrderManifest(result);
  return result;
}
function nativePrice(value: unknown): Listing["nativePrice"] {
  if (value === undefined) return undefined;
  if (!object(value) || typeof value.policyId !== "string" || !policyPattern.test(value.policyId) || typeof value.assetName !== "string" || !/^(?:[a-f0-9]{2}){0,32}$/.test(value.assetName) || typeof value.anyToken !== "boolean") return invalidSource();
  return { policyId: value.policyId, assetName: value.assetName, quantity: quantity(value.quantity, true, aggregateMaximum), anyToken: value.anyToken };
}
/** Decode the complete SDK-validated address, including payment-key pointers. */
function paymentOwner(value: unknown, network: NetworkId): string | null {
  if (!text(value, 200) || value !== value.toLowerCase()) return null;
  try {
    const owner = paymentKeyHashHex(value), raw = cardanoBech32ToHex(value);
    return (parseInt(raw.slice(0, 2), 16) & 15) === (network === "mainnet" ? 1 : 0) ? owner : null;
  } catch { return null; }
}
function source(value: unknown, network: NetworkId): Listing {
  if (!object(value) || !venue(value.venue) || value.venue === "aggro" || value.chain !== "cardano" && value.chain !== undefined || !object(value.asset) || !text(value.name, 300) || !text(value.id, 300) || !text(value.seller, 200) || !text(value.marketProfile, 100) || !text(value.marketAddress, 200) || value.recoveryOnly !== undefined && typeof value.recoveryOnly !== "boolean") return invalidSource();
  const asset = value.asset, ref = reference(value.utxo), owner = paymentOwner(value.seller, network);
  if (typeof asset.unit !== "string" || !unitPattern.test(asset.unit) || asset.quantity !== "1" || asset.policyId !== asset.unit.slice(0, 56) || asset.assetName !== asset.unit.slice(56) || value.collectionPolicyId !== undefined && value.collectionPolicyId !== asset.policyId || !owner || value.marketOwnerKey !== undefined && value.marketOwnerKey !== owner) return invalidSource();
  const order = manifest(value.marketOrder), native = nativePrice(value.nativePrice), priceAssets = value.priceAssets === undefined ? undefined : assets(value.priceAssets), priceLovelace = quantity(value.priceLovelace, false, aggregateMaximum);
  const hasNativePrice = native || priceAssets?.length || order?.obligations.some(row => row.exact.assets?.length || row.wildcards?.length);
  if (priceLovelace === "0" && !hasNativePrice && value.recoveryOnly !== true) return invalidSource();
  const result: Listing = { id: value.id, venue: value.venue, chain: "cardano", name: value.name, image: "", seller: value.seller, priceLovelace, collectionPolicyId: asset.unit.slice(0, 56), asset: { unit: asset.unit, policyId: asset.unit.slice(0, 56), assetName: asset.unit.slice(56), quantity: "1" }, utxo: ref, marketProfile: value.marketProfile, marketAddress: value.marketAddress, ...(value.marketOwnerKey === undefined ? {} : { marketOwnerKey: owner }), ...(order === undefined ? {} : { marketOrder: order }), ...(native === undefined ? {} : { nativePrice: native }), ...(priceAssets === undefined ? {} : { priceAssets }), ...(value.recoveryOnly === undefined ? {} : { recoveryOnly: value.recoveryOnly }) };
  const profile = marketProfileById(value.marketProfile);
  if (profile?.migration !== "staged" || profile.network !== network || !marketOrderCan(result, "unlist") || isAggroFeeReceiptUnit(result.asset.unit)) throw new Error("This recovery profile is not verified for staged listing.");
  if (order && (order.profile !== value.marketProfile || order.network !== network || order.source.ref.txHash !== ref.txHash || order.source.ref.index !== ref.index || order.source.address !== value.marketAddress || order.makerAuthority !== owner || paymentOwner(order.refundAddress, network) !== owner || order.source.value.assets?.find(row => row.unit === asset.unit)?.quantity !== "1")) return invalidSource();
  return result;
}
function body(value: unknown): StagedBody | undefined {
  if (value === undefined) return undefined;
  if (!object(value) || typeof value.hash !== "string" || !hash.test(value.hash) || typeof value.cbor !== "string" || value.cbor.length > 100_000 || !/^(?:[a-f0-9]{2})+$/.test(value.cbor) || !object(value.wallet) || !text(value.wallet.changeAddress, 200) || !Array.isArray(value.wallet.addresses) || value.wallet.addresses.length > 200 || !value.wallet.addresses.every(address => text(address, 200))) throw new Error("Saved signed body is invalid. Check its ledger status before another signature.");
  const recoveryReview = parseStagedRecoveryReview(value.recoveryReview);
  return { hash: value.hash, cbor: value.cbor, wallet: { changeAddress: value.wallet.changeAddress, addresses: [...value.wallet.addresses] }, ...(recoveryReview === undefined ? {} : { recoveryReview }) };
}
function parse(value: unknown, unit: string, network: NetworkId): StagedMigration {
  if (!object(value) || value.version !== 1 || !text(value.id, 80) || !value.id || typeof value.revision !== "number" || !Number.isSafeInteger(value.revision) || value.revision < 0 || value.network !== network || typeof value.recovered !== "boolean" || typeof value.complete !== "boolean") throw new Error("Saved migration progress is invalid. Check transaction status before starting again.");
  const original = source(value.source, network), recovery = body(value.recovery), listing = body(value.listing);
  const unsigned = !recovery && !listing && !value.recovered && !value.complete;
  if (!stagedPrice(value.priceLovelace) && !(value.priceLovelace === "" && unsigned)) throw new Error("Saved migration requires a positive chosen ADA price before signing.");
  if (original.asset.unit !== unit || value.recovered && !recovery || listing && (!recovery || !value.recovered) || value.complete && !listing) throw new Error("Saved migration progress does not match this asset and network.");
  return { version: 1, id: value.id, revision: value.revision, network, source: original, priceLovelace: value.priceLovelace, recovery, recovered: value.recovered, listing, complete: value.complete };
}

export function readStagedMigration(unit: string, network: NetworkId): StagedMigration | null {
  if (!unitPattern.test(unit)) return null;
  const raw = sessionStorage.getItem(keyFor(unit, network));
  if (raw === null) return null;
  if (raw.length > journalMaximum) throw new Error("Saved migration exceeds its recovery limit.");
  return parse(JSON.parse(raw), unit, network);
}
function changed() { window.dispatchEvent(new Event(STAGED_MIGRATION_CHANGED)); }
function save(record: StagedMigration): void {
  const raw = JSON.stringify(record);
  if (raw.length > journalMaximum) throw new Error("Saved migration exceeds its recovery limit.");
  sessionStorage.setItem(keyFor(record.source.asset.unit, record.network), raw);
  changed();
}
export function createStagedMigration(listing: Listing, network: NetworkId, priceLovelace: string): StagedMigration {
  if (readStagedMigration(listing.asset.unit, network)) throw new Error("Resume the saved migration before starting another recovery for this NFT.");
  const record = parse({ version: 1, id: crypto.randomUUID(), revision: 0, network, source: listing, priceLovelace, recovered: false, complete: false }, listing.asset.unit, network);
  save(record);
  return record;
}
/** Compare the durable operation id so delayed callbacks cannot replace progress. */
export function updateStagedMigration(record: StagedMigration, update: Partial<Pick<StagedMigration, "recovery" | "recovered" | "listing" | "complete" | "priceLovelace">>): StagedMigration {
  const current = readStagedMigration(record.source.asset.unit, record.network);
  if (!current || current.id !== record.id || current.revision !== record.revision) throw new Error("Saved migration changed. Resume its current progress before another signature.");
  if (update.priceLovelace === "" && (current.recovery || current.listing || current.recovered || current.complete)) throw new Error("Saved migration requires a positive chosen ADA price before signing.");
  if (current.recovery && update.recovery && current.recovery.hash !== update.recovery.hash || current.listing && update.listing && current.listing.hash !== update.listing.hash || current.complete && update.complete === false) throw new Error("A saved signed migration cannot be replaced by another transaction.");
  const next = parse({ ...current, ...update, revision: current.revision + 1 }, current.source.asset.unit, current.network);
  save(next);
  return next;
}
/** Clear only unsigned, recovered-without-listing, or completed workflows. */
export function clearStagedMigration(record: StagedMigration) {
  const current = readStagedMigration(record.source.asset.unit, record.network);
  if (!current || current.id !== record.id) return;
  if (current.revision !== record.revision) throw new Error("Saved migration changed. Review its current progress before closing.");
  if (current.recovery && !current.recovered || current.listing && !current.complete) throw new Error("The signed transaction is unresolved. Check its status before leaving this workflow.");
  sessionStorage.removeItem(keyFor(current.source.asset.unit, current.network));
  changed();
}

/** Reattach an existing signed journal after an interrupted persistence callback.
 * Original CBOR is still rederived and checked before accepting this candidate. */
export function stagedPendingBody(record: StagedMigration, pending: PendingTransaction): { kind: "recovery" | "listing"; body: StagedBody; priceLovelace?: string; sourceIndex?: number } | null {
  if (pending.kind !== "market" || !object(pending.request)) return null;
  const request = pending.request, intent = request.intent;
  if (!object(intent) || !object(intent.build) || request.bodyHash !== pending.hash) return null;
  const spec = intent.build;
  if (!record.recovery && intent.kind === "unlist" && spec.action === "unlist" && Array.isArray(spec.listings) && spec.listings.length === 1) {
    const row = spec.listings[0];
    if (!object(row) || !object(row.utxo) || !object(row.asset) || row.utxo.txHash !== record.source.utxo.txHash || row.utxo.index !== record.source.utxo.index || row.asset.unit !== record.source.asset.unit || row.marketProfile !== record.source.marketProfile || row.venue !== record.source.venue) return null;
    const signed = body({ hash: pending.hash, cbor: request.cbor, wallet: request.wallet });
    return signed ? { kind: "recovery", body: signed } : null;
  }
  if (record.recovered && record.recovery && !record.listing && intent.kind === "list" && intent.venue === "aggro" && spec.action === "list" && Array.isArray(spec.items) && spec.items.length === 1) {
    const item = spec.items[0];
    if (!object(item) || !object(item.sourceUtxo) || item.sourceUtxo.txHash !== record.recovery.hash || typeof item.sourceUtxo.index !== "number" || !Number.isInteger(item.sourceUtxo.index) || item.sourceUtxo.index < 0 || item.sourceUtxo.index > 65535 || item.unit !== record.source.asset.unit || item.quantity !== "1" || !stagedPrice(item.priceLovelace)) return null;
    const signed = body({ hash: pending.hash, cbor: request.cbor, wallet: request.wallet });
    return signed ? { kind: "listing", body: signed, priceLovelace: item.priceLovelace, sourceIndex: item.sourceUtxo.index } : null;
  }
  return null;
}

export function stagedMigrationOwner(record: StagedMigration, session: WalletSession): boolean {
  if (!session.isConnected || session.connectedChain !== "cardano") return false;
  const owner = paymentOwner(record.source.seller, record.network);
  if (!owner || record.source.marketOwnerKey !== undefined && record.source.marketOwnerKey !== owner) return false;
  return [session.address, ...session.addresses].some(address => paymentOwner(address, record.network) === owner);
}
