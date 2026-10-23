// @vitest-environment node
import { Address, Assets, Data, KeyHash, PrivateKey, Time, Transaction, TransactionBody, TransactionHash, TxOut, mainnet } from "@evolution-sdk/evolution";
import type { ProtocolParameters } from "@evolution-sdk/evolution/sdk/provider/Provider";
import type { ContractRelease, PublicUTxO } from "@aggro/api";
import type { Listing, Offer, TxIntent } from "@aggro/types";
import { afterAll, beforeAll, describe, expect, it, vi } from "vitest";
import { blake2b } from "@noble/hashes/blake2.js";

import legacyDeployment from "../test-fixtures/jab-legacy-deployment.json";
import recoveryDeployments from "../test-fixtures/jab-recovery-deployments.json";
import protocol from "../test-fixtures/mainnet-protocol-2026-10-14.json";
import { createForeignGoHarness } from "../test-fixtures/foreign-browser-harness.ts";
import { approvedReleases } from "./approved-release.ts";
import { buildUnsignedTx } from "./build-tx.ts";
import { authenticateDatum, datumWitnessPreimages, decodeDatumTransaction, serializeDatumTransaction, transactionRedeemers, withDatumWitnesses } from "./datum-witness.ts";
import { bytesToHex, hexToBytes } from "./hex.ts";
import { jabAddressData, jabAddressFromBech32 } from "./jab-market.ts";
import { decodeUTxO, makePublicChainClient, type PublicAPI } from "./public-provider.ts";
import { addressFromPaymentStake, paymentKeyHashHex } from "./scripts.ts";
import { compileRelease } from "./release-cli.ts";
import { applyFeeQuote, type FeeQuote } from "./fees.ts";
import { databaseBackedIntegrationEnabled } from "./integration-prerequisites.ts";
import { legacyFeeReceipt } from "./legacy-fee-authorization.ts";
import { jabLegacySourceFromUtxo } from "./jab-legacy-settlement.ts";
import { planJabLegacyPurchase } from "./jab-legacy.ts";
import { jabLegacySourceManifest } from "./jab-remaining-value.ts";
import { jpgValueSourceFromUtxo } from "./jpg-value-ask.ts";
import { parseVenueValue } from "./venue-value.ts";

