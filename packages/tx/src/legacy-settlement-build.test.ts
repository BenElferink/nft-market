// @vitest-environment node
import { Address, Assets, Data, DatumHash, KeyHash, Time, Transaction, TransactionHash, mainnet } from "@evolution-sdk/evolution";
import type { ContractRelease, PublicUTxO } from "@aggro/api";
import type { Listing, MarketAction, TxBuildSpec, TxIntent } from "@aggro/types";
import { afterEach, describe, expect, it, vi } from "vitest";

// Candidate approval is confined to this test module. The real catalog keeps
// every unproven V1 purchase disabled while the parent integration proves Go.
vi.mock("@aggro/types", async original => {
  const types = await original<typeof import("@aggro/types")>();
  return { ...types, marketProfileCan: (id: string, action: MarketAction) => (["jpg-legacy-buysell", "genesis-v3"].includes(id) && action === "buy") || types.marketProfileCan(id, action) };
});
import historical from "../test-fixtures/legacy-mainnet-witnesses.json";
import deployments from "../test-fixtures/legacy-deployments.json";
import holderReleases from "../test-fixtures/holder-releases.json";
import protocol from "../test-fixtures/mainnet-protocol-2026-10-14.json";
import { approvedReleases } from "./approved-release.ts";
import { buildUnsignedTx, type BuildWallet } from "./build-tx.ts";
import { datumWitnessPreimages } from "./datum-witness.ts";
import { applyFeeQuote, type FeeQuote, type HolderEvidence } from "./fees.ts";
import { planForeignLegacyBuy } from "./foreign-settlement.ts";
import { legacyFeeReceipt, assertLegacyFeeReceipt } from "./legacy-fee-authorization.ts";
import { decodeLegacyMarketDatum } from "./legacy-market.ts";
import { serviceTag } from "./plutus-data.ts";
import { decodeUTxO, makePublicChainClient, type PublicAPI } from "./public-provider.ts";
import { addressFromPaymentStake, paymentKeyHashHex } from "./scripts.ts";
import { resolveVenueOrder } from "./venue-spend.ts";

