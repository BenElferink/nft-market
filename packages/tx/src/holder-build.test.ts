// @vitest-environment node
import { Address, Assets, Data, KeyHash, Mint, Time, Transaction, TransactionBody, TransactionHash, mainnet } from "@evolution-sdk/evolution";
import type { PublicUTxO, ContractRelease } from "@aggro/api";
import type { Offer, TxIntent } from "@aggro/types";
import { afterEach, describe, expect, it } from "vitest";
import { approvedReleases } from "./approved-release.ts";
import holderReleases from "../test-fixtures/holder-releases.json";
import protocol from "../test-fixtures/mainnet-protocol-2026-10-14.json";
import { buildUnsignedRegistryTx } from "./registry-build.ts";
import { buildUnsignedTx, finishTransaction } from "./build-tx.ts";
import { applyFeeQuote, type FeeQuote, type HolderEvidence } from "./fees.ts";
import { bidDatum, registryDatum } from "./plutus-data.ts";
import { acceptOfferIntent, listIntent, offerIntent, rejectOfferIntent } from "./intents.ts";
import { addressFromPaymentStake, paymentKeyHashHex } from "./scripts.ts";
import { makePublicChainClient, type PublicAPI } from "./public-provider.ts";

const previous = approvedReleases.mainnet;
afterEach(() => { approvedReleases.mainnet = previous; });
const payer = addressFromPaymentStake("11".repeat(28), "22".repeat(28), "mainnet");
const holder = addressFromPaymentStake("33".repeat(28), "44".repeat(28), "mainnet");
function fixture(categories: number, cost = protocol.coinsPerUtxoByte, collateralPercentage = protocol.collateralPercentage) {
  approvedReleases.mainnet = holderReleases.mainnet as ContractRelease;
  const evidence: HolderEvidence[] = Array.from({ length: categories }, (_, index) => ({ categoryId: `synthetic-${index}`, policyId: (index ? "bb" : "aa").repeat(28), unit: (index ? "bb" : "aa").repeat(28) + "01", outRef: { txHash: (index ? "dd" : "cc").repeat(32), index: 0 }, holderPaymentKey: paymentKeyHashHex(holder), holderAddress: holder }));
  const rows: PublicUTxO[] = [{ txHash: "ee".repeat(32), index: 0, address: payer, lovelace: "500000000", assets: [] }, ...evidence.map(item => ({ ...item.outRef, address: holder, lovelace: "3000000", assets: [{ unit: item.unit, quantity: "1" }] }))];
  rows.push({ txHash: "99".repeat(32), index: 0, address: holderReleases.mainnet.scripts.registry.address, lovelace: "3000000", assets: [{ unit: holderReleases.mainnet.scripts.registry.hash + "77".repeat(28), quantity: "1" }], datumType: "inline", datum: Data.toCBORHex(registryDatum({ policyId: "77".repeat(28), ownerVkh: paymentKeyHashHex(payer), royaltyBps: 0n, metadataHash: "00".repeat(32) })) });
  const now = BigInt(Date.now()), slot = Time.unixTimeToSlot(now, mainnet.slotConfig);
  const quote: FeeQuote = { id: "synthetic-quote", programId: "synthetic", network: "mainnet", releaseId: holderReleases.mainnet.id, changeAddress: payer, action: "offer", assetCount: 1, confirmedCount: 300, tier: 3, serviceLovelace: (2_000_000n - BigInt(categories) * 1_000_000n).toString(), baseServiceLovelace: "2000000", holderDiscountLovelace: (BigInt(categories) * 1_000_000n).toString(), holderCategories: evidence.map(item => item.categoryId), holderEvidence: evidence, benefitsConfigVersion: "synthetic-v1", verificationPoint: { slot: slot.toString(), hash: "00".repeat(32) }, feeAuthorizationKeyHash: holderReleases.mainnet.feeAuthorizationKeyHash, expiresAt: new Date(Number(now + 300_000n)).toISOString(), expiresAtSlot: (slot + 300n).toString(), identityVerified: true };
  const api = { chainContext: async () => ({ network: "mainnet", slot: slot.toString(), blockSlot: slot.toString(), unixTimeMs: now.toString() }), protocol: async () => ({ ...protocol, coinsPerUtxoByte: cost, collateralPercentage }), evaluate: async (input: { body: { cbor: string } }) => Transaction.fromCBORHex(input.body.cbor).body.inputs.flatMap((ref, index) => ["99".repeat(32), "88".repeat(32)].includes(TransactionHash.toHex(ref.transactionId)) ? [{ tag: "spend", index, memory: "1000", cpu: "5000" }] : []), utxos: async (input: { body: { addresses?: string[]; unit?: string; refs?: Array<{ txHash: string; index: number }> } }) => rows.filter(row => input.body.addresses ? input.body.addresses.includes(row.address) : input.body.unit ? row.assets.some(asset => asset.unit === input.body.unit) : input.body.refs?.some(ref => ref.txHash === row.txHash && ref.index === row.index)) };
  const client = makePublicChainClient(api as unknown as PublicAPI, "mainnet");
  const build = () => buildUnsignedTx({ intent: applyFeeQuote(offerIntent("50000000", { kind: "collection", policyId: "77".repeat(28) }, { quantity: "1" }), quote), wallet: { changeAddress: payer, addresses: [payer, holder] }, network: "mainnet", client });
  const buildRegistry = () => buildUnsignedRegistryTx({ operation: { action: "update", policyId: "77".repeat(28), royaltyBps: 0n, metadataHash: "01".repeat(32) }, feeQuote: { ...quote, action: "update" }, wallet: { changeAddress: payer, addresses: [payer, holder] }, network: "mainnet", client });
  const buildIntent = (intent: TxIntent) => buildUnsignedTx({ intent: applyFeeQuote(intent, { ...quote, action: intent.build!.action }), wallet: { changeAddress: payer, addresses: [payer, holder] }, network: "mainnet", client });
  return { rows, evidence, quote, client, build, buildRegistry, buildIntent };
}

