import { afterEach, describe, expect, it, vi } from "vitest";
import { VENUE_ADDRESSES, type Listing, type MarketOrderManifest } from "@aggro/types";
import { addressFromPaymentStake } from "@aggro/tx/scripts";
import { cardanoHexToBech32 } from "@aggro/tx/address";
import type { WalletSession } from "@/components/wallet-session";
import { listIntent, unlistIntent } from "@aggro/tx";
import type { PendingTransaction } from "./pending-transaction";
import { clearStagedMigration, createStagedMigration, readStagedMigration, stagedMigrationOwner, stagedPendingBody, stagedPrice, STAGED_MIGRATION_CHANGED, updateStagedMigration, type StagedBody } from "./staged-migration";

const owner = "11".repeat(28), address = addressFromPaymentStake(owner, "77".repeat(28), "mainnet");
const unit = "aa".repeat(28) + "41";
const listing: Listing = { id: "legacy", chain: "cardano", venue: "jpg-v2", marketProfile: "jpg-legacy-buysell", marketAddress: VENUE_ADDRESSES["jpg-v2-buysell"], marketOwnerKey: owner, seller: address, name: "Original NFT", image: "https://untrusted.example/nft.png", priceLovelace: "42000000", collectionPolicyId: unit.slice(0, 56), asset: { policyId: unit.slice(0, 56), assetName: unit.slice(56), unit, quantity: "1" }, utxo: { txHash: "cc".repeat(32), index: 0 } };
const storageKey = `aggro.staged-migration.v1:mainnet:${unit}`;
const signed: StagedBody = { hash: "dd".repeat(32), cbor: "00", wallet: { changeAddress: address, addresses: [address] } };
const rawNativeAmount = "9007199254740993", paymentUnit = "bb".repeat(28), incidentalUnit = "cc".repeat(28) + "42", fundedUnit = "ee".repeat(28);
const aggregateMaximum = (256n * 0xffffffffffffffffn).toString();
function completeManifest(): MarketOrderManifest {
  return {
    version: 1, orderId: `flipr-v2:${listing.utxo.txHash}#0`, network: "mainnet", profile: "flipr-v2",
    source: { ref: { ...listing.utxo }, address: VENUE_ADDRESSES["flipr-v2"], datumHash: "ff".repeat(32), value: { lovelace: "3000000", assets: [{ unit, quantity: "1" }, { unit: incidentalUnit, quantity: "18446744073709551615" }] } },
    makerAuthority: owner, refundAddress: address,
    offered: [{ unit, quantity: "1" }, { unit: fundedUnit, quantity: "5" }],
    obligations: [
      { payoutIndex: 0, address, exact: { lovelace: "0", assets: [{ unit: paymentUnit, quantity: rawNativeAmount }] } },
      { payoutIndex: 1, address: addressFromPaymentStake("22".repeat(28), null, "mainnet"), exact: { lovelace: "1" }, wildcards: [{ policyId: "dd".repeat(28), quantity: "17" }] },
    ],
    sourceAllocations: [
      { role: "taker", address, value: { lovelace: "0", assets: [{ unit, quantity: "1" }] } },
      { role: "maker", address, value: { lovelace: "3000000", assets: [{ unit: incidentalUnit, quantity: "18446744073709551615" }] } },
    ],
    walletFunding: [{ address, value: { lovelace: "0", assets: [{ unit: fundedUnit, quantity: "5" }] } }],
  };
}
function completeSource(): Listing {
  return { ...listing, venue: "flipr", marketProfile: "flipr-v2", marketAddress: VENUE_ADDRESSES["flipr-v2"], priceLovelace: "0", nativePrice: { policyId: paymentUnit, assetName: "", quantity: rawNativeAmount, anyToken: false }, priceAssets: [{ unit: paymentUnit, quantity: rawNativeAmount }], recoveryOnly: false, marketOrder: completeManifest() };
}
function hexAddress(raw: string): string {
  const result = cardanoHexToBech32(raw);
  if (!result) throw new Error("Invalid test address encoding");
  return result;
}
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
  it("round-trips complete source Values, original datum hash, ordered obligations, allocations and native prices without losing raw precision", () => {
    const original = completeSource(), record = createStagedMigration(original, "mainnet", "72500000");
    expect(record.source).toMatchObject({ ...original, image: "" });
    expect(record.source.marketOrder).toEqual(original.marketOrder);
    expect(record.source.marketOrder).not.toBe(original.marketOrder);
    expect(record.source.nativePrice).not.toBe(original.nativePrice);
    expect(record.source.priceAssets).not.toBe(original.priceAssets);
    expect(readStagedMigration(unit, "mainnet")).toEqual(record);
    const restored = readStagedMigration(unit, "mainnet");
    expect(restored?.source.priceLovelace).toBe("0");
    expect(restored?.source.priceAssets?.[0]?.quantity).toBe(rawNativeAmount);
    expect(restored?.source.marketOrder?.source.value.assets?.[1]?.quantity).toBe("18446744073709551615");
  });
  it("preserves exact ADA above 2^53 and aggregate native obligations and wallet funding above Word64 while bounding physical Values", () => {
    const order = completeManifest(), aggregateNative = "18446744073709551616";
    const original: Listing = { ...completeSource(), marketOrder: {
      ...order,
      offered: [{ unit, quantity: "1" }, { unit: fundedUnit, quantity: aggregateNative }],
      obligations: [{ payoutIndex: 0, address, exact: { lovelace: rawNativeAmount, assets: [{ unit: paymentUnit, quantity: aggregateNative }] } }],
      walletFunding: [{ address, value: { lovelace: "0", assets: [{ unit: fundedUnit, quantity: aggregateNative }] } }],
    } };
    const record = createStagedMigration(original, "mainnet", "42000000");
    const restored = readStagedMigration(unit, "mainnet");
    expect(restored).toEqual(record);
    expect(restored?.source.marketOrder?.obligations[0]?.exact).toEqual({ lovelace: "9007199254740993", assets: [{ unit: paymentUnit, quantity: "18446744073709551616" }] });
    expect(restored?.source.marketOrder?.walletFunding?.[0]?.value.assets).toEqual([{ unit: fundedUnit, quantity: "18446744073709551616" }]);
    for (const marketOrder of [
      { ...order, source: { ...order.source, value: { ...order.source.value, lovelace: aggregateNative } } },
      { ...order, source: { ...order.source, value: { lovelace: "3000000", assets: [{ unit, quantity: "1" }, { unit: incidentalUnit, quantity: aggregateNative }] } } },
      { ...order, sourceAllocations: [{ role: "maker", address, value: { lovelace: aggregateNative } }] },
      { ...order, sourceAllocations: [{ role: "maker", address, value: { lovelace: "3000000", assets: [{ unit: incidentalUnit, quantity: aggregateNative }] } }] },
      { ...order, obligations: [{ payoutIndex: 0, address, exact: { lovelace: aggregateNative } }] },
    ]) {
      sessionStorage.setItem(storageKey, JSON.stringify({ ...record, source: { ...record.source, marketOrder } }));
      expect(() => readStagedMigration(unit, "mainnet")).toThrow(/ledger range/);
    }
  });
  it("retains thin native and recovery-only sources while keeping the chosen Aggro ADA price independent", () => {
    for (const original of [
      { ...completeSource(), marketOrder: undefined, priceAssets: undefined },
      { ...completeSource(), marketOrder: undefined, nativePrice: undefined },
      { ...completeSource(), nativePrice: undefined, priceAssets: undefined },
      { ...listing, priceLovelace: "0", recoveryOnly: true },
    ]) {
      const record = createStagedMigration(original, "mainnet", "");
      expect(readStagedMigration(unit, "mainnet")).toEqual(record);
      expect(record.source.priceLovelace).toBe("0");
      expect(record.priceLovelace).toBe("");
      clearStagedMigration(record);
    }
    expect(() => createStagedMigration({ ...listing, priceLovelace: "0" }, "mainnet", "")).toThrow();
  });
  it("allows a blank chosen price only until the first signed recovery and never substitutes a native amount for ADA", () => {
    const initial = createStagedMigration(completeSource(), "mainnet", "");
    expect(stagedPrice("")).toBe(false);
    for (const patch of [{ recovery: signed }, { recovered: true }, { listing: signed }, { complete: true }]) {
      expect(() => updateStagedMigration(initial, patch)).toThrow(/positive chosen ADA price/);
      expect(readStagedMigration(unit, "mainnet")).toEqual(initial);
    }
    const priced = updateStagedMigration(initial, { priceLovelace: "42000000" });
    const pending = updateStagedMigration(priced, { recovery: signed });
    expect(pending.source.nativePrice?.quantity).toBe(rawNativeAmount);
    expect(() => updateStagedMigration(pending, { priceLovelace: "" })).toThrow(/positive chosen ADA price/);
    expect(() => updateStagedMigration(pending, { recovery: undefined, priceLovelace: "" })).toThrow(/positive chosen ADA price/);
    const recovered = updateStagedMigration(pending, { recovered: true });
    expect(() => updateStagedMigration(recovered, { priceLovelace: "" })).toThrow(/positive chosen ADA price/);
    const listed = updateStagedMigration(recovered, { listing: { ...signed, hash: "ee".repeat(32) } });
    const complete = updateStagedMigration(listed, { complete: true });
    expect(() => updateStagedMigration(complete, { priceLovelace: "" })).toThrow(/positive chosen ADA price/);
    expect(readStagedMigration(unit, "mainnet")).toEqual(complete);
  });
  it("preserves the server-proved expiry reset paths with their chosen positive ADA price", () => {
    const initial = createStagedMigration(completeSource(), "mainnet", "42000000");
    const pending = updateStagedMigration(initial, { recovery: signed });
    const expiredRecovery = updateStagedMigration(pending, { recovery: undefined });
    expect(expiredRecovery).toMatchObject({ priceLovelace: "42000000", recovered: false, complete: false });
    expect(expiredRecovery.recovery).toBeUndefined();
    const recovered = updateStagedMigration(expiredRecovery, { recovery: signed, recovered: true });
    const listed = updateStagedMigration(recovered, { listing: { ...signed, hash: "ee".repeat(32) } });
    expect(() => updateStagedMigration(listed, { listing: undefined, recovery: undefined, recovered: false, priceLovelace: "" })).toThrow(/positive chosen ADA price/);
    const expiredListing = updateStagedMigration(listed, { listing: undefined });
    expect(expiredListing.recovery).toEqual(signed);
    expect(expiredListing).toMatchObject({ priceLovelace: "42000000", recovered: true, complete: false });
    expect(expiredListing.listing).toBeUndefined();
    expect(readStagedMigration(unit, "mainnet")).toEqual(expiredListing);
  });
  it("requires an explicit chosen ADA price for restored signed or recovered progress", () => {
    const record = createStagedMigration(completeSource(), "mainnet", "");
    for (const patch of [
      { recovery: signed },
      { recovery: signed, recovered: true },
      { recovery: signed, recovered: true, listing: { ...signed, hash: "ee".repeat(32) } },
      { recovery: signed, recovered: true, listing: { ...signed, hash: "ee".repeat(32) }, complete: true },
    ]) {
      sessionStorage.setItem(storageKey, JSON.stringify({ ...record, ...patch }));
      expect(() => readStagedMigration(unit, "mainnet")).toThrow(/positive chosen ADA price/);
    }
  });
  it("binds a complete manifest to the saved profile, network, exact source ref and address, maker and focused source NFT", () => {
    const record = createStagedMigration(completeSource(), "mainnet", "42000000"), order = completeManifest();
    for (const changedOrder of [
      { ...order, network: "preview" },
      { ...order, profile: "flipr-v1" },
      { ...order, orderId: `${order.profile}:${"ab".repeat(32)}#0`, source: { ...order.source, ref: { ...order.source.ref, txHash: "ab".repeat(32) } } },
      { ...order, orderId: `${order.profile}:${order.source.ref.txHash}#1`, source: { ...order.source, ref: { ...order.source.ref, index: 1 } } },
      { ...order, source: { ...order.source, address: VENUE_ADDRESSES["flipr-v1"] } },
      { ...order, makerAuthority: "22".repeat(28) },
      { ...order, refundAddress: addressFromPaymentStake("22".repeat(28), null, "mainnet") },
      { ...order, offered: [], sourceAllocations: undefined, walletFunding: undefined, source: { ...order.source, value: { lovelace: "3000000", assets: [{ unit: incidentalUnit, quantity: "1" }] } } },
      { ...order, offered: [], sourceAllocations: undefined, walletFunding: undefined, source: { ...order.source, value: { lovelace: "3000000", assets: [{ unit, quantity: "2" }] } } },
    ]) {
      sessionStorage.setItem(storageKey, JSON.stringify({ ...record, source: { ...record.source, marketOrder: changedOrder } }));
      expect(() => readStagedMigration(unit, "mainnet")).toThrow();
    }
    for (const patch of [
      { marketOwnerKey: "22".repeat(28) },
      { seller: addressFromPaymentStake("22".repeat(28), null, "mainnet") },
      { collectionPolicyId: "bb".repeat(28) },
      { marketAddress: VENUE_ADDRESSES["flipr-v1"] },
      { marketProfile: "flipr-v1" },
    ]) {
      sessionStorage.setItem(storageKey, JSON.stringify({ ...record, source: { ...record.source, ...patch } }));
      expect(() => readStagedMigration(unit, "mainnet")).toThrow();
    }
  });
  it("rejects malformed manifest shapes, noncanonical Values, changed allocations and out-of-bound quantities", () => {
    const record = createStagedMigration(completeSource(), "mainnet", "42000000"), order = completeManifest();
    for (const marketOrder of [
      null, {}, { ...order, source: null }, { ...order, offered: {} }, { ...order, obligations: null },
      { ...order, source: { ...order.source, datumHash: "bad" } },
      { ...order, source: { ...order.source, value: { lovelace: "18446744073709551616" } } },
      { ...order, source: { ...order.source, value: { ...order.source.value, assets: [{ unit, quantity: "1" }, { unit, quantity: "1" }] } } },
      { ...order, source: { ...order.source, value: { ...order.source.value, assets: [...(order.source.value.assets ?? [])].reverse() } } },
      { ...order, obligations: [{ payoutIndex: 0, address, exact: { lovelace: "0", assets: [{ unit: paymentUnit, quantity: (BigInt(aggregateMaximum) + 1n).toString() }] } }] },
      { ...order, obligations: [{ payoutIndex: 1, address, exact: { lovelace: "1" } }] },
      { ...order, obligations: [{ payoutIndex: 0, address, exact: { lovelace: "0" }, wildcards: [{ policyId: paymentUnit, quantity: "01" }] }] },
      { ...order, obligations: [{ payoutIndex: 0, address, exact: { lovelace: "0" }, wildcards: Array.from({ length: 257 }, () => ({ policyId: paymentUnit, quantity: "1" })) }] },
      { ...order, obligations: Array.from({ length: 81 }, (_, payoutIndex) => ({ payoutIndex, address, exact: { lovelace: "1" } })) },
      { ...order, sourceAllocations: [{ role: "maker", address, value: { lovelace: "3000000", assets: [{ unit, quantity: "1" }] } }] },
      { ...order, sourceAllocations: [{ role: "unknown", address, value: { lovelace: "3000000" } }] },
      { ...order, walletFunding: [{ address, value: { lovelace: "1", assets: [{ unit: fundedUnit, quantity: "5" }] } }] },
      { ...order, walletFunding: [{ address: VENUE_ADDRESSES["flipr-v2"], value: { lovelace: "0", assets: [{ unit: fundedUnit, quantity: "5" }] } }] },
    ]) {
      sessionStorage.setItem(storageKey, JSON.stringify({ ...record, source: { ...record.source, marketOrder } }));
      expect(() => readStagedMigration(unit, "mainnet")).toThrow();
    }
  });
  it("bounds raw native metadata independently without normalizing or rounding it", () => {
    const record = createStagedMigration(completeSource(), "mainnet", "42000000"), original = completeSource();
    for (const patch of [
      { nativePrice: null }, { nativePrice: { ...original.nativePrice, quantity: "0" } },
      { nativePrice: { ...original.nativePrice, quantity: "01" } },
      { nativePrice: { ...original.nativePrice, quantity: (BigInt(aggregateMaximum) + 1n).toString() } },
      { nativePrice: { ...original.nativePrice, quantity: "9".repeat(100) } },
      { nativePrice: { ...original.nativePrice, policyId: "bb" } },
      { nativePrice: { ...original.nativePrice, assetName: "0" } },
      { nativePrice: { ...original.nativePrice, anyToken: "false" } },
      { priceAssets: [{ unit: paymentUnit, quantity: "1" }, { unit: paymentUnit, quantity: "2" }] },
      { priceAssets: [{ unit: paymentUnit, quantity: "-1" }] },
      { priceAssets: [{ unit: paymentUnit, quantity: (BigInt(aggregateMaximum) + 1n).toString() }] },
      { priceAssets: Array.from({ length: 257 }, () => ({ unit: paymentUnit, quantity: "1" })) },
      { recoveryOnly: "true" }, { priceLovelace: "00" }, { priceLovelace: "-1" },
      { priceLovelace: (BigInt(aggregateMaximum) + 1n).toString() },
    ]) {
      sessionStorage.setItem(storageKey, JSON.stringify({ ...record, source: { ...record.source, ...patch } }));
      expect(() => readStagedMigration(unit, "mainnet")).toThrow();
    }
    sessionStorage.removeItem(storageKey);
    const aggregate = createStagedMigration({ ...completeSource(), priceLovelace: aggregateMaximum, nativePrice: { policyId: paymentUnit, assetName: "", quantity: aggregateMaximum, anyToken: true }, priceAssets: [{ unit: paymentUnit, quantity: aggregateMaximum }] }, "mainnet", "1");
    expect(readStagedMigration(unit, "mainnet")).toEqual(aggregate);
  });
  it("rejects a bounded but oversized manifest before writing an unreadable journal", () => {
    const order = completeManifest(), exactAssets = Array.from({ length: 256 }, (_, index) => ({ unit: index.toString(16).padStart(56, "0"), quantity: "18446744073709551615" }));
    const oversized: Listing = { ...completeSource(), marketOrder: { ...order, obligations: Array.from({ length: 12 }, (_, payoutIndex) => ({ payoutIndex, address, exact: { lovelace: "1", assets: exactAssets } })) } };
    expect(() => createStagedMigration(oversized, "mainnet", "42000000")).toThrow(/recovery limit/);
    expect(readStagedMigration(unit, "mainnet")).toBeNull();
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
  it("accepts SDK-validated payment-key pointer owners, including preserved padded pointer wire encodings", () => {
    const record = createStagedMigration(listing, "mainnet", "42000000");
    for (const pointer of [hexAddress(`41${owner}000000`), hexAddress(`41${owner}8080808000808000808000`)]) {
      expect(stagedMigrationOwner(record, ownerSession({ address: pointer, addresses: [] }))).toBe(true);
      expect(stagedMigrationOwner({ ...record, source: { ...record.source, seller: pointer, marketOwnerKey: undefined } }, ownerSession())).toBe(true);
    }
    const scriptStake = hexAddress(`21${owner}${"77".repeat(28)}`);
    expect(stagedMigrationOwner(record, ownerSession({ address: scriptStake, addresses: [] }))).toBe(true);
  });
  it("rejects wrong-network, script and malformed pointer hints while isolating them from a valid connected address", () => {
    const record = createStagedMigration(listing, "mainnet", "42000000");
    for (const hint of [
      "malformed address", hexAddress(`40${owner}000000`), hexAddress(`51${owner}000000`),
      hexAddress(`41${"22".repeat(28)}000000`), hexAddress(`41${owner}00`),
      hexAddress(`41${owner}00000000`), hexAddress(`41${owner}90808080000000`),
    ]) {
      expect(stagedMigrationOwner(record, ownerSession({ address: hint, addresses: [] }))).toBe(false);
      expect(stagedMigrationOwner(record, ownerSession({ address: hint, addresses: [address] }))).toBe(true);
      expect(stagedMigrationOwner(record, ownerSession({ address, addresses: [hint] }))).toBe(true);
    }
    expect(stagedMigrationOwner({ ...record, source: { ...record.source, marketOwnerKey: "22".repeat(28) } }, ownerSession())).toBe(false);
  });
  it("round-trips the narrow C8 review receipt without accepting malformed saved receipt data", () => {
    const record = createStagedMigration({ ...listing, venue: "tokenriot", marketProfile: "tokenriot-market", marketAddress: VENUE_ADDRESSES.tokenriot }, "mainnet", "42000000");
    const recoveryReview: NonNullable<StagedBody["recoveryReview"]> = { kind: "tokenriot-c8", configurationRef: { txHash: "ab".repeat(32), index: 2 }, cashier: { address, lovelace: "2000000" } };
    const pending = updateStagedMigration(record, { recovery: { ...signed, recoveryReview } });
    expect(readStagedMigration(unit, "mainnet")?.recovery?.recoveryReview).toEqual(recoveryReview);
    expect(pending.recovery?.recoveryReview).not.toBe(recoveryReview);
    for (const malformed of [
      null, { ...recoveryReview, kind: "other" },
      { ...recoveryReview, configurationRef: { ...recoveryReview.configurationRef, index: 65536 } },
      { ...recoveryReview, configurationRef: { ...recoveryReview.configurationRef, txHash: "bad" } },
      { ...recoveryReview, cashier: { address, lovelace: "01" } },
      { ...recoveryReview, cashier: { address: "malformed", lovelace: "1" } },
      { ...recoveryReview, additionalOutput: true },
    ]) {
      sessionStorage.setItem(storageKey, JSON.stringify({ ...pending, recovery: { ...signed, recoveryReview: malformed } }));
      expect(() => readStagedMigration(unit, "mainnet")).toThrow();
    }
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