const previous = approvedReleases.mainnet;
afterEach(() => { approvedReleases.mainnet = previous; });
const payer = addressFromPaymentStake("11".repeat(28), "22".repeat(28), "mainnet");
const holder = addressFromPaymentStake("33".repeat(28), "44".repeat(28), "mainnet");
async function fixture(profile: "jpg-legacy-buysell" | "genesis-v3", categories = 0, cost = protocol.coinsPerUtxoByte) {
  approvedReleases.mainnet = holderReleases.mainnet as ContractRelease;
  const w = historical.witnesses.find(w => w.profile === profile)!;
  const source: PublicUTxO = { ...w.source, datumType: "hash", datumHash: w.datumHash, datum: w.datumCbor };
  const owner = decodeLegacyMarketDatum(w.datumCbor, profile)!.owner, asset = source.assets[0]!;
  const listing: Listing = { id: "legacy-sdk-proof", chain: "cardano", venue: profile === "genesis-v3" ? "genesishouse" : "jpg-v2", marketProfile: profile, marketAddress: source.address, marketOwnerKey: owner, utxo: { txHash: source.txHash, index: source.index }, seller: addressFromPaymentStake(owner, null, "mainnet"), priceLovelace: "1", name: "Legacy NFT", image: "", asset: { policyId: asset.unit.slice(0, 56), assetName: asset.unit.slice(56), unit: asset.unit, quantity: "1" }, collectionPolicyId: asset.unit.slice(0, 56) };
  const evidence: HolderEvidence[] = Array.from({ length: categories }, (_, index) => ({ categoryId: `fixture-${index}`, policyId: (index ? "b2" : "b1").repeat(28), unit: (index ? "b2" : "b1").repeat(28) + "01", outRef: { txHash: (index ? "f2" : "f1").repeat(32), index: 0 }, holderPaymentKey: paymentKeyHashHex(holder), holderAddress: holder }));
  const rows: PublicUTxO[] = [source,
    { txHash: "aa".repeat(32), index: 0, address: payer, lovelace: "1000000000", assets: [] },
    { txHash: "bb".repeat(32), index: 0, address: payer, lovelace: "50000000", assets: [] },
    { txHash: "dd".repeat(32), index: 0, address: payer, lovelace: "10000000000", assets: [], datumType: "hash", datumHash: "dd".repeat(32) },
    ...evidence.map(item => ({ ...item.outRef, address: holder, lovelace: "3000000", assets: [{ unit: item.unit, quantity: "1" }, { unit: "66".repeat(28) + "02", quantity: "7" }] })),
  ];
  const now = BigInt(Date.now()), slot = Time.unixTimeToSlot(now, mainnet.slotConfig), evaluated: string[] = [];
  const api = { protocol: async () => ({ ...protocol, coinsPerUtxoByte: cost }), chainContext: async () => ({ network: "mainnet", slot: slot.toString(), blockSlot: slot.toString(), unixTimeMs: now.toString() }), script: async () => ({ language: "PlutusV1" as const, cbor: deployments.profiles.find(p => p.id === profile)!.cbor }), datum: async () => ({ cbor: w.datumCbor }),
    utxos: async (input: { body: { address?: string; addresses?: string[]; unit?: string; refs?: Array<{ txHash: string; index: number }> } }) => rows.filter(row => input.body.addresses ? input.body.addresses.includes(row.address) : input.body.address ? input.body.address === row.address : input.body.unit ? row.assets.some(asset => asset.unit === input.body.unit) : input.body.refs?.some(ref => ref.txHash === row.txHash && ref.index === row.index)),
    // Only SDK construction is tested here; real deployed execution is covered
    // by legacy_purchase_test.go and the separate browser-to-Go integration.
    evaluate: async (input: { body: { cbor: string } }) => { evaluated.push(input.body.cbor); return Transaction.fromCBORHex(input.body.cbor).body.inputs.flatMap((ref, index) => TransactionHash.toHex(ref.transactionId) === source.txHash && ref.index === BigInt(source.index) ? [{ tag: "spend", index, memory: "1000", cpu: "5000" }] : []); },
  };
  const client = makePublicChainClient(api as unknown as PublicAPI, "mainnet");
  const resolved = await resolveVenueOrder(client, decodeUTxO(source), listing, "mainnet", "buy", new Map());
  const receipt = legacyFeeReceipt(holderReleases.mainnet.feeAuthorizationKeyHash, source);
  const settlement = planForeignLegacyBuy(resolved, decodeUTxO(source), await client.getProtocolParameters(), payer, receipt);
  listing.marketTerms = settlement.terms; listing.priceLovelace = settlement.price.toString();
  const quote: FeeQuote = { id: "legacy-quote", programId: "fixture", network: "mainnet", releaseId: holderReleases.mainnet.id, changeAddress: payer, action: "buy", assetCount: 1, confirmedCount: categories ? 300 : 0, tier: categories ? 3 : 0, serviceLovelace: categories ? (2_000_000n - BigInt(categories) * 1_000_000n).toString() : "5000000", ...(categories ? { baseServiceLovelace: "2000000", holderDiscountLovelace: (BigInt(categories) * 1_000_000n).toString(), holderCategories: evidence.map(item => item.categoryId), holderEvidence: evidence, benefitsConfigVersion: "fixture", identityVerified: true } : { identityVerified: false }), feeAuthorizationKeyHash: holderReleases.mainnet.feeAuthorizationKeyHash, expiresAt: new Date(Number(now + 300_000n)).toISOString(), expiresAtSlot: (slot + 300n).toString() };
  const intent: TxIntent = { kind: "buy", chain: "cardano", venue: listing.venue, aggroService: true, description: "SDK legacy purchase", notes: [], payouts: [{ address: holderReleases.mainnet.serviceAddress, label: "Aggro service fee", lovelace: "5000000" }], build: { action: "buy", listings: [listing] } };
  const wallet: BuildWallet = { changeAddress: payer, addresses: [payer, holder] };
  const build = () => buildUnsignedTx({ intent: applyFeeQuote(intent, quote), wallet, network: "mainnet", client });
  return { build, wallet, rows, evidence, evaluated, receipt, quote, listing, source, settlement, client, intent };
}

