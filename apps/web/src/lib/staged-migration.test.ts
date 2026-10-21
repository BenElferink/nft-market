import { afterEach, describe, expect, it, vi } from "vitest";
import { VENUE_ADDRESSES, type Listing } from "@aggro/types";
import { addressFromPaymentStake } from "@aggro/tx/scripts";
import type { WalletSession } from "@/components/wallet-session";
import { listIntent, unlistIntent } from "@aggro/tx";
import type { PendingTransaction } from "./pending-transaction";
import { clearStagedMigration, createStagedMigration, readStagedMigration, stagedMigrationOwner, stagedPendingBody, stagedPrice, STAGED_MIGRATION_CHANGED, updateStagedMigration, type StagedBody } from "./staged-migration";

const owner = "11".repeat(28), address = addressFromPaymentStake(owner, "77".repeat(28), "mainnet");
const unit = "aa".repeat(28) + "41";
const listing: Listing = { id: "legacy", chain: "cardano", venue: "jpg-v2", marketProfile: "jpg-legacy-buysell", marketAddress: VENUE_ADDRESSES["jpg-v2-buysell"], marketOwnerKey: owner, seller: address, name: "Original NFT", image: "https://untrusted.example/nft.png", priceLovelace: "42000000", collectionPolicyId: unit.slice(0, 56), asset: { policyId: unit.slice(0, 56), assetName: unit.slice(56), unit, quantity: "1" }, utxo: { txHash: "cc".repeat(32), index: 0 } };
const storageKey = `aggro.staged-migration.v1:mainnet:${unit}`;
const signed: StagedBody = { hash: "dd".repeat(32), cbor: "00", wallet: { changeAddress: address, addresses: [address] } };
function ownerSession(overrides: Partial<WalletSession> = {}): WalletSession {
  return { isConnected: true, connectedChain: "cardano", address, addresses: [address], ...overrides } as WalletSession;
}
afterEach(() => { sessionStorage.clear(); vi.restoreAllMocks(); });

