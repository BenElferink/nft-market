import { marketOrderCan, marketProfileById, VENUE_LABEL, type Listing, type Venue } from "@aggro/types";
import { cardanoBech32ToHex, type NetworkId } from "@aggro/tx";
import type { WalletSession } from "@/components/wallet-session";
import { isAggroFeeReceiptUnit } from "./fee-receipts";
import type { PendingTransaction } from "./pending-transaction";

export const STAGED_MIGRATION_CHANGED = "aggro-staged-migration-changed";
export type StagedBody = { hash: string; cbor: string; wallet: { changeAddress: string; addresses: string[] } };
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
const pricePattern = /^[1-9][0-9]{0,16}$/;
const keyFor = (unit: string, network: NetworkId) => `aggro.staged-migration.v1:${network}:${unit}`;
function object(value: unknown): value is Record<string, unknown> { return typeof value === "object" && value !== null && !Array.isArray(value); }
function venue(value: unknown): value is Venue { return typeof value === "string" && Object.hasOwn(VENUE_LABEL, value); }
function text(value: unknown, max: number): value is string { return typeof value === "string" && value.length <= max; }
export function stagedPrice(value: unknown): value is string { return typeof value === "string" && pricePattern.test(value) && BigInt(value) <= 45_000_000_000_000_000n; }

function source(value: unknown): Listing {
  if (!object(value) || !venue(value.venue) || value.venue === "aggro" || value.chain !== "cardano" && value.chain !== undefined || !object(value.asset) || !object(value.utxo) || !text(value.name, 300) || !text(value.id, 300) || !text(value.seller, 200) || !stagedPrice(value.priceLovelace) || !text(value.marketProfile, 100) || !text(value.marketAddress, 200)) throw new Error("Saved recovery source is invalid.");
  const asset = value.asset, ref = value.utxo;
  if (typeof asset.unit !== "string" || !unitPattern.test(asset.unit) || asset.quantity !== "1" || asset.policyId !== asset.unit.slice(0, 56) || asset.assetName !== asset.unit.slice(56) || typeof ref.txHash !== "string" || !hash.test(ref.txHash) || typeof ref.index !== "number" || !Number.isInteger(ref.index) || ref.index < 0 || ref.index > 65535 || value.marketOwnerKey !== undefined && (typeof value.marketOwnerKey !== "string" || !/^[a-f0-9]{56}$/.test(value.marketOwnerKey))) throw new Error("Saved recovery asset or reference is invalid.");
  const result: Listing = { id: value.id, venue: value.venue, chain: "cardano", name: value.name, image: "", seller: value.seller, priceLovelace: value.priceLovelace, collectionPolicyId: asset.unit.slice(0, 56), asset: { unit: asset.unit, policyId: asset.unit.slice(0, 56), assetName: asset.unit.slice(56), quantity: "1" }, utxo: { txHash: ref.txHash, index: ref.index }, marketProfile: value.marketProfile, marketAddress: value.marketAddress, ...(value.marketOwnerKey ? { marketOwnerKey: value.marketOwnerKey } : {}) };
  const profile = marketProfileById(result.marketProfile!);
  if (profile?.migration !== "staged" || !marketOrderCan(result, "unlist") || isAggroFeeReceiptUnit(result.asset.unit)) throw new Error("This recovery profile is not verified for staged listing.");
  return result;
}
function body(value: unknown): StagedBody | undefined {
  if (value === undefined) return undefined;
  if (!object(value) || typeof value.hash !== "string" || !hash.test(value.hash) || typeof value.cbor !== "string" || value.cbor.length > 100_000 || !/^(?:[a-f0-9]{2})+$/.test(value.cbor) || !object(value.wallet) || !text(value.wallet.changeAddress, 200) || !Array.isArray(value.wallet.addresses) || value.wallet.addresses.length > 200 || !value.wallet.addresses.every(address => text(address, 200))) throw new Error("Saved signed body is invalid. Check its ledger status before another signature.");
  return { hash: value.hash, cbor: value.cbor, wallet: { changeAddress: value.wallet.changeAddress, addresses: [...value.wallet.addresses] } };
}
function parse(value: unknown, unit: string, network: NetworkId): StagedMigration {
  if (!object(value) || value.version !== 1 || !text(value.id, 80) || !value.id || typeof value.revision !== "number" || !Number.isSafeInteger(value.revision) || value.revision < 0 || value.network !== network || !stagedPrice(value.priceLovelace) || typeof value.recovered !== "boolean" || typeof value.complete !== "boolean") throw new Error("Saved migration progress is invalid. Check transaction status before starting again.");
  const original = source(value.source), recovery = body(value.recovery), listing = body(value.listing);
  if (original.asset.unit !== unit || marketProfileById(original.marketProfile!)?.network !== network || value.recovered && !recovery || listing && (!recovery || !value.recovered) || value.complete && !listing) throw new Error("Saved migration progress does not match this asset and network.");
  return { version: 1, id: value.id, revision: value.revision, network, source: original, priceLovelace: value.priceLovelace, recovery, recovered: value.recovered, listing, complete: value.complete };
}

export function readStagedMigration(unit: string, network: NetworkId): StagedMigration | null {
  if (!unitPattern.test(unit)) return null;
  const raw = sessionStorage.getItem(keyFor(unit, network));
  if (raw === null) return null;
  if (raw.length > 240_000) throw new Error("Saved migration exceeds its recovery limit.");
  return parse(JSON.parse(raw), unit, network);
}
function changed() { window.dispatchEvent(new Event(STAGED_MIGRATION_CHANGED)); }
export function createStagedMigration(listing: Listing, network: NetworkId, priceLovelace: string): StagedMigration {
  if (readStagedMigration(listing.asset.unit, network)) throw new Error("Resume the saved migration before starting another recovery for this NFT.");
  const record = parse({ version: 1, id: crypto.randomUUID(), revision: 0, network, source: listing, priceLovelace, recovered: false, complete: false }, listing.asset.unit, network);
  sessionStorage.setItem(keyFor(listing.asset.unit, network), JSON.stringify(record));
  changed();
  return record;
}
/** Compare the durable operation id so delayed callbacks cannot replace progress. */
export function updateStagedMigration(record: StagedMigration, update: Partial<Pick<StagedMigration, "recovery" | "recovered" | "listing" | "complete" | "priceLovelace">>): StagedMigration {
  const current = readStagedMigration(record.source.asset.unit, record.network);
  if (!current || current.id !== record.id || current.revision !== record.revision) throw new Error("Saved migration changed. Resume its current progress before another signature.");
  if (current.recovery && update.recovery && current.recovery.hash !== update.recovery.hash || current.listing && update.listing && current.listing.hash !== update.listing.hash || current.complete && update.complete === false) throw new Error("A saved signed migration cannot be replaced by another transaction.");
  const next = parse({ ...current, ...update, revision: current.revision + 1 }, current.source.asset.unit, current.network);
  sessionStorage.setItem(keyFor(current.source.asset.unit, current.network), JSON.stringify(next));
  changed();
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
  try {
    const owner = record.source.marketOwnerKey ?? cardanoBech32ToHex(record.source.seller).slice(2, 58);
    return [session.address, ...session.addresses].some(address => {
      if (!address) return false;
      const raw = cardanoBech32ToHex(address), header = parseInt(raw.slice(0, 2), 16), kind = header >> 4;
      return [0, 2, 6].includes(kind) && (header & 15) === (record.network === "mainnet" ? 1 : 0) && raw.slice(2, 58) === owner;
    });
  } catch { return false; }
}