describe("real SDK V1 purchase construction without database services", () => {
  it.each(["jpg-legacy-buysell", "genesis-v3"] as const)("constructs %s with one body signer and an exact receipt-bearing NFT output", async profile => {
    const f = await fixture(profile), built = await f.build(), tx = Transaction.fromCBORHex(built.cbor);
    expect(f.evaluated.at(-1)).toBe(built.cbor);
    expect(datumWitnessPreimages(built.cbor)).toEqual([f.source.datum as string]);
    expect(tx.body.requiredSigners?.map(key => KeyHash.toHex(key))).toEqual([paymentKeyHashHex(payer)]);
    expect(tx.body.referenceInputs?.length ?? 0).toBe(0);
    const delivery = tx.body.outputs.find(out => Assets.getByUnit(out.assets, f.receipt.unit) === 1n)!;
    expect(Assets.getByUnit(delivery.assets, f.listing.asset.unit)).toBe(1n);
    expect(Address.toBech32(delivery.address)).toBe(payer);
    expect(() => assertLegacyFeeReceipt(tx, f.receipt, delivery)).not.toThrow();
    expect([...tx.body.inputs, ...(tx.body.collateralInputs ?? [])].some(ref => TransactionHash.toHex(ref.transactionId) === "dd".repeat(32))).toBe(false);
    const service = tx.body.outputs.filter(out => out.datumOption?._tag === "DatumHash" && DatumHash.toHex(out.datumOption) === DatumHash.toHex(Data.toDatumHash(serviceTag())));
    expect(service).toHaveLength(1); expect(Assets.lovelaceOf(service[0]!.assets)).toBe(5_000_000n);
    expect(tx.body.outputs.some(out => out.datumOption?._tag === "InlineDatum")).toBe(false);
  });
  it.each([1, 2])("consumes and returns %i HD holder proofs without adding body signers", async categories => {
    const f = await fixture("jpg-legacy-buysell", categories), tx = Transaction.fromCBORHex((await f.build()).cbor);
    expect(tx.body.requiredSigners?.map(key => KeyHash.toHex(key))).toEqual([paymentKeyHashHex(payer)]);
    expect(tx.body.referenceInputs?.length ?? 0).toBe(0);
    for (const item of f.evidence) {
      expect(tx.body.inputs.some(ref => TransactionHash.toHex(ref.transactionId) === item.outRef.txHash)).toBe(true);
      const returned = tx.body.outputs.filter(out => Assets.getByUnit(out.assets, item.unit) === 1n);
      expect(returned).toHaveLength(1); expect(Address.toBech32(returned[0]!.address)).toBe(payer); expect(returned[0]!.datumOption).toBeUndefined();
      expect(Assets.getByUnit(returned[0]!.assets, "66".repeat(28) + "02")).toBe(BigInt(categories) * 7n);
    }
  });
  it("includes the receipt's increased NFT minimum in the confirmation and rejects changed terms", async () => {
    const f = await fixture("jpg-legacy-buysell", 0, "10000");
    expect(f.settlement.nftDeposit).toBeGreaterThan(2_000_000n);
    await expect(f.build()).resolves.toHaveProperty("cbor");
    f.listing.marketTerms!.nftDepositLovelace = "2000000";
    await expect(f.build()).rejects.toThrow(/minimum UTxO funding changed/);
  });
  it("ignores caller-supplied internal descriptors and requires the pinned quote authority", async () => {
    const f = await fixture("jpg-legacy-buysell");
    f.wallet.operationLegacy = { owner: "00".repeat(28), refundAddress: holder, sourceId: "injected", datumHash: "00".repeat(32), requiresOwnerInput: true };
    await expect(f.build()).resolves.toHaveProperty("cbor");
    f.quote.feeAuthorizationKeyHash = "cc".repeat(28);
    await expect(f.build()).rejects.toThrow(/private fee authorization quote/);
  });
  it("rejects holder evidence carried by a hash-datum wallet input", async () => {
    const f = await fixture("jpg-legacy-buysell", 1);
    const proof = f.rows.find(row => row.txHash === f.evidence[0]!.outRef.txHash)!;
    proof.datumType = "hash"; proof.datumHash = "ff".repeat(32);
    await expect(f.build()).rejects.toThrow(/ordinary wallet NFT/);
  });
  it("rejects receipt policies as trade targets before querying wallet inputs", async () => {
    const f = await fixture("jpg-legacy-buysell");
    const listing = { ...f.listing, asset: { policyId: f.receipt.policy, assetName: f.receipt.unit.slice(56), unit: f.receipt.unit, quantity: "1" }, collectionPolicyId: f.receipt.policy };
    const offer = { id: "receipt-offer", chain: "cardano" as const, venue: "aggro" as const, utxo: { txHash: "cc".repeat(32), index: 0 }, offeror: holder, policyId: f.receipt.policy, assetName: f.receipt.unit.slice(56), kind: "asset" as const, amountLovelace: "50000000" };
    const specs: TxBuildSpec[] = [
      { action: "list", items: [{ unit: f.receipt.unit, quantity: "1", name: "Receipt", priceLovelace: "50000000" }] },
      { action: "buy", listings: [listing] }, { action: "migrate", listing }, { action: "update-price", listing, newPriceLovelace: "60000000" },
      { action: "offer", target: { kind: "asset", policyId: f.receipt.policy, assetName: f.receipt.unit.slice(56) }, amountLovelace: "50000000" },
      { action: "accept-offer", offer, assetUnit: f.receipt.unit },
    ];
    const query = vi.spyOn(f.client, "getUtxosForAddresses");
    for (const spec of specs) await expect(buildUnsignedTx({ intent: { ...f.intent, build: spec }, wallet: f.wallet, network: "mainnet", client: f.client })).rejects.toThrow(/receipts are protocol assets/);
    expect(query).not.toHaveBeenCalled();
  });
});