describe("durable staged migration record", () => {
  it("retains immutable original source and chosen price while stripping untrusted presentation extras", () => {
    const changed = vi.fn(); window.addEventListener(STAGED_MIGRATION_CHANGED, changed);
    try {
      const record = createStagedMigration({ ...listing, description: "ignored description", traits: [{ trait: "ignored", value: "ignored" }] }, "mainnet", "72500000");
      expect(record).toMatchObject({ version: 1, network: "mainnet", source: { utxo: listing.utxo, asset: listing.asset, seller: address, image: "" }, priceLovelace: "72500000", recovered: false, complete: false });
      expect(record.source.description).toBeUndefined();
      expect(record.source.traits).toBeUndefined();
      expect(readStagedMigration(unit, "mainnet")).toEqual(record);
      expect(changed).toHaveBeenCalledTimes(1);
      expect(() => createStagedMigration(listing, "mainnet", "43000000")).toThrow(/Resume the saved migration/);
    } finally { window.removeEventListener(STAGED_MIGRATION_CHANGED, changed); }
  });
  it("preserves recovery through a separately rejected listing and permits keeping the recovered NFT", () => {
    const record = createStagedMigration(listing, "mainnet", "42000000");
    const recovered = updateStagedMigration(record, { recovery: signed, recovered: true });
    const repriced = updateStagedMigration(recovered, { priceLovelace: "58000000" });
    expect(repriced.recovery).toEqual(signed);
    expect(repriced.listing).toBeUndefined();
    expect(repriced.complete).toBe(false);
    clearStagedMigration(repriced);
    expect(readStagedMigration(unit, "mainnet")).toBeNull();
  });
  it("refuses to abandon unresolved recovery or unresolved second listing", () => {
    const record = createStagedMigration(listing, "mainnet", "42000000");
    const pending = updateStagedMigration(record, { recovery: signed });
    expect(() => clearStagedMigration(pending)).toThrow(/unresolved/);
    const second = updateStagedMigration(pending, { recovered: true, listing: { ...signed, hash: "ee".repeat(32) } });
    expect(() => clearStagedMigration(second)).toThrow(/unresolved/);
    const complete = updateStagedMigration(second, { complete: true });
    clearStagedMigration(complete);
    expect(readStagedMigration(unit, "mainnet")).toBeNull();
  });
  it("does not let a callback for a replaced operation overwrite or erase the current journal", () => {
    const old = createStagedMigration(listing, "mainnet", "42000000");
    clearStagedMigration(old);
    const replacement = createStagedMigration(listing, "mainnet", "43000000");
    expect(() => updateStagedMigration(old, { recovery: signed })).toThrow(/changed/);
    clearStagedMigration(old);
    expect(readStagedMigration(unit, "mainnet")).toEqual(replacement);
  });
  it("fences stale callbacks within the same operation using a strictly increasing revision", () => {
    const original = createStagedMigration(listing, "mainnet", "42000000");
    expect(original.revision).toBe(0);
    const priced = updateStagedMigration(original, { priceLovelace: "51000000" });
    expect(priced.id).toBe(original.id); expect(priced.revision).toBe(1);
    expect(() => updateStagedMigration(original, { recovery: signed })).toThrow(/changed/);
    expect(() => clearStagedMigration(original)).toThrow(/changed/);
    expect(readStagedMigration(unit, "mainnet")).toEqual(priced);
    const pending = updateStagedMigration(priced, { recovery: signed });
    expect(pending.revision).toBe(2);
    expect(() => updateStagedMigration(priced, { recovery: undefined })).toThrow(/changed/);
    expect(readStagedMigration(unit, "mainnet")?.recovery).toEqual(signed);
  });
  it("rejects a different signed recovery/listing hash and completion reversal", () => {
    const original = createStagedMigration(listing, "mainnet", "42000000");
    const recovered = updateStagedMigration(original, { recovery: signed, recovered: true });
    expect(() => updateStagedMigration(recovered, { recovery: { ...signed, hash: "ff".repeat(32) } })).toThrow(/cannot be replaced/);
    const listed = updateStagedMigration(recovered, { listing: { ...signed, hash: "ee".repeat(32) } });
    expect(() => updateStagedMigration(listed, { listing: { ...signed, hash: "ff".repeat(32) } })).toThrow(/cannot be replaced/);
    const complete = updateStagedMigration(listed, { complete: true });
    expect(() => updateStagedMigration(complete, { complete: false })).toThrow(/cannot be replaced/);
  });
  it.each([
    { recovered: true },
    { listing: signed },
    { complete: true },
    { recovery: signed, complete: true },
    { recovered: true, listing: signed },
  ])("rejects impossible progress transitions %j", invalid => {
    const record = createStagedMigration(listing, "mainnet", "42000000");
    expect(() => updateStagedMigration(record, invalid)).toThrow(/match this asset and network/);
    expect(readStagedMigration(unit, "mainnet")).toEqual(record);
  });
  it("surfaces corrupt and oversized storage without silently replacing or clearing it", () => {
    for (const raw of ["not JSON", "x".repeat(240001), JSON.stringify({ version: 99 })]) {
      sessionStorage.setItem(storageKey, raw);
      expect(() => readStagedMigration(unit, "mainnet")).toThrow();
      expect(() => createStagedMigration(listing, "mainnet", "42000000")).toThrow();
      expect(sessionStorage.getItem(storageKey)).toBe(raw);
    }
  });
  it("bounds original source, output reference, signed body, wallet address count and exact network", () => {
    const record = createStagedMigration(listing, "mainnet", "42000000");
    for (const patch of [
      { network: "preview" },
      { revision: -1 },
      { revision: null },
      { revision: Number.MAX_SAFE_INTEGER + 1 },
      { source: { ...record.source, asset: { ...record.source.asset, unit: "bb".repeat(28) + "41" } } },
      { source: { ...record.source, utxo: { ...record.source.utxo, index: 65536 } } },
      { source: { ...record.source, name: "x".repeat(301) } },
      { recovery: { ...signed, hash: "not-a-hash" } },
      { recovery: { ...signed, cbor: "00".repeat(50001) } },
      { recovery: { ...signed, cbor: "zz" } },
      { recovery: { ...signed, wallet: { ...signed.wallet, addresses: Array(201).fill(address) } } },
    ]) {
      sessionStorage.setItem(storageKey, JSON.stringify({ ...record, ...patch }));
      expect(() => readStagedMigration(unit, "mainnet")).toThrow();
    }
  });
  it("keeps verified but unimplemented deployments and atomic migration profiles out of staged recovery", () => {
    for (const patch of [{ marketProfile: "jab-legacy", venue: "jabcns" }, { marketProfile: "jpg-v2-swap" }, { venue: "aggro" }, { marketAddress: address }, { asset: { ...listing.asset, quantity: "2" } }]) {
      expect(() => createStagedMigration({ ...listing, ...patch } as Listing, "mainnet", "42000000")).toThrow();
      expect(readStagedMigration(unit, "mainnet")).toBeNull();
    }
  });
  it("restricts journal ownership to the connected payment key and original network", () => {
    const record = createStagedMigration(listing, "mainnet", "42000000");
    expect(stagedMigrationOwner(record, ownerSession())).toBe(true);
    expect(stagedMigrationOwner(record, ownerSession({ address: addressFromPaymentStake(owner, null, "mainnet"), addresses: [] }))).toBe(true);
    expect(stagedMigrationOwner(record, ownerSession({ address: addressFromPaymentStake("22".repeat(28), "77".repeat(28), "mainnet"), addresses: [] }))).toBe(false);
    expect(stagedMigrationOwner(record, ownerSession({ address: addressFromPaymentStake(owner, "77".repeat(28), "preview"), addresses: [] }))).toBe(false);
    expect(stagedMigrationOwner(record, ownerSession({ isConnected: false }))).toBe(false);
    expect(stagedMigrationOwner(record, ownerSession({ connectedChain: "midnight" }))).toBe(false);
  });
  it("uses bounded, precise positive lovelace prices", () => {
    for (const value of ["1", "42000001", "45000000000000000"]) expect(stagedPrice(value)).toBe(true);
    for (const value of ["0", "01", "-1", "1.5", "45000000000000001", "9".repeat(100), 1, null]) expect(stagedPrice(value)).toBe(false);
  });
  it("does not claim storage success when persistence fails", () => {
    vi.spyOn(sessionStorage, "setItem").mockImplementation(() => { throw new Error("Storage is full"); });
    expect(() => createStagedMigration(listing, "mainnet", "42000000")).toThrow(/Storage is full/);
    expect(readStagedMigration(unit, "mainnet")).toBeNull();
  });
  it("recognizes an interrupted recovery callback only for the exact original source and signed request hash", () => {
    const record = createStagedMigration(listing, "mainnet", "42000000");
    const pending: PendingTransaction = { kind: "market", wallet: address, hash: signed.hash, request: { bodyHash: signed.hash, cbor: signed.cbor, wallet: signed.wallet, intent: unlistIntent([listing]) } };
    expect(stagedPendingBody(record, pending)).toEqual({ kind: "recovery", body: signed });
    expect(stagedPendingBody(record, { ...pending, kind: "registry" })).toBeNull();
    expect(stagedPendingBody(record, { ...pending, request: { ...(pending.request as object), bodyHash: "aa".repeat(32) } })).toBeNull();
    const action = unlistIntent([listing]);
    for (const changed of [{ ...listing, utxo: { ...listing.utxo, index: 1 } }, { ...listing, marketProfile: "jpg-legacy-offers" }]) expect(stagedPendingBody(record, { ...pending, request: { ...(pending.request as object), intent: { ...action, build: { action: "unlist", listings: [changed] } } } })).toBeNull();
  });
  it("recognizes a second-stage journal only after recovery and with a quantity-one Aggro source binding", () => {
    const original = createStagedMigration(listing, "mainnet", "42000000");
    const recovered = updateStagedMigration(original, { recovery: signed, recovered: true });
    const intent = listIntent([{ name: listing.name, unit, quantity: "1", chain: "cardano", priceLovelace: "73000000", sourceUtxo: { txHash: signed.hash, index: 2 } }]);
    const pending: PendingTransaction = { kind: "market", wallet: address, hash: "ee".repeat(32), request: { bodyHash: "ee".repeat(32), cbor: "00", wallet: signed.wallet, intent } };
    expect(stagedPendingBody(recovered, pending)).toMatchObject({ kind: "listing", priceLovelace: "73000000", sourceIndex: 2 });
    expect(stagedPendingBody(original, pending)).toBeNull();
    const wrongSource = listIntent([{ name: listing.name, unit, quantity: "1", priceLovelace: "73000000", sourceUtxo: { txHash: "ff".repeat(32), index: 2 } }]);
    expect(stagedPendingBody(recovered, { ...pending, request: { ...(pending.request as object), intent: wrongSource } })).toBeNull();
  });
});
