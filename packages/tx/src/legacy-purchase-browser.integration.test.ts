// @vitest-environment node
import { Address, Assets, CBOR, Data, DatumHash, KeyHash, NativeScripts, PrivateKey, ScriptHash, Time, Transaction, TransactionBody, TransactionHash, TxOut, mainnet } from "@evolution-sdk/evolution";
import type { ProtocolParameters } from "@evolution-sdk/evolution/sdk/provider/Provider";
import type { ContractRelease, PublicUTxO } from "@aggro/api";
import type { Listing, Offer, TxIntent } from "@aggro/types";
import { afterAll, beforeAll, describe, expect, it, vi } from "vitest";

// Candidate approval never changes the production catalog or public API.
vi.mock("../../../backend/registry/market-profiles.json", async original => {
  const { default: catalog } = await original<{ default: typeof import("../../../backend/registry/market-profiles.json") }>();
  return { default: { ...catalog, profiles: catalog.profiles.map(profile => ["genesis-v1", "genesis-v2", "genesis-v4", "flipr-v1", "flipr-v2"].includes(profile.id) ? { ...profile, actions: { ...profile.actions, buy: true, unlist: true } } : profile) } };
});
import deployments from "../test-fixtures/legacy-deployments.json";
import historical from "../test-fixtures/legacy-mainnet-witnesses.json";
import genesisDeployments from "../test-fixtures/genesis-remaining-deployments.json";
import genesisHistorical from "../test-fixtures/genesis-remaining-mainnet.json";
import fliprHistorical from "../test-fixtures/flipr-mainnet-witnesses.json";
import protocol from "../test-fixtures/mainnet-protocol-2026-10-14.json";
import { createForeignGoHarness } from "../test-fixtures/foreign-browser-harness.ts";
import { approvedReleases } from "./approved-release.ts";
import { buildUnsignedTx } from "./build-tx.ts";
import { compileRelease } from "./release-cli.ts";
import { applyFeeQuote, type FeeQuote, type HolderEvidence } from "./fees.ts";
import { authenticateDatum, datumWitnessPreimages, serializeDatumTransaction, withDatumWitnesses } from "./datum-witness.ts";
import { classifyJpgOrder, parseJpgDatum } from "./jpg-market.ts";
import { decodeLegacyMarketDatum, legacyMarketAskPrice, type LegacyMarketProfile } from "./legacy-market.ts";
import { legacyNamedManifest } from "./legacy-named-value.ts";
import { legacyFeeReceipt } from "./legacy-fee-authorization.ts";
import { decodeUTxO, makePublicChainClient, type PublicAPI } from "./public-provider.ts";
import { addressFromPaymentStake, paymentKeyHashHex } from "./scripts.ts";
import { databaseBackedIntegrationEnabled } from "./integration-prerequisites.ts";
import { serviceTag } from "./plutus-data.ts";
import { FLIPR_FEE_KEY } from "./flipr-purchase.ts";
import { blake2b } from "@noble/hashes/blake2.js";
import { bytesToHex, hexToBytes } from "./hex.ts";