describe("holder quote construction with the real fee estimator", () => {
  it.each([1, 2])("keeps %i categories as references and constructs the exact discounted output", async categories => {
    const f = fixture(categories), built = await f.build(), tx = Transaction.fromCBORHex(built.cbor);
    const markers = tx.body.outputs.filter(output => output.datumOption?._tag === "InlineDatum" && output.datumOption.data instanceof Data.Constr && output.datumOption.data.index === 2n);
    expect(markers).toHaveLength(categories === 2 ? 0 : 1);
    if (markers.length) { expect(Assets.lovelaceOf(markers[0]!.assets)).toBe(1_000_000n); expect(Address.toBech32(markers[0]!.address)).toBe(holderReleases.mainnet.serviceAddress); }
    const keys = tx.body.requiredSigners?.map(key => KeyHash.toHex(key));
    expect(keys).toContain(f.quote.feeAuthorizationKeyHash); expect(keys).toContain(paymentKeyHashHex(payer)); expect(keys).toContain(paymentKeyHashHex(holder));
    for (const evidence of f.evidence) {
      const matches = (ref: { transactionId: TransactionHash.TransactionHash }) => TransactionHash.toHex(ref.transactionId) === evidence.outRef.txHash;
      expect(tx.body.inputs.some(matches)).toBe(false); expect(tx.body.collateralInputs?.some(matches) ?? false).toBe(false); expect(tx.body.referenceInputs?.some(matches)).toBe(true);
    }
    // Three distinct required keys reserve three full VKey witnesses before signing.
    expect(keys).toHaveLength(3);
    expect(tx.body.fee).toBeGreaterThan(BigInt(protocol.minFeeA) * BigInt(built.cbor.length / 2 + 3 * 101) + BigInt(protocol.minFeeB));
  });
  it.each([1, 2])("builds registry updates with %i holder categories and exact continuations", async categories => {
    const f = fixture(categories), tx = Transaction.fromCBORHex((await f.buildRegistry()).cbor);
    const markers = tx.body.outputs.filter(output => output.datumOption?._tag === "InlineDatum" && output.datumOption.data instanceof Data.Constr && output.datumOption.data.index === 2n);
    expect(markers).toHaveLength(categories === 2 ? 0 : 1);
    expect(tx.body.outputs.some(output => Address.toBech32(output.address) === holderReleases.mainnet.scripts.registry.address && Assets.getByUnit(output.assets, holderReleases.mainnet.scripts.registry.hash + "77".repeat(28)) === 1n)).toBe(true);
    expect(tx.body.requiredSigners?.map(key => KeyHash.toHex(key))).toContain(f.quote.feeAuthorizationKeyHash);
  });
  it("deduplicates reference inputs when one wallet output proves both categories", async () => {
    const f = fixture(2);
    f.rows[1]!.assets.push(...f.rows[2]!.assets); f.rows.splice(2,1);
    f.evidence[1]!.outRef = { ...f.evidence[0]!.outRef };
    const tx = Transaction.fromCBORHex((await f.build()).cbor);
    expect(tx.body.referenceInputs).toHaveLength(1);
  });
  it.each([false, true])("funds from a mixed NFT/ADA proof and returns the NFT to active change (registry: %s)", async registry => {
    const f = fixture(1); f.rows[1]!.lovelace = "500000000";
    const incidental = "66".repeat(28)+"02"; f.rows[1]!.assets.push({ unit: incidental, quantity: "7" });
    if (registry) { f.rows[0]!.lovelace = "1000000"; } else { f.rows.splice(0,1); }
    const tx = Transaction.fromCBORHex((await (registry ? f.buildRegistry() : f.build())).cbor);
    const proof = f.evidence[0]!;
    expect(tx.body.inputs.some(ref => TransactionHash.toHex(ref.transactionId) === proof.outRef.txHash)).toBe(true);
    expect(tx.body.referenceInputs?.some(ref => TransactionHash.toHex(ref.transactionId) === proof.outRef.txHash) ?? false).toBe(false);
    expect(tx.body.collateralInputs?.some(ref => TransactionHash.toHex(ref.transactionId) === proof.outRef.txHash) ?? false).toBe(false);
    const returned = tx.body.outputs.filter(output => Assets.getByUnit(output.assets, proof.unit) > 0n);
    expect(returned).toHaveLength(1); expect(Assets.getByUnit(returned[0]!.assets, proof.unit)).toBe(1n);
    expect(Address.toBech32(returned[0]!.address)).toBe(payer); expect(returned[0]!.datumOption).toBeUndefined(); expect(returned[0]!.scriptRef).toBeUndefined();
    expect(Assets.getByUnit(returned[0]!.assets, incidental)).toBe(7n);
  });
  it.each(["list", "accept-offer", "reject-offer"] as const)("retains a holder proof co-located with the unrelated NFT used by %s", async action => {
    const f = fixture(1), target = "77".repeat(28)+"01", incidental = "66".repeat(28)+"02";
    f.rows[1]!.assets.push({ unit: target, quantity: "1" }, { unit: incidental, quantity: "7" });
    if (action !== "list") {
      f.rows[0]!.lovelace = "1000000";
      f.rows.push(...["31", "32", "33"].map(value => ({ txHash: value.repeat(32), index: 0, address: payer, lovelace: "1000000", assets: [] })));
    }
    const offeror = addressFromPaymentStake("55".repeat(28), null, "mainnet");
    const offer: Offer = { id: "co-located-bid", venue: "aggro", chain: "cardano", utxo: { txHash: "88".repeat(32), index: 0 }, kind: "asset", policyId: "77".repeat(28), assetName: "01", amountLovelace: "50000000", offeror };
    if (action !== "list") f.rows.push({ ...offer.utxo, address: holderReleases.mainnet.scripts.bid.address, lovelace: offer.amountLovelace, assets: [], datumType: "inline", datum: Data.toCBORHex(bidDatum({ offerorVkh: paymentKeyHashHex(offeror), policyId: offer.policyId, assetName: "01", amount: 50_000_000n, stakeHex: null, kind: "asset" })) });
    const intent = action === "list" ? listIntent([{ unit: target, quantity: "1", name: "Unrelated NFT", priceLovelace: "100000000" }]) : action === "accept-offer" ? acceptOfferIntent(offer, { assetUnit: target, sellerAddress: holder, royalty: { bps: 0n, address: payer } }) : rejectOfferIntent(offer);
    const tx = Transaction.fromCBORHex((await f.buildIntent(intent)).cbor), proof = f.evidence[0]!;
    expect(tx.body.inputs.filter(ref => TransactionHash.toHex(ref.transactionId) === proof.outRef.txHash)).toHaveLength(1);
    expect(tx.body.referenceInputs?.some(ref => TransactionHash.toHex(ref.transactionId) === proof.outRef.txHash) ?? false).toBe(false);
    expect(tx.body.collateralInputs?.some(ref => TransactionHash.toHex(ref.transactionId) === proof.outRef.txHash) ?? false).toBe(false);
    const returned = tx.body.outputs.filter(output => Assets.getByUnit(output.assets, proof.unit) > 0n);
    expect(returned).toHaveLength(1); expect(Address.toBech32(returned[0]!.address)).toBe(payer);
    expect(returned[0]!.datumOption).toBeUndefined(); expect(returned[0]!.scriptRef).toBeUndefined();
    expect(Assets.getByUnit(returned[0]!.assets, incidental)).toBe(7n);
    const targetOutput = tx.body.outputs.find(output => Assets.getByUnit(output.assets, target) > 0n)!;
    expect(Address.toBech32(targetOutput.address)).toBe(action === "list" ? holderReleases.mainnet.scripts.ask.address : action === "accept-offer" ? offeror : payer);
  });
  it("collects a co-located bulk listing input once and retains its holder NFT", async () => {
    const f = fixture(1), targets = ["01", "02"].map(name => "77".repeat(28)+name);
    f.rows[1]!.assets.push(...targets.map(unit => ({ unit, quantity: "1" })));
    Object.assign(f.quote, { assetCount: 2, baseServiceLovelace: "10000000", holderDiscountLovelace: "5000000", serviceLovelace: "5000000" });
    const tx = Transaction.fromCBORHex((await f.buildIntent(listIntent(targets.map((unit, index) => ({ unit, quantity: "1", name: `Unrelated ${index}`, priceLovelace: "100000000" }))))).cbor);
    expect(tx.body.inputs.filter(ref => TransactionHash.toHex(ref.transactionId) === f.evidence[0]!.outRef.txHash)).toHaveLength(1);
    for (const unit of targets) expect(tx.body.outputs.some(output => Address.toBech32(output.address) === holderReleases.mainnet.scripts.ask.address && Assets.getByUnit(output.assets, unit) === 1n)).toBe(true);
    expect(tx.body.outputs.some(output => Address.toBech32(output.address) === payer && !output.datumOption && Assets.getByUnit(output.assets, f.evidence[0]!.unit) === 1n)).toBe(true);
  });
  it.each([false, true])("handles four one-ADA collateral outputs with mixed proof funding (registry: %s)", async registry => {
    const f = fixture(1); f.rows[1]!.lovelace = "500000000"; f.rows[0]!.lovelace = "1000000";
    f.rows.push(...["21", "22", "23"].map(value => ({ txHash: value.repeat(32), index: 0, address: payer, lovelace: "1000000", assets: [] })));
    const tx = Transaction.fromCBORHex((await (registry ? f.buildRegistry() : f.build())).cbor);
    const proof = f.evidence[0]!;
    expect(tx.body.inputs.some(ref => TransactionHash.toHex(ref.transactionId) === proof.outRef.txHash)).toBe(true);
    expect(tx.body.collateralInputs?.some(ref => TransactionHash.toHex(ref.transactionId) === proof.outRef.txHash) ?? false).toBe(false);
    if (registry) { expect(tx.body.collateralInputs).toHaveLength(3); expect(tx.body.totalCollateral).toBe(3_000_000n); }
    const returned = tx.body.outputs.find(output => Assets.getByUnit(output.assets, proof.unit) === 1n)!;
    expect(Address.toBech32(returned.address)).toBe(payer); expect(returned.datumOption).toBeUndefined();
  });
  it("rejects fallback collateral below the final network fee's protocol percentage", async () => {
    const f = fixture(1, protocol.coinsPerUtxoByte, 5000); f.rows[1]!.lovelace = "500000000"; f.rows[0]!.lovelace = "1000000";
    await expect(f.buildRegistry()).rejects.toThrow(/collateral.*actual fee/);
  });
  it.each([1n, -1n])("rejects a finished body that mints or burns the proof NFT (%s)", async quantity => {
    const f = fixture(1), original = Transaction.fromCBORHex((await f.build()).cbor), proof = f.evidence[0]!;
    const mint = Mint.fromCBORHex(`a1581c${proof.policyId}a14101${quantity === 1n ? "01" : "20"}`);
    const altered = new Transaction.Transaction({ ...original, body: new TransactionBody.TransactionBody({ ...original.body, mint }) });
    // Inject an adversarial finished body after balancing, exercising the final
    // retention guard independently from coin-selection and ledger conservation.
    const selected = {
      addSigner() { return this; }, readFrom() { return this; }, setValidity() { return this; },
      getPrograms() { return []; }, async build() { return { toTransaction: async () => altered }; },
    };
    await expect(finishTransaction(f.client, selected as unknown as Parameters<typeof finishTransaction>[1], { changeAddress: payer, addresses: [payer, holder], feeQuote: f.quote }, [])).rejects.toThrow(/cannot be minted/);
  });
  it("rejects one ADA when current protocol minimum requires more; never pads the quote", async () => {
    await expect(fixture(1, "10000").build()).rejects.toThrow(/minimum|UTxO/i);
  });
  it("rejects a stale proof and a quote using a different authorization key", async () => {
    const stale = fixture(1); stale.rows.splice(1, 1); await expect(stale.build()).rejects.toThrow(/stale/);
    const wrong = fixture(1); wrong.quote.feeAuthorizationKeyHash = "cd".repeat(28); await expect(wrong.build()).rejects.toThrow(/authorization key/);
  });
});