const seed = "11".repeat(32), actorKey = KeyHash.toHex(KeyHash.fromPrivateKey(PrivateKey.fromHex(seed))), actor = addressFromPaymentStake(actorKey, "22".repeat(28), "mainnet");
const authority = KeyHash.toHex(KeyHash.fromPrivateKey(PrivateKey.fromHex("79".repeat(32)))), seller = addressFromPaymentStake("44".repeat(28), "55".repeat(28), "mainnet");
const fundingUnit = "99".repeat(28) + "02";
const unit = "66".repeat(28) + "01", token = "77".repeat(28) + "aa", stake = "1e3ef6f3295e88c97a5871b06a5d28ccb588ab150aa7cb86b8db9194";
const c = (index: bigint, fields: Data.Data[]) => new Data.Constr({ index, fields });
const hasDB = databaseBackedIntegrationEnabled();
let release: ContractRelease, harness: ReturnType<typeof createForeignGoHarness>;
const previous = approvedReleases.mainnet;
beforeAll(() => { release = compileRelease("mainnet", "01".repeat(32) + "#0", "private-job-proof", authority); approvedReleases.mainnet = release; harness = createForeignGoHarness({}); }, 60_000);
afterAll(() => { harness?.cleanup(); approvedReleases.mainnet = previous; vi.useRealTimers(); });
function marker<T>(output: string, prefix: string): T { const line = output.split("\n").find(line => line.startsWith(prefix)); if (!line) throw new Error(output); return JSON.parse(line.slice(prefix.length)) as T; }
type Profile = "jab-legacy" | "jab-instant-buy" | "jab-offer";
type Form = "standard" | "bundle" | "token" | "underfunded" | "typed-negative" | "pointer" | "malformed";
// Factory metadata must follow the live source's current trading admission.
// Recovering a qualified basket does not make that basket recovery-only.
function refreshSourceReview(env: {profile: Profile; source: PublicUTxO; raw: string; intent: TxIntent}) {
  const b = env.intent.build;
  if (!b || b.action !== "buy" && b.action !== "unlist") return;
  const listing = b.listings[0]!;
  const witness = authenticateDatum(env.raw, env.source.datumHash!);
  const source = decodeUTxO(env.source);
  try {
    if (env.profile === "jab-legacy") {
      const plan = planJabLegacyPurchase(jabLegacySourceFromUtxo(source, witness, "mainnet"));
      listing.priceLovelace = plan.nominalPrice.toString();
      listing.seller = plan.datum.sellerAddress;
      if (plan.incidentalAssets.length) listing.marketOrder = jabLegacySourceManifest(source, env.raw, plan);
    } else {
      const order = parseVenueValue(jpgValueSourceFromUtxo(source, witness));
      listing.priceLovelace = order.price.toString();
      listing.seller = order.manifest.refundAddress;
      if (env.source.assets.length !== 1 || env.source.assets[0]!.quantity !== "1") listing.marketOrder = order.manifest;
    }
    delete listing.recoveryOnly;
  } catch {
    // The source retains its typed owner-recovery envelope. The private
    // decoder must still reject malformed data rather than accept this hint.
  }
}
function environment(profile: Profile, form: Form, buy = false) {
  vi.useFakeTimers({ toFake: ["Date"] }); vi.setSystemTime(new Date("2026-10-21T00:00:00Z"));
  const owner = buy ? seller : actor, ownerKey = paymentKeyHashHex(owner), address = jabAddressData(jabAddressFromBech32(owner));
  const nonstandard = form === "typed-negative", market = c(1n, [c(0n, [hexToBytes("33".repeat(28)), nonstandard ? -1n : 5n])]);
  const fields: Data.Data[] = profile === "jab-legacy" ? [address, nonstandard ? -1n : 100_000_000n, c(0n, [hexToBytes(unit.slice(0, 56)), hexToBytes(unit.slice(56))]), c(1n, [])] : [address, market, c(1n, []), nonstandard ? -1n : 100_000_000n, ...(profile === "jab-offer" ? [c(0n, [c(0n, [hexToBytes(unit.slice(0, 56)), hexToBytes(unit.slice(56))])])] : []), c(1n, [])];
  if (form === "malformed") fields[1] = 0n;
  if (form === "pointer") fields[0] = c(0n, [c(0n, [hexToBytes(ownerKey)]), c(0n, [c(1n, [1n, 2n, 3n])])]);
  const refundAddress = form === "pointer" ? Address.toBech32(new Address.Address({networkId:1,paymentCredential:KeyHash.fromHex(ownerKey),pointer:{slot:1,txIndex:2,certIndex:3}})) : owner;
  const normalized = Data.toCBORHex(c(0n, fields)), raw = "d8668200" + normalized.slice(4), datumHash = bytesToHex(blake2b(hexToBytes(raw), { dkLen: 32 }));
  const deployment = profile === "jab-legacy" ? legacyDeployment : recoveryDeployments.profiles.find(row => row.profile === profile)!;
  const sourceAddress = profile === "jab-legacy" ? `71${deployment.paymentHash}` : `31${deployment.paymentHash}${stake}`;
  const assets = form === "underfunded" ? [] : form === "token" ? [{ unit: token, quantity: "500" }] : [{ unit, quantity: "1" }, ...(["bundle", "typed-negative"].includes(form) ? [{ unit: token, quantity: "17" }] : [])];
  const source: PublicUTxO = { txHash: "cc".repeat(32), index: 0, address: Address.toBech32(Address.fromBytes(hexToBytes(sourceAddress))), lovelace: form === "underfunded" ? "1000000" : "2000000", assets, datumType: "hash", datum: raw, datumHash };
  const rows: PublicUTxO[] = [source, { txHash: "aa".repeat(32), index: 0, address: actor, lovelace: "1000000000", assets: [] }, { txHash: "bb".repeat(32), index: 0, address: actor, lovelace: "50000000", assets: [] }, { txHash: "dd".repeat(32), index: 0, address: actor, lovelace: "10000000000", assets: [{ unit: fundingUnit, quantity: "17" }], datumType: "inline", datum: "00" }];
  const recoveryOnly = form !== "standard";
  const common = { id: "job-proof", chain: "cardano" as const, venue: "jamonbread" as const, marketProfile: profile, marketAddress: source.address, marketOwnerKey: ownerKey, utxo: { txHash: source.txHash, index: source.index }, ...(recoveryOnly ? { recoveryOnly: true } : {}) };
  let intent: TxIntent;
  if (profile === "jab-offer") {
    const offer: Offer = { ...common, offeror: refundAddress, policyId: unit.slice(0, 56), assetName: unit.slice(56), kind: "asset", amountLovelace: source.lovelace };
    intent = { kind: "cancel-offer", chain: "cardano", venue: "jamonbread", description: "Recover complete JOB offer escrow", aggroService: false, payouts: [], notes: [], build: { action: "cancel-offer", offer } };
  } else {
    const picked = assets.find(asset => asset.quantity === "1") ?? assets[0]!;
    const listing: Listing = { ...common, seller: profile === "jab-legacy" && recoveryOnly ? addressFromPaymentStake(ownerKey, null, "mainnet") : refundAddress, priceLovelace: recoveryOnly ? "0" : "100000000", name: "JOB source", image: "", asset: { policyId: picked.unit.slice(0, 56), assetName: picked.unit.slice(56), unit: picked.unit, quantity: picked.quantity }, collectionPolicyId: picked.unit.slice(0, 56) };
    intent = { kind: buy ? "buy" : "unlist", chain: "cardano", venue: "jamonbread", description: buy ? "Buy exact deployed JOB legacy listing" : "Recover complete JOB source Value", aggroService: buy, payouts: buy ? [{ address: release.serviceAddress, lovelace: "5000000", label: "Aggro service fee" }] : [], notes: [], build: { action: buy ? "buy" : "unlist", listings: [listing] } };
  }
  const slot = Time.unixTimeToSlot(BigInt(Date.now()), mainnet.slotConfig), wallet = { changeAddress: form === "pointer" ? refundAddress : actor, addresses: form === "pointer" ? [actor, refundAddress] : [actor] };
  const quote: FeeQuote = { id: "private-job-quote", programId: "browser-program", network: "mainnet", releaseId: release.id, changeAddress: actor, action: "buy", assetCount: 1, confirmedCount: 0, tier: 0, serviceLovelace: "5000000", identityVerified: false, feeAuthorizationKeyHash: authority, expiresAt: new Date(Date.now() + 300_000).toISOString(), expiresAtSlot: (slot + 300n).toString() };
  const fixture = (intent: TxIntent, built?: { cbor: string; hash: string }) => ({ release, request: { cbor: built?.cbor ?? "", bodyHash: built?.hash ?? "", intent, wallet }, rows, protocol, tip: Number(slot), loyalty: buy, seeds: [Buffer.from(seed, "hex").toString("base64")] });
  const env = { profile, form, buy, source, rows, raw, owner: refundAddress, wallet, intent, quote, fixture, deployment };
  refreshSourceReview(env);
  return env;
}
async function build(env: ReturnType<typeof environment>) {
  const prepared = marker<TxIntent>(await harness.run(env.fixture(env.intent), "TestBrowserForeignPreparedFixture"), "PREPARED_INTENT:"), intent = env.buy ? applyFeeQuote(prepared, env.quote) : prepared;
  const evaluated: string[] = [];
  const api = { protocol: async () => protocol, chainContext: async () => ({ network: "mainnet", slot: Time.unixTimeToSlot(BigInt(Date.now()), mainnet.slotConfig).toString(), blockSlot: Time.unixTimeToSlot(BigInt(Date.now()), mainnet.slotConfig).toString(), unixTimeMs: Date.now().toString() }), script: async () => ({ cbor: env.deployment.cbor, language: env.profile === "jab-legacy" ? "PlutusV1" as const : "PlutusV2" as const }), datum: async () => ({ cbor: env.raw }), utxos: async (input: { body: { address?: string; addresses?: string[]; unit?: string; refs?: Array<{ txHash: string; index: number }> } }) => env.rows.filter(row => input.body.addresses ? input.body.addresses.includes(row.address) : input.body.address ? row.address === input.body.address : input.body.unit ? row.assets.some(asset => asset.unit === input.body.unit) : input.body.refs?.some(ref => ref.txHash === row.txHash && ref.index === row.index)), evaluate: async (input: { body: { cbor: string } }) => { evaluated.push(input.body.cbor); return marker<Array<{ tag: "spend"; index: number; memory: string; cpu: string }>>(await harness.run({ cbor: input.body.cbor, rows: env.rows, protocol }, "TestBrowserScriptEvaluationFixture"), "SCRIPT_EVALUATION:"); } };
  const built = await buildUnsignedTx({ intent, wallet: env.wallet, network: "mainnet", client: makePublicChainClient(api as unknown as PublicAPI, "mainnet") }), tx = decodeDatumTransaction(built.cbor);
  expect(evaluated.at(-1)).toBe(built.cbor); expect(datumWitnessPreimages(built.cbor)).toEqual([env.raw]);
  const inlineFunding = tx.body.inputs.some(input => TransactionHash.toHex(input.transactionId) === "dd".repeat(32));
  if (env.profile === "jab-legacy") {
    // V1 contexts cannot contain inline wallet inputs.
    expect(inlineFunding).toBe(false);
    expect(tx.body.collateralInputs?.some(input => TransactionHash.toHex(input.transactionId) === "dd".repeat(32))).toBe(false);
  } else {
    for (const input of [...tx.body.inputs, ...(tx.body.collateralInputs ?? [])]) {
      const row = env.rows.find(row => row.txHash === TransactionHash.toHex(input.transactionId) && BigInt(row.index) === input.index)!;
      if (row.txHash !== env.source.txHash) expect(paymentKeyHashHex(row.address)).toBe(actorKey);
    }
    if (inlineFunding) {
      const change = tx.body.outputs.filter(output => Assets.getByUnit(output.assets, fundingUnit) > 0n);
      expect(change).toHaveLength(1);
      expect(Address.toBech32(change[0]!.address)).toBe(env.wallet.changeAddress);
      expect(Assets.getByUnit(change[0]!.assets, fundingUnit)).toBe(17n);
      expect(change[0]!.datumOption).toBeUndefined();
    }
  }
  if (!env.buy) {
    const outputs = tx.body.outputs.filter(output => Address.toBech32(output.address) === env.owner && env.source.assets.every(asset => Assets.getByUnit(output.assets, asset.unit) === BigInt(asset.quantity)));
    expect(outputs.some(output => Assets.lovelaceOf(output.assets) >= BigInt(env.source.lovelace))).toBe(true);
    expect(tx.body.mint).toBeUndefined();
    expect(await harness.run(env.fixture(prepared, built), "TestBrowserLegacyUnsignedValidationFixture")).toContain("LEGACY_UNSIGNED_VALIDATED:");
    expect(await harness.run(env.fixture(prepared, built), "TestBrowserProducedTransactionFixture")).toContain("PASS");
  } else if (env.profile === "jab-legacy") {
    const receipt = legacyFeeReceipt(authority, env.source), delivery = tx.body.outputs.filter(output => Assets.getByUnit(output.assets, receipt.unit) === 1n);
    expect(delivery).toHaveLength(1); expect(Assets.getByUnit(delivery[0]!.assets, unit)).toBe(1n);
    expect(tx.body.outputs.some(output => output.datumOption)).toBe(false);
    if (hasDB) expect(await harness.run(env.fixture(intent, built), "TestBrowserProducedTransactionFixture")).toContain("LEGACY_AUTHORIZATION:");
  } else {
    const delivery = tx.body.outputs.filter(output => Address.toBech32(output.address) === env.wallet.changeAddress && env.source.assets.every(asset => Assets.getByUnit(output.assets, asset.unit) === BigInt(asset.quantity)));
    expect(delivery).toHaveLength(1);
    expect(inlineFunding).toBe(false);
    expect(tx.body.mint).toBeUndefined();
    if (hasDB) expect(await harness.run(env.fixture(intent, built), "TestBrowserProducedTransactionFixture")).toContain("PASS");
  }
  return { env, prepared, built, tx };
}
describe("exact JOB browser bodies, Go integrity/execution and private wallet boundaries", () => {
  for (const form of ["bundle", "token", "typed-negative"] as const) it(`legacy full-value ${form} owner recovery`, async () => { await build(environment("jab-legacy", form)); }, 180_000);
  for (const form of ["bundle", "token", "typed-negative", "pointer"] as const) it(`V2 instant-buy full-value ${form} owner recovery`, async () => { await build(environment("jab-instant-buy", form)); }, 180_000);
  for (const form of ["underfunded", "bundle", "token", "typed-negative", "pointer"] as const) it(`V2 offer full-value ${form} owner recovery`, async () => { await build(environment("jab-offer", form)); }, 180_000);
  it.each([0x8000000000000000n, 0xffffffffffffffffn])("recovers JOB V2 source quantity %s without a signed mint conversion", async quantity => {
    for (const profile of ["jab-instant-buy", "jab-offer"] as const) {
      const env = environment(profile, "bundle"), native = env.source.assets.find(asset => asset.unit === token)!;
      native.quantity = quantity.toString();
      refreshSourceReview(env);
      const result = await build(env), refund = result.tx.body.outputs.find(output => Assets.getByUnit(output.assets, token) === quantity);
      expect(refund).toBeDefined();
      expect(Address.toBech32(refund!.address)).toBe(env.owner);
      expect(Assets.getByUnit(refund!.assets, unit)).toBe(1n);
      expect(result.tx.body.mint).toBeUndefined();
    }
  }, 180_000);
  it("legacy charged buy uses combined seller escrow and an untagged source-bound service receipt", async () => { await build(environment("jab-legacy", "standard", true)); }, 180_000);
  it.skipIf(!hasDB)("rejects changed JOB legacy receipt/NFT, seller, source and extra authority in the exact private body", async () => {
    const result = await build(environment("jab-legacy", "standard", true)), { tx, env } = result;
    const receipt = legacyFeeReceipt(authority, env.source), deliveryIndex = tx.body.outputs.findIndex(output => Assets.getByUnit(output.assets, receipt.unit) === 1n), delivery = tx.body.outputs[deliveryIndex]!;
    const sellerIndex = tx.body.outputs.findIndex(output => Address.toBech32(output.address) === seller), sellerOutput = tx.body.outputs[sellerIndex]!;
    const parameters = { ...protocol, keyDeposit: 0n, poolDeposit: 0n, drepDeposit: 0n, govActionDeposit: 0n, maxTxExMem: BigInt(protocol.maxTxExMem), maxTxExSteps: BigInt(protocol.maxTxExSteps), coinsPerUtxoByte: BigInt(protocol.coinsPerUtxoByte) } satisfies ProtocolParameters;
    const bodies = [
      new TransactionBody.TransactionBody({ ...tx.body, outputs: tx.body.outputs.map((output, index) => index === deliveryIndex ? new TxOut.TransactionOutput({ ...delivery, address: Address.fromBech32(seller) }) : output) }),
      new TransactionBody.TransactionBody({ ...tx.body, outputs: tx.body.outputs.map((output, index) => index === sellerIndex ? new TxOut.TransactionOutput({ ...sellerOutput, address: Address.fromBech32(addressFromPaymentStake("44".repeat(28), "66".repeat(28), "mainnet")) }) : output) }),
      new TransactionBody.TransactionBody({ ...tx.body, mint: undefined }),
      new TransactionBody.TransactionBody({ ...tx.body, requiredSigners: [...tx.body.requiredSigners!, KeyHash.fromHex(authority)] }),
    ];
    for (const body of bodies) {
      const changed = withDatumWitnesses(new Transaction.Transaction({ ...tx, body }), [authenticateDatum(env.raw, env.source.datumHash!)], parameters);
      await expect(harness.run(env.fixture(result.prepared, { cbor: serializeDatumTransaction(changed), hash: TransactionHash.toHex(TransactionBody.toHash(changed.body)) }), "TestBrowserProducedTransactionFixture")).rejects.toThrow(/actual browser-built transaction rejected by Go:/);
    }
    const fixture = env.fixture(result.prepared, result.built);
    await expect(harness.run({ ...fixture, rows: fixture.rows.map(row => row.txHash === env.source.txHash ? { ...row, lovelace: (BigInt(row.lovelace) + 1n).toString() } : row) }, "TestBrowserProducedTransactionFixture")).rejects.toThrow(/actual browser-built transaction rejected by Go:/);
  }, 180_000);
  it.each(["jab-instant-buy", "jab-offer"] as const)("keeps %s inline wallet funding within the actual payment-key boundary", async profile => {
    // Commercial-invalid but fully typed sources retain independent owner
    // recovery and cannot be promoted into buys or offer fills.
    const env = environment(profile, "typed-negative"), b = env.intent.build;
    if (!b) throw new Error("Missing recovery action.");
    const trading: TxIntent = b.action === "unlist" ? {...env.intent, kind: "buy", aggroService: true, build: {...b, action: "buy"}} : b.action === "cancel-offer" ? {...env.intent, kind: "accept-offer", build: {...b, action: "accept-offer", assetUnit: unit}} : (() => { throw new Error("Wrong recovery fixture."); })();
    await expect(harness.run(env.fixture(trading), "TestBrowserForeignPreparedFixture")).rejects.toThrow(/recover/i);
    const result = await build(env);
    expect(result.tx.body.inputs.some(input => TransactionHash.toHex(input.transactionId) === "dd".repeat(32))).toBe(true);
    const fixture = result.env.fixture(result.prepared, result.built);
    const foreignWallet = addressFromPaymentStake("88".repeat(28), "22".repeat(28), "mainnet");
    await expect(harness.run({ ...fixture, rows: fixture.rows.map(row => row.txHash === "dd".repeat(32) ? { ...row, address: foreignWallet } : row) }, "TestBrowserProducedTransactionFixture")).rejects.toThrow(/another wallet|wallet-controlled|wallet.*input|owner/i);
  }, 180_000);
  it("preserves qualified JOB V2 bundle owner recovery with inline key funding and complete refunds", async () => {
    const env = environment("jab-instant-buy", "bundle"), result = await build(env), b = result.prepared.build;
    if (b?.action !== "unlist" || !b.listings[0]?.marketOrder) throw new Error("Complete owner review missing.");
    expect(b.listings[0].recoveryOnly).toBeUndefined();
    expect(b.listings[0].marketOrder.source.value.assets).toHaveLength(2);
    expect(result.prepared.aggroService).toBe(false);
    expect(result.tx.body.inputs.some(input => TransactionHash.toHex(input.transactionId) === "dd".repeat(32))).toBe(true);
    expect(result.tx.body.collateralInputs?.some(input => TransactionHash.toHex(input.transactionId) === "dd".repeat(32))).toBe(false);
    expect(transactionRedeemers(result.tx)).toHaveLength(1);
    expect(Data.equals(transactionRedeemers(result.tx)[0]!.data, c(1n, []))).toBe(true);
    const fixture = env.fixture(result.prepared, result.built);
    const fundingChanges: Partial<PublicUTxO>[] = [
      {address: addressFromPaymentStake("88".repeat(28), "22".repeat(28), "mainnet")},
      {address: Address.toBech32(new Address.Address({...Address.fromBech32(actor), networkId: 0}))},
      {referenceScript: {cbor: env.deployment.cbor, language: "PlutusV2"}},
      {datumHash: "00".repeat(32)},
      {datumType: "hash", datumHash: bytesToHex(blake2b(hexToBytes("00"), {dkLen: 32}))},
      {datum: "ff"},
    ];
    for (const change of fundingChanges) await expect(harness.run({...fixture, rows: fixture.rows.map(row => row.txHash === "dd".repeat(32) ? {...row, ...change} : row)}, "TestBrowserProducedTransactionFixture")).rejects.toThrow();
    await expect(harness.run({...fixture, rows: fixture.rows.map(row => row.txHash === env.source.txHash ? {...row, assets: row.assets.filter(asset => asset.unit !== token)} : row)}, "TestBrowserProducedTransactionFixture")).rejects.toThrow(/source|manifest|complete|asset/i);
    const refundIndex = result.tx.body.outputs.findIndex(output => Assets.getByUnit(output.assets, token) === 17n), refund = result.tx.body.outputs[refundIndex]!;
    const body = new TransactionBody.TransactionBody({...result.tx.body, outputs: result.tx.body.outputs.map((output, index) => index === refundIndex ? new TxOut.TransactionOutput({...refund, address: Address.fromBech32(seller)}) : output)});
    const parameters = {...protocol, keyDeposit: 0n, poolDeposit: 0n, drepDeposit: 0n, govActionDeposit: 0n, maxTxExMem: BigInt(protocol.maxTxExMem), maxTxExSteps: BigInt(protocol.maxTxExSteps), coinsPerUtxoByte: BigInt(protocol.coinsPerUtxoByte)} satisfies ProtocolParameters;
    const changed = withDatumWitnesses(new Transaction.Transaction({...result.tx, body}), [authenticateDatum(env.raw, env.source.datumHash!)], parameters);
    await expect(harness.run(env.fixture(result.prepared, {cbor: serializeDatumTransaction(changed), hash: TransactionHash.toHex(TransactionBody.toHash(body))}), "TestBrowserProducedTransactionFixture")).rejects.toThrow(/settlement|recipient|output|refund/i);
  }, 180_000);
  it("keeps complete JOB buys on ordinary wallet funding", async () => {
    const env = environment("jab-instant-buy", "bundle", true);
    env.intent.payouts = env.intent.payouts.map(p => ({...p, side: "debit"}));
    // First prove the exact actor/source/quote baseline reaches a balanced,
    // evaluated buy before removing its ordinary funding.
    await build(env);
    const collateral = env.rows.find(row => row.txHash === "aa".repeat(32))!;
    collateral.lovelace = "5000000";
    env.rows.splice(env.rows.findIndex(row => row.txHash === "bb".repeat(32)), 1);
    // Inline key funding has ample ADA but is allowed only for the C1 owner exit.
    await expect(build(env)).rejects.toThrow(/insufficient|not enough|fund|balance|utxo|coin selection/i);
  }, 180_000);
  it("preserves complete-Value ordinary funding and rejects missing or changed source review", async () => {
    for (const profile of ["jab-legacy", "jab-instant-buy"] as const) {
      const env = environment(profile, "bundle"), b = env.intent.build;
      if (b?.action !== "unlist" || !b.listings[0]?.marketOrder) throw new Error("Complete source review missing.");
      expect(b.listings[0].recoveryOnly).toBeUndefined();
      const advertised = b.listings[0].marketOrder;
      const missing = structuredClone(env.intent);
      if (missing.build?.action !== "unlist") throw new Error("Missing recovery action.");
      delete missing.build.listings[0]!.marketOrder;
      await expect(harness.run(env.fixture(missing), "TestBrowserForeignPreparedFixture")).rejects.toThrow(/manifest|complete source/i);
      const changed = structuredClone(env.intent);
      if (changed.build?.action !== "unlist") throw new Error("Missing recovery action.");
      changed.build.listings[0]!.marketOrder!.source.value.assets![0]!.quantity = "2";
      await expect(harness.run(env.fixture(changed), "TestBrowserForeignPreparedFixture")).rejects.toThrow(/source|manifest/i);
      expect(advertised.source.value.assets).toHaveLength(2);
    }
    const env = environment("jab-instant-buy", "bundle");
    env.rows.splice(env.rows.findIndex(row => row.txHash === "dd".repeat(32)), 1);
    const result = await build(env);
    expect(result.tx.body.inputs.some(input => TransactionHash.toHex(input.transactionId) === "dd".repeat(32))).toBe(false);
  }, 180_000);
  it.each(["jab-instant-buy", "jab-offer"] as const)("rejects malformed %s nested fields before wallet construction", async profile => { const env = environment(profile, "malformed"); await expect(harness.run(env.fixture(env.intent), "TestBrowserForeignPreparedFixture")).rejects.toThrow(); }, 180_000);
});