const hasDB = databaseBackedIntegrationEnabled(), seed = "11".repeat(32), holderSeed = "39".repeat(32);
const authorizationKey = KeyHash.toHex(KeyHash.fromPrivateKey(PrivateKey.fromHex("79".repeat(32))));
const buyer = addressFromPaymentStake(KeyHash.toHex(KeyHash.fromPrivateKey(PrivateKey.fromHex(seed))), "22".repeat(28), "mainnet");
const holder = addressFromPaymentStake(KeyHash.toHex(KeyHash.fromPrivateKey(PrivateKey.fromHex(holderSeed))), "44".repeat(28), "mainnet");
const c = (index: number, fields: Data.Data[]) => new Data.Constr({ index: BigInt(index), fields });
let release: ContractRelease, harness: ReturnType<typeof createForeignGoHarness>;
const previous = approvedReleases.mainnet;
beforeAll(() => {
  release = compileRelease("mainnet", "01".repeat(32) + "#0", "private-legacy-authorized-buy", authorizationKey);
  approvedReleases.mainnet = release;
  harness = createForeignGoHarness({ "genesis-v1": ["buy", "unlist"], "genesis-v2": ["buy", "unlist"], "genesis-v4": ["buy", "unlist"], "flipr-v1": ["buy"], "flipr-v2": ["buy"] });
}, 60_000);
afterAll(() => { harness?.cleanup(); approvedReleases.mainnet = previous; vi.useRealTimers(); });
function marker<T>(output: string, prefix: string): T {
  const row = output.split("\n").find(row => row.startsWith(prefix)); if (!row) throw new Error(output);
  return JSON.parse(row.slice(prefix.length)) as T;
}
function environment(profile: LegacyMarketProfile, fill = false, categories = 0, smallSplit = false, incidental = false) {
  vi.useFakeTimers({ toFake: ["Date"] }); vi.setSystemTime(new Date("2026-10-21T00:00:00Z"));
  const observed = fliprHistorical.transactions[0]!;
  const record = profile === "flipr-v1" ? { ...observed, datumCbor: observed.datumCBOR } : [...historical.witnesses, ...genesisHistorical.transactions].find(row => row.profile === profile)!;
  let raw = record.datumCbor;
  const source: PublicUTxO = { ...record.source, assets: record.source.assets.map(asset => ({ ...asset })), datumType: "hash", datum: raw, datumHash: record.datumHash };
  const owner = decodeLegacyMarketDatum(raw, profile)!.owner;
  if (profile === "flipr-v2") {
    // Explicit synthetic ADA purchase with the exact V2 field-eight recipient.
    const original = Data.fromCBORHex(raw) as Data.Constr, fields = [...original.fields];
    fields[1] = smallSplit ? 2_000_000n : 100_000_001n;
    fields[5] = smallSplit ? 1n : 100n; fields[8] = hexToBytes("55".repeat(28)); fields[9] = 5n;
    raw = Data.toCBORHex(c(0, fields)); source.datum = raw; source.datumHash = bytesToHex(blake2b(hexToBytes(raw), { dkLen: 32 }));
  }
  if (profile === "jpg-legacy-offers" && !fill) {
    // Original payout addresses and owner; explicitly synthetic ADA ask form.
    const datum = Data.fromCBORHex(raw) as Data.Constr, payouts = datum.fields[1] as Data.Constr[];
    const last = payouts.at(-1)!;
    const ada = new Map<Data.Data, Data.Data>([[new Uint8Array(), c(0, [0n, new Map<Data.Data, Data.Data>([[new Uint8Array(), 93_000_000n]])])]]);
    raw = Data.toCBORHex(c(0, [datum.fields[0]!, [...payouts.slice(0, -1), c(0, [last.fields[0]!, ada])]]));
    source.datum = raw; source.datumHash = bytesToHex(blake2b(hexToBytes(raw), { dkLen: 32 })); source.lovelace = "2000000"; source.assets = [{ unit: "ab".repeat(28) + "41", quantity: "1" }];
  }
  if(incidental) source.assets.push({unit:"00".repeat(28),quantity:"18446744073709551615"},{unit:"00".repeat(28)+"41",quantity:"17"});
  const common = { id: "legacy-purchase", chain: "cardano" as const, venue: profile.startsWith("flipr-") ? "flipr" as const : profile.startsWith("genesis-") ? "genesishouse" as const : "jpg-v2" as const, marketProfile: profile, marketAddress: source.address, marketOwnerKey: owner, utxo: { txHash: source.txHash, index: source.index } };
  const rows: PublicUTxO[] = [source, { txHash: "aa".repeat(32), index: 0, address: buyer, lovelace: "1000000000", assets: [] }, { txHash: "bb".repeat(32), index: 0, address: buyer, lovelace: "50000000", assets: [] }, { txHash: "dd".repeat(32), index: 0, address: buyer, lovelace: "10000000000", assets: [], datumType: "hash", datumHash: "ff".repeat(32) }];
  let intent: TxIntent;
  if (fill) {
    const datum = parseJpgDatum(Data.fromCBORHex(raw), "jpg-v2-swap", "mainnet")!, order = classifyJpgOrder(datum, Assets.fromLovelace(BigInt(source.lovelace)));
    if (!order || order.kind !== "offer") throw new Error("Expected original offer");
    const offeror = datum.payouts.find(p => paymentKeyHashHex(p.address) === owner)!.address;
    const unit = order.target.policyId + (order.target.kind === "asset" ? order.target.assetName : "41");
    rows.push({ txHash: "ee".repeat(32), index: 0, address: holder, lovelace: "5000000", assets: [{ unit, quantity: "1" }] });
    const offer: Offer = { ...common, offeror, policyId: order.target.policyId, kind: order.target.kind, ...(order.target.kind === "asset" ? { assetName: order.target.assetName } : {}), amountLovelace: order.amount.toString() };
    intent = { kind: "accept-offer", chain: "cardano", venue: common.venue, aggroService: false, description: "Fill existing legacy offer", notes: [], payouts: [], build: { action: "accept-offer", offer, assetUnit: unit } };
  } else {
    const asset = source.assets[0]!, price = legacyMarketAskPrice(Data.fromCBORHex(raw), profile, source.assets)!;
    const seller = profile === "jpg-legacy-offers" ? parseJpgDatum(Data.fromCBORHex(raw), "jpg-v2-swap", "mainnet")!.payouts.find(p => paymentKeyHashHex(p.address) === owner)!.address : addressFromPaymentStake(owner, null, "mainnet");
    const listing: Listing = { ...common, ...(incidental ? {marketOrder:legacyNamedManifest(decodeUTxO(source),raw,decodeLegacyMarketDatum(raw,profile)!)}:{}), seller, priceLovelace: price.toString(), name: "Legacy NFT", image: "", asset: { policyId: asset.unit.slice(0, 56), assetName: asset.unit.slice(56), unit: asset.unit, quantity: "1" }, collectionPolicyId: asset.unit.slice(0, 56) };
    intent = { kind: "buy", chain: "cardano", venue: common.venue, aggroService: true, description: "Buy legacy NFT", notes: [], payouts: [{ address: release.serviceAddress, label: "Aggro service fee", lovelace: "5000000", side: "debit" }], build: { action: "buy", listings: [listing] } };
  }
  const configured = Array.from({ length: categories }, (_, index) => {
    const cutoff = 144121491 - index, nativeScript = CBOR.toCBORHex([5n, BigInt(cutoff)]);
    return { id: `synthetic-legacy-${index}`, policyId: ScriptHash.toHex(ScriptHash.fromScript(NativeScripts.fromCBORHex(nativeScript))), title: "Synthetic legacy holder", nativeScript, mintCutoffSlot: cutoff, singleDiscountLovelace: "1000000", batchDiscountLovelace: "5000000" };
  });
  const evidence: HolderEvidence[] = configured.map((category, index) => ({ categoryId: category.id, policyId: category.policyId, unit: category.policyId + "01", outRef: { txHash: (index ? "f1" : "f2").repeat(32), index: 0 }, holderAddress: holder, holderPaymentKey: paymentKeyHashHex(holder) }));
  rows.push(...evidence.map(item => ({ ...item.outRef, address: holder, lovelace: "3000000", assets: [{ unit: item.unit, quantity: "1" }, { unit: "66".repeat(28) + "02", quantity: "7" }] })));
  const slot = Time.unixTimeToSlot(BigInt(Date.now()), mainnet.slotConfig), wallet = { changeAddress: buyer, addresses: [buyer, holder] };
  const quote: FeeQuote = { id: "private-display-quote", programId: "browser-program", network: "mainnet", releaseId: release.id, changeAddress: buyer, action: "buy", assetCount: 1, confirmedCount: categories ? 300 : 0, tier: categories ? 3 : 0, serviceLovelace: categories ? (2_000_000n - BigInt(categories) * 1_000_000n).toString() : "5000000", ...(categories ? { baseServiceLovelace: "2000000", holderDiscountLovelace: (BigInt(categories) * 1_000_000n).toString(), holderCategories: configured.map(row => row.id), holderEvidence: evidence, benefitsConfigVersion: "private-display", identityVerified: true } : { identityVerified: false }), feeAuthorizationKeyHash: authorizationKey, expiresAt: new Date(Date.now() + 300000).toISOString(), expiresAtSlot: (slot + 300n).toString() };
  const fixture = (intent: TxIntent, built?: { cbor: string; hash: string }) => ({ release, request: { cbor: built?.cbor ?? "", bodyHash: built?.hash ?? "", intent, wallet }, rows, protocol, tip: Number(slot), loyalty: !fill, ...(categories ? { holderPublication: { categories: configured, evidence } } : {}), seeds: [seed, ...(fill || categories ? [holderSeed] : [])].map(seed => Buffer.from(seed, "hex").toString("base64")) });
  return { profile, source, raw, rows, intent, wallet, quote, evidence, fill, incidental, fixture };
}
type Environment = ReturnType<typeof environment>;
async function build(env: Environment) {
  const prepared = marker<TxIntent>(await harness.run(env.fixture(env.intent), "TestBrowserForeignPreparedFixture"), "PREPARED_INTENT:");
  const intent = env.fill ? prepared : applyFeeQuote(prepared, env.quote), evaluated: string[] = [];
  const api = { protocol: async () => protocol, chainContext: async () => ({ network: "mainnet", slot: Time.unixTimeToSlot(BigInt(Date.now()), mainnet.slotConfig).toString(), blockSlot: Time.unixTimeToSlot(BigInt(Date.now()), mainnet.slotConfig).toString(), unixTimeMs: Date.now().toString() }), script: async () => ({ cbor: [...deployments.profiles, ...genesisDeployments.profiles].find(row => row.id === env.profile)!.cbor, language: "PlutusV1" as const }), datum: async () => ({ cbor: env.raw }), utxos: async (input: { body: { address?: string; addresses?: string[]; unit?: string; refs?: Array<{ txHash: string; index: number }> } }) => env.rows.filter(row => input.body.addresses ? input.body.addresses.includes(row.address) : input.body.address ? row.address === input.body.address : input.body.unit ? row.assets.some(asset => asset.unit === input.body.unit) : input.body.refs?.some(ref => ref.txHash === row.txHash && ref.index === row.index)), evaluate: async (input: { body: { cbor: string } }) => { evaluated.push(input.body.cbor); return marker<Array<{ tag: "spend"; index: number; memory: string; cpu: string }>>(await harness.run({ cbor: input.body.cbor, rows: env.rows, protocol }, "TestBrowserScriptEvaluationFixture"), "SCRIPT_EVALUATION:"); } };
  const built = await buildUnsignedTx({ intent, wallet: env.wallet, network: "mainnet", client: makePublicChainClient(api as unknown as PublicAPI, "mainnet") }), tx = Transaction.fromCBORHex(built.cbor);
  expect(evaluated.at(-1)).toBe(built.cbor); expect(datumWitnessPreimages(built.cbor)).toEqual([env.raw]);
  expect(tx.body.requiredSigners?.map(key => KeyHash.toHex(key))).toEqual([paymentKeyHashHex(env.fill ? holder : buyer)]);
  expect(tx.body.referenceInputs?.length ?? 0).toBe(0);
  expect([...tx.body.outputs, ...(tx.body.collateralReturn ? [tx.body.collateralReturn] : [])].some(row => row.datumOption?._tag === "InlineDatum")).toBe(false);
  expect(tx.body.inputs.some(row => TransactionHash.toHex(row.transactionId) === "dd".repeat(32))).toBe(false);
  expect(tx.body.collateralInputs?.some(row => TransactionHash.toHex(row.transactionId) === "dd".repeat(32))).toBe(false);
  if (!env.fill) {
    const receipt = legacyFeeReceipt(authorizationKey, env.source), delivery = tx.body.outputs.filter(row => Assets.getByUnit(row.assets, receipt.unit) === 1n);
    expect(delivery).toHaveLength(1); expect(Address.toBech32(delivery[0]!.address)).toBe(buyer);
    expect(Assets.getByUnit(delivery[0]!.assets, env.source.assets[0]!.unit)).toBe(1n);
    const service = tx.body.outputs.filter(row => row.datumOption?._tag === "DatumHash" && DatumHash.toHex(Data.toDatumHash(serviceTag())) === DatumHash.toHex(row.datumOption));
    expect(service).toHaveLength(env.quote.serviceLovelace === "0" ? 0 : 1);
    for (const proof of env.evidence) {
      expect(tx.body.inputs.some(row => TransactionHash.toHex(row.transactionId) === proof.outRef.txHash)).toBe(true);
      expect(tx.body.outputs.filter(row => Address.toBech32(row.address) === buyer && Assets.getByUnit(row.assets, proof.unit) === 1n && !row.datumOption)).toHaveLength(1);
    }
  }
  if (hasDB || env.fill) {
    const out = await harness.run(env.fixture(intent, built), "TestBrowserProducedTransactionFixture");
    expect(out).toContain("PASS"); if (!env.fill) expect(out).toContain("LEGACY_AUTHORIZATION:");
  }
  return { env, prepared, built, tx };
}
describe("legacy one-body-signer purchases and existing offer fills", () => {
  it.skipIf(!hasDB).each(["jpg-legacy-buysell","genesis-v1","genesis-v2","genesis-v3","genesis-v4","flipr-v1","flipr-v2"] as const)("buys %s named NFT and returns incidental Word64 and fungible source units intact",async profile=>{
    const result=await build(environment(profile,false,0,false,true));const listing=result.prepared.build!.action==="buy" ? result.prepared.build.listings[0]! : null;
    expect(listing?.marketOrder?.offered).toEqual([{...result.env.source.assets[0]!}]);
    for (const asset of result.env.source.assets.slice(1)) {
      const rows=result.tx.body.outputs.filter(o=>Assets.getByUnit(o.assets,asset.unit)>0n);
      expect(rows).toHaveLength(1);expect(paymentKeyHashHex(Address.toBech32(rows[0]!.address))).toBe(listing!.marketOwnerKey);expect(Assets.getByUnit(rows[0]!.assets,asset.unit)).toBe(BigInt(asset.quantity));
    }
    const index=result.tx.body.outputs.findIndex(o=>Assets.getByUnit(o.assets,"00".repeat(28))>0n),output=result.tx.body.outputs[index]!;
    const body=new TransactionBody.TransactionBody({...result.tx.body,outputs:result.tx.body.outputs.map((o,i)=>i===index?new TxOut.TransactionOutput({...output,address:Address.fromBech32(buyer)}):o)});
    const changed=new Transaction.Transaction({...result.tx,body});
    const parameters={...protocol,keyDeposit:0n,poolDeposit:0n,drepDeposit:0n,govActionDeposit:0n,maxTxExMem:BigInt(protocol.maxTxExMem),maxTxExSteps:BigInt(protocol.maxTxExSteps),coinsPerUtxoByte:BigInt(protocol.coinsPerUtxoByte)} satisfies ProtocolParameters;
    const final=withDatumWitnesses(changed,[authenticateDatum(result.env.raw,result.env.source.datumHash!)],parameters);
    await expect(harness.run(result.env.fixture(result.prepared,{cbor:serializeDatumTransaction(final),hash:TransactionHash.toHex(TransactionBody.toHash(body))}),"TestBrowserProducedTransactionFixture")).rejects.toThrow();
  },180_000);

  for (const profile of ["jpg-legacy-buysell", "genesis-v1", "genesis-v2", "genesis-v3", "genesis-v4", "jpg-legacy-offers", "flipr-v1", "flipr-v2"] as const) it(`${profile} balances, executes the pinned V1 program and privately authorizes the exact body`, async () => { await build(environment(profile)); }, 180_000);
  for (const categories of [1, 2]) it.skipIf(!hasDB)(`consumes HD proof inputs and retains ${categories} holder categories with private authorization`, async () => { await build(environment("jpg-legacy-buysell", false, categories)); }, 180_000);
  it("fills the original existing legacy JPG offer without fee authority or mint", async () => { const result = await build(environment("jpg-legacy-offers", true)); expect(result.tx.body.mint).toBeUndefined(); }, 180_000);
  it.skipIf(!hasDB).each(["jpg-legacy-buysell", "genesis-v1", "genesis-v2", "genesis-v4", "flipr-v1", "flipr-v2"] as const)("rejects altered %s NFT/receipt delivery, additional authority and missing mint at the private boundary", async profile => {
    const result = await build(environment(profile));
    const parameters = { ...protocol, keyDeposit: 0n, poolDeposit: 0n, drepDeposit: 0n, govActionDeposit: 0n, maxTxExMem: BigInt(protocol.maxTxExMem), maxTxExSteps: BigInt(protocol.maxTxExSteps), coinsPerUtxoByte: BigInt(protocol.coinsPerUtxoByte) } satisfies ProtocolParameters;
    const receipt = legacyFeeReceipt(authorizationKey, result.env.source), index = result.tx.body.outputs.findIndex(row => Assets.getByUnit(row.assets, receipt.unit) === 1n), output = result.tx.body.outputs[index]!;
    const mutations = [new TransactionBody.TransactionBody({ ...result.tx.body, outputs: result.tx.body.outputs.map((row, i) => i === index ? new TxOut.TransactionOutput({ ...output, address: Address.fromBech32(holder) }) : row) }), new TransactionBody.TransactionBody({ ...result.tx.body, requiredSigners: [...result.tx.body.requiredSigners!, KeyHash.fromHex(authorizationKey)] }), new TransactionBody.TransactionBody({ ...result.tx.body, mint: undefined })];
    for (const body of mutations) {
      const tx = withDatumWitnesses(new Transaction.Transaction({ ...result.tx, body }), [authenticateDatum(result.env.raw, result.env.source.datumHash!)], parameters);
      await expect(harness.run(result.env.fixture(result.prepared, { cbor: serializeDatumTransaction(tx), hash: TransactionHash.toHex(TransactionBody.toHash(body)) }), "TestBrowserProducedTransactionFixture")).rejects.toThrow();
    }
  }, 180_000);
  it.skipIf(!hasDB)("normalizes distinct sub-minimum Flipr V2 fees before review and rejects recipient/refund/source changes", async () => {
    const result = await build(environment("flipr-v2", false, 0, true));
    const buildIntent = result.prepared.build;
    if (buildIntent?.action !== "buy") throw new Error("Expected prepared purchase.");
    const listing = buildIntent.listings[0]!, terms = listing.marketTerms!;
    const fixed = terms.payouts.find(p => paymentKeyHashHex(p.address) === FLIPR_FEE_KEY)!;
    const extra = terms.payouts.find(p => paymentKeyHashHex(p.address) === "55".repeat(28))!;
    expect(BigInt(fixed.lovelace)).toBeGreaterThan(30_000n); expect(BigInt(extra.lovelace)).toBeGreaterThan(10_000n);
    expect(fixed.address).not.toBe(extra.address);
    expect(BigInt(terms.venueFeeLovelace)).toBe(BigInt(fixed.lovelace) + BigInt(extra.lovelace));
    expect(BigInt(listing.priceLovelace)).toBeGreaterThan(2_000_000n);
    expect(BigInt(listing.priceLovelace)).toBe(terms.payouts.reduce((n, p) => n + BigInt(p.lovelace), 0n));
    const parameters = { ...protocol, keyDeposit: 0n, poolDeposit: 0n, drepDeposit: 0n, govActionDeposit: 0n, maxTxExMem: BigInt(protocol.maxTxExMem), maxTxExSteps: BigInt(protocol.maxTxExSteps), coinsPerUtxoByte: BigInt(protocol.coinsPerUtxoByte) } satisfies ProtocolParameters;
    const extraIndex = result.tx.body.outputs.findIndex(o => Address.toBech32(o.address) === extra.address), fixedIndex = result.tx.body.outputs.findIndex(o => Address.toBech32(o.address) === fixed.address);
    const refundIndex = result.tx.body.outputs.findIndex(o => paymentKeyHashHex(Address.toBech32(o.address)) === listing.marketOwnerKey && Assets.lovelaceOf(o.assets) === 2_000_000n);
    expect(extraIndex).toBeGreaterThanOrEqual(0); expect(refundIndex).toBeGreaterThanOrEqual(0);
    const bodies = [
      new TransactionBody.TransactionBody({ ...result.tx.body, outputs: result.tx.body.outputs.map((o, i) => i === extraIndex ? new TxOut.TransactionOutput({ ...o, address: Address.fromBech32(fixed.address) }) : o) }),
      ...[fixedIndex, extraIndex, refundIndex].map(index => new TransactionBody.TransactionBody({ ...result.tx.body, fee: result.tx.body.fee + 1n, outputs: result.tx.body.outputs.map((o, i) => i === index ? new TxOut.TransactionOutput({ ...o, assets: Assets.merge(o.assets, Assets.fromLovelace(-1n)) }) : o) })),
    ];
    for (const body of bodies) {
      const tx = withDatumWitnesses(new Transaction.Transaction({ ...result.tx, body }), [authenticateDatum(result.env.raw, result.env.source.datumHash!)], parameters);
      await expect(harness.run(result.env.fixture(result.prepared, { cbor: serializeDatumTransaction(tx), hash: TransactionHash.toHex(TransactionBody.toHash(body)) }), "TestBrowserProducedTransactionFixture")).rejects.toThrow();
    }
    const fixture = result.env.fixture(result.prepared, result.built);
    await expect(harness.run({ ...fixture, rows: fixture.rows.map(row => row.txHash === result.env.source.txHash && row.index === result.env.source.index ? { ...row, assets: [{ unit: row.assets[0]!.unit, quantity: "2" }] } : row) }, "TestBrowserProducedTransactionFixture")).rejects.toThrow();
  }, 180_000);
});
