// @vitest-environment node
import { Address, Assets, Data, DatumHash, InlineDatum, KeyHash, PrivateKey, ScriptHash, Time, Transaction, TransactionBody, TransactionHash, TxOut, mainnet } from "@evolution-sdk/evolution";
import type { ProtocolParameters } from "@evolution-sdk/evolution/sdk/provider/Provider";
import type { ContractRelease, PublicUTxO } from "@aggro/api";
import type { Listing, TxIntent } from "@aggro/types";
import { afterAll, beforeAll, describe, expect, it, vi } from "vitest";
import deployment from "../test-fixtures/wayup-deployment.json";
import witnesses from "../test-fixtures/wayup-mainnet-witnesses.json";
import protocol from "../test-fixtures/mainnet-protocol-2026-10-14.json";
import { createForeignGoHarness } from "../test-fixtures/foreign-browser-harness.ts";
import { approvedReleases } from "./approved-release.ts";
import { buildUnsignedTx } from "./build-tx.ts";
import { compileRelease } from "./release-cli.ts";
import { applyFeeQuote, type FeeQuote } from "./fees.ts";
import { databaseBackedIntegrationEnabled } from "./integration-prerequisites.ts";
import { authenticateDatum, transactionRedeemers, datumWitnessPreimages, serializeDatumTransaction, withDatumWitnesses } from "./datum-witness.ts";
import { bytesToHex, hexToBytes } from "./hex.ts";
import { blake2b } from "@noble/hashes/blake2.js";
import { parseForeignRecovery } from "./foreign-recovery.ts";
import { plutusAddress } from "./jpg-market.ts";
import { makePublicChainClient, type PublicAPI } from "./public-provider.ts";
import { registryDatum, parseAskDatum } from "./plutus-data.ts";
import { addressFromPaymentStake, scriptAddressFromHash } from "./scripts.ts";
import { WAYUP_HASH, WAYUP_FEE_ADDRESS, decodeWayupDatum } from "./wayup-market.ts";

const hasDB = databaseBackedIntegrationEnabled(), feeAuthority = KeyHash.toHex(KeyHash.fromPrivateKey(PrivateKey.fromHex("79".repeat(32))));
const paymentSeed = "11".repeat(32), stakeSeed = "22".repeat(32);
const paymentKey = KeyHash.toHex(KeyHash.fromPrivateKey(PrivateKey.fromHex(paymentSeed)));
const stakeKey = KeyHash.toHex(KeyHash.fromPrivateKey(PrivateKey.fromHex(stakeSeed)));
const wallet = addressFromPaymentStake(paymentKey, stakeKey, "mainnet");
const policy = "ab".repeat(28), assetName = "41", unit = policy + assetName;
const royaltyAddress = addressFromPaymentStake("55".repeat(28), "66".repeat(28), "mainnet");
const c = (index: number, fields: Data.Data[]) => new Data.Constr({ index: BigInt(index), fields });
type Action = "buy" | "unlist" | "migrate";
type Evaluation = { tag: "spend"; index: number; memory: string; cpu: string };

function environment(action: Action, authority: "stake" | "payment" = "stake", historical = false, emptyName = false, inline = false) {
  const ownerAction = action !== "buy";
  const owner = ownerAction ? authority === "stake" ? stakeKey : paymentKey : "44".repeat(28);
  const seller = ownerAction && authority === "payment" ? wallet : addressFromPaymentStake("33".repeat(28), owner, "mainnet");
  const data = c(0, [[c(0, [plutusAddress(royaltyAddress), 5_000_000n]), c(0, [plutusAddress(seller), 93_000_000n])], hexToBytes(owner)]);
  let rawDatum = Data.toCBORHex(data);
  const address = scriptAddressFromHash(ScriptHash.fromHex(WAYUP_HASH), "mainnet");
  const source: PublicUTxO = { txHash: "cc".repeat(32), index: 0, address, lovelace: "3000000", assets: [{ unit: emptyName ? policy : unit, quantity: "1" }], datumType: "hash", datumHash: DatumHash.toHex(Data.toDatumHash(data)), datum: rawDatum };
  if (historical) {
    const recorded = witnesses.witnesses[0]!;
    rawDatum = recorded.datumCBOR;
    Object.assign(source, recorded.input, { datumType: "hash", datumHash: recorded.datumHash, datum: rawDatum });
  }
  if (inline) { source.datumType = "inline"; source.datumHash = undefined; }
  const decoded = decodeWayupDatum(rawDatum)!;
  const sourceUnit = source.assets[0]!.unit, sourcePolicy = sourceUnit.slice(0, 56), sourceName = sourceUnit.slice(56);
  const listing: Listing = { id: "wayup-order", chain: "cardano", venue: "wayup", marketProfile: "wayup-ask", marketAddress: source.address, marketOwnerKey: decoded.owner, utxo: { txHash: source.txHash, index: source.index }, seller: historical ? decoded.payouts[0]!.address : seller, priceLovelace: historical ? "10000000" : "100000000", name: "Wayup NFT", image: "", asset: { policyId: sourcePolicy, assetName: sourceName, unit: sourceUnit, quantity: "1" }, collectionPolicyId: sourcePolicy };
  const rows: PublicUTxO[] = [source, { txHash: "aa".repeat(32), index: 0, address: wallet, lovelace: "500000000", assets: [] }, { txHash: "bb".repeat(32), index: 0, address: wallet, lovelace: "50000000", assets: [] }];
  if (action === "migrate") rows.push({ txHash: "dd".repeat(32), index: 0, address: release.scripts.registry.address, lovelace: "3000000", assets: [{ unit: release.scripts.registry.hash + sourcePolicy, quantity: "1" }], datumType: "inline", datum: Data.toCBORHex(registryDatum({ policyId: sourcePolicy, ownerVkh: "55".repeat(28), ownerStake: "66".repeat(28), royaltyBps: 500n, metadataHash: "99".repeat(32) })) });
  const intent: TxIntent = { kind: action, chain: "cardano", venue: "wayup", description: "Candidate Wayup acceptance proof", aggroService: action !== "unlist", payouts: action !== "unlist" ? [{ address: release.serviceAddress, lovelace: "5000000", label: "Aggro service fee" }] : [], notes: [], build: action === "migrate" ? { action, listing } : { action, listings: [listing] } };
  return { action, authority, rows, source, intent, listing, rawDatum, sourceUnit, decoded, inline };
}

function fixture(env: ReturnType<typeof environment>, intent: TxIntent, built?: { cbor: string; hash: string }) {
  const seeds = env.action !== "buy" && env.authority === "stake" ? [paymentSeed, stakeSeed] : [paymentSeed];
  return { release, loyalty: env.action !== "unlist", request: { cbor: built?.cbor ?? "", bodyHash: built?.hash ?? "", intent, wallet: { changeAddress: wallet, addresses: [wallet] } }, rows: env.rows, protocol, tip: Number(Time.unixTimeToSlot(BigInt(Date.now()), mainnet.slotConfig)), seeds: seeds.map(seed => Buffer.from(seed, "hex").toString("base64")) };
}
function marker<T>(output: string, prefix: string): T {
  const line = output.split("\n").find(line => line.startsWith(prefix));
  if (!line) throw new Error(output);
  return JSON.parse(line.slice(prefix.length)) as T;
}
let release: ContractRelease, harness: ReturnType<typeof createForeignGoHarness>;
const previousRelease = approvedReleases.mainnet;
beforeAll(() => { release = compileRelease("mainnet", "01".repeat(32) + "#0", "private-wayup-browser", feeAuthority); approvedReleases.mainnet = release; harness = createForeignGoHarness({}); }, 60_000);
afterAll(() => { harness?.cleanup(); approvedReleases.mainnet = previousRelease; vi.useRealTimers(); });

async function build(action: Action, authority: "stake" | "payment" = "stake", historical = false, emptyName = false, inline = false) {
  vi.useFakeTimers({ toFake: ["Date"] }); vi.setSystemTime(new Date("2026-10-21T00:00:00Z"));
  return buildEnvironment(environment(action, authority, historical, emptyName, inline));
}
async function buildEnvironment(env: ReturnType<typeof environment>) {
  const prepared = marker<TxIntent>(await harness.run(fixture(env, env.intent), "TestBrowserForeignPreparedFixture"), "PREPARED_INTENT:");
  const slot = Time.unixTimeToSlot(BigInt(Date.now()), mainnet.slotConfig);
  const quote: FeeQuote = { id: "private-wayup-quote", programId: "browser-program", network: "mainnet", releaseId: release.id, changeAddress: wallet, action: env.action, assetCount: 1, confirmedCount: 0, tier: 0, serviceLovelace: "5000000", identityVerified: false, feeAuthorizationKeyHash: feeAuthority, expiresAt: new Date(Date.now() + 300_000).toISOString(), expiresAtSlot: (slot + 300n).toString() };
  const intent = env.action === "unlist" ? prepared : applyFeeQuote(prepared, quote);
  const evaluations: string[] = [];
  const api = {
    protocol: async () => protocol,
    chainContext: async () => ({ network: "mainnet", slot: Time.unixTimeToSlot(BigInt(Date.now()), mainnet.slotConfig).toString(), blockSlot: Time.unixTimeToSlot(BigInt(Date.now()), mainnet.slotConfig).toString(), unixTimeMs: Date.now().toString() }),
    script: async () => ({ cbor: deployment.cbor, language: "PlutusV2" as const }),
    datum: async ({ path }: { path: { hash: string } }) => { if (path.hash !== env.source.datumHash) throw new Error("Unknown Wayup datum"); return { cbor: env.rawDatum }; },
    utxos: async (input: { body: { address?: string; addresses?: string[]; unit?: string; refs?: Array<{ txHash: string; index: number }> } }) => env.rows.filter(row => input.body.addresses ? input.body.addresses.includes(row.address) : input.body.address ? row.address === input.body.address : input.body.unit ? row.assets.some(asset => asset.unit === input.body.unit) : input.body.refs?.some(ref => ref.txHash === row.txHash && ref.index === row.index)),
    evaluate: async (input: { body: { cbor: string } }) => { evaluations.push(input.body.cbor); return marker<Evaluation[]>(await harness.run({ cbor: input.body.cbor, rows: env.rows, protocol }, "TestBrowserScriptEvaluationFixture"), "SCRIPT_EVALUATION:"); },
  };
  const built = await buildUnsignedTx({ intent, wallet: { changeAddress: wallet, addresses: [wallet] }, client: makePublicChainClient(api as unknown as PublicAPI, "mainnet"), network: "mainnet" });
  expect(evaluations.at(-1)).toBe(built.cbor);
  const measured = await api.evaluate({ body: { cbor: built.cbor } }), tx = Transaction.fromCBORHex(built.cbor);
  expect(measured).toHaveLength(1);
  expect(built.cbor.length / 2).toBeLessThan(protocol.maxTxSize);
  expect(measured.reduce((n, unit) => n + BigInt(unit.memory), 0n)).toBeLessThan(BigInt(protocol.maxTxExMem));
  expect(measured.reduce((n, unit) => n + BigInt(unit.cpu), 0n)).toBeLessThan(BigInt(protocol.maxTxExSteps));
  const declared = transactionRedeemers(tx);
  for (const units of measured) {
    const budget = declared.find(item => item.tag === units.tag && item.index === BigInt(units.index));
    expect(budget?.exUnits.mem).toBeGreaterThanOrEqual(BigInt(units.memory));
    expect(budget?.exUnits.steps).toBeGreaterThanOrEqual(BigInt(units.cpu));
  }
  expect(TransactionHash.toHex(TransactionBody.toHash(tx.body))).toBe(built.hash);
  if (!env.inline) expect(datumWitnessPreimages(built.cbor)).toContain(env.rawDatum);
  if (hasDB || env.action === "unlist") expect(await harness.run(fixture(env, intent, built), "TestBrowserProducedTransactionFixture")).toContain("PASS");
  return { env, prepared: intent, built, tx };
}
function typedRecoveryEnvironment(authority: "stake" | "payment", amount: bigint, pointer = false) {
  vi.useFakeTimers({ toFake: ["Date"] }); vi.setSystemTime(new Date("2026-10-21T00:00:00Z"));
  const env = environment("unlist", authority), owner = authority === "stake" ? stakeKey : paymentKey;
  const originalAddress = authority === "stake" ? addressFromPaymentStake("33".repeat(28), stakeKey, "mainnet") : wallet;
  const ownerAddress = pointer ? c(0, [c(0, [hexToBytes(owner)]), c(0, [c(1, [1n, 2n, 3n])])]) : plutusAddress(originalAddress);
  const data = c(0, [[c(0, [plutusAddress(royaltyAddress), 1n]), c(0, [ownerAddress, amount])], hexToBytes(owner)]);
  const recovery = parseForeignRecovery(data, "wayup-ask", "mainnet");
  if (!recovery?.address) throw new Error("Expected typed owner recovery fixture.");
  const normalized = Data.toCBORHex(data), raw = "d8668200" + normalized.slice(4);
  env.rawDatum = raw;
  env.source.datum = raw;
  // The original noncanonical bytes have their own hash, preserved verbatim.
  env.source.datumHash = bytesToHex(blake2b(hexToBytes(raw), { dkLen: 32 }));
  env.source.assets.push({ unit: "cd".repeat(28), quantity: "500" });
  env.listing.seller = recovery.address;
  env.listing.priceLovelace = "0";
  env.listing.recoveryOnly = true;
  return env;
}
function serializeOriginalDatum(tx: Transaction.Transaction, env: ReturnType<typeof environment>) {
  const parameters = { ...protocol, keyDeposit: 0n, poolDeposit: 0n, drepDeposit: 0n, govActionDeposit: 0n, maxTxExMem: BigInt(protocol.maxTxExMem), maxTxExSteps: BigInt(protocol.maxTxExSteps), coinsPerUtxoByte: BigInt(protocol.coinsPerUtxoByte) } satisfies ProtocolParameters;
  return serializeDatumTransaction(withDatumWitnesses(tx, [authenticateDatum(env.rawDatum, env.source.datumHash!)], parameters));
}
type Built = Awaited<ReturnType<typeof build>>;
const builtByAction = new Map<string, Built>();

describe("deployed Wayup browser → Go preparation, phase-two evaluation and independent validation", () => {
  it.each([
    ["buy", "stake", false, false, false], ["buy", "stake", true, false, false], ["buy", "stake", false, false, true],
    ["unlist", "stake", false, false, false], ["unlist", "payment", false, false, false],
    ["migrate", "stake", false, false, false], ["migrate", "payment", false, false, false], ["migrate", "stake", false, true, false],
  ] as const)("builds %s with %s authority (historical %s, empty name %s, inline %s)", async (action, authority, historical, emptyName, inline) => {
    const result = await build(action, authority, historical, emptyName, inline), { tx, env } = result;
    const delivered = tx.body.outputs.filter(output => Assets.getByUnit(output.assets, env.sourceUnit) === 1n);
    expect(delivered).toHaveLength(1);
    if (action === "buy") {
      expect(Address.toBech32(delivered[0]!.address)).toBe(wallet);
      expect(Address.toBech32(tx.body.outputs[0]!.address)).toBe(WAYUP_FEE_ADDRESS);
      expect(tx.body.outputs[0]!.datumOption?._tag).toBe("InlineDatum");
      const refund = tx.body.outputs.find(output => Address.toBech32(output.address) === env.listing.seller && !output.datumOption && Assets.lovelaceOf(output.assets) === BigInt(env.source.lovelace));
      expect(refund).toBeDefined();
    } else {
      expect(tx.body.requiredSigners?.map(key => KeyHash.toHex(key))).toContain(env.decoded.owner);
      if (action === "unlist") {
        expect(Address.toBech32(delivered[0]!.address)).toBe(wallet);
        expect(Assets.lovelaceOf(delivered[0]!.assets)).toBeGreaterThanOrEqual(BigInt(env.source.lovelace));
      } else {
        expect(Address.toBech32(delivered[0]!.address)).toBe(release.scripts.ask.address);
        const ask = delivered[0]!.datumOption;
        expect(ask?._tag === "InlineDatum" && parseAskDatum(ask.data)?.sellerVkh).toBe(paymentKey);
        expect(tx.body.requiredSigners?.map(key => KeyHash.toHex(key))).toContain(paymentKey);
        expect(Assets.lovelaceOf(delivered[0]!.assets)).toBeGreaterThanOrEqual(BigInt(env.source.lovelace));
      }
    }
    if (!historical && !emptyName && !inline) builtByAction.set(`${action}:${authority}`, result);
  }, 120_000);

  it.each([0n, -1n, 1n << 80n])("recovers every original asset when typed payout economics are %s", async amount => {
    for (const authority of ["payment", "stake"] as const) {
      const result = await buildEnvironment(typedRecoveryEnvironment(authority, amount));
      expect(result.prepared.build?.action === "unlist" && result.prepared.build.listings[0]!.recoveryOnly).toBe(true);
      expect(result.tx.body.requiredSigners?.map(key => KeyHash.toHex(key))).toContain(authority === "stake" ? stakeKey : paymentKey);
      const refund = result.tx.body.outputs.find(output => Address.toBech32(output.address) === result.env.listing.seller && Assets.getByUnit(output.assets, "cd".repeat(28)) === 500n);
      expect(refund).toBeDefined();
      expect(Assets.getByUnit(refund!.assets, unit)).toBe(1n);
      expect(Assets.lovelaceOf(refund!.assets)).toBeGreaterThanOrEqual(BigInt(result.env.source.lovelace));
      expect(result.tx.body.mint).toBeUndefined();
      expect(result.tx.body.requiredSigners?.map(key => KeyHash.toHex(key))).not.toContain(feeAuthority);
    }
  }, 180_000);

  it.each([0x8000000000000000n, 0xffffffffffffffffn])("preserves native output quantity %s through exact VM and private owner recovery", async quantity => {
    for (const authority of ["payment", "stake"] as const) {
      const env = typedRecoveryEnvironment(authority, -1n), native = env.source.assets.find(asset => asset.unit === "cd".repeat(28))!;
      native.quantity = quantity.toString();
      const result = await buildEnvironment(env), refund = result.tx.body.outputs.find(output => Assets.getByUnit(output.assets, "cd".repeat(28)) === quantity);
      expect(refund).toBeDefined();
      expect(Address.toBech32(refund!.address)).toBe(env.listing.seller);
      expect(Assets.getByUnit(refund!.assets, unit)).toBe(1n);
      expect(Assets.lovelaceOf(refund!.assets)).toBeGreaterThanOrEqual(BigInt(env.source.lovelace));
      expect(result.tx.body.mint).toBeUndefined();
      const fixtureValue = fixture(env, result.prepared, result.built);
      for (const invalid of ["0", "-1", "18446744073709551616"]) {
        await expect(harness.run({ ...fixtureValue, rows: fixtureValue.rows.map(row => row === env.source ? { ...row, assets: row.assets.map(asset => asset.unit === native.unit ? { ...asset, quantity: invalid } : asset) } : row) }, "TestBrowserProducedTransactionFixture")).rejects.toThrow(/actual browser-built transaction rejected by Go:/);
      }
    }
  }, 180_000);

  it("recovers a typed payment-owner pointer to its same-key enterprise address", async () => {
    const result = await buildEnvironment(typedRecoveryEnvironment("payment", -1n, true));
    expect(result.env.listing.seller).toBe(addressFromPaymentStake(paymentKey, null, "mainnet"));
    expect(result.tx.body.outputs.some(output => Address.toBech32(output.address) === result.env.listing.seller && Assets.getByUnit(output.assets, unit) === 1n && Assets.getByUnit(output.assets, "cd".repeat(28)) === 500n)).toBe(true);
  }, 180_000);

  it("rejects typed owner confusion, malformed amounts, mode changes and zero-price buy/migrate", async () => {
    const base = typedRecoveryEnvironment("stake", -1n);
    const sourceData = Data.fromCBORHex(base.rawDatum) as Data.Constr;
    const rows = sourceData.fields[0] as Data.Constr[];
    const malformed = [c(0, [rows, hexToBytes("44".repeat(28))]), c(0, [[c(0, [rows[1]!.fields[0]!, new Uint8Array()])], hexToBytes(stakeKey)]), c(0, [[c(0, [c(0, [c(0, [hexToBytes(paymentKey)]), c(0, [c(1, [1n, 2n, 3n])])]), -1n])], hexToBytes(stakeKey)])];
    for (const data of malformed) {
      const env = typedRecoveryEnvironment("stake", -1n), raw = Data.toCBORHex(data);
      env.source.datum = raw; env.source.datumHash = DatumHash.toHex(Data.toDatumHash(data)); env.rawDatum = raw;
      await expect(harness.run(fixture(env, env.intent), "TestBrowserForeignPreparedFixture")).rejects.toThrow();
    }
    const mode = typedRecoveryEnvironment("stake", -1n); delete mode.listing.recoveryOnly;
    await expect(harness.run(fixture(mode, mode.intent), "TestBrowserForeignPreparedFixture")).rejects.toThrow(/recovery|source/);
    for (const action of ["buy", "migrate"] as const) {
      const env = typedRecoveryEnvironment("stake", -1n);
      const changed: TxIntent = { ...env.intent, kind: action, aggroService: true, build: action === "buy" ? { action, listings: [env.listing] } : { action, listing: env.listing } };
      await expect(harness.run(fixture(env, changed), "TestBrowserForeignPreparedFixture")).rejects.toThrow(/recovery/);
    }
  }, 180_000);

  it("binds typed recovery to its exact full refund and actual stake signer", async () => {
    const result = await buildEnvironment(typedRecoveryEnvironment("stake", -1n));
    const refundIndex = result.tx.body.outputs.findIndex(output => Assets.getByUnit(output.assets, "cd".repeat(28)) === 500n), refund = result.tx.body.outputs[refundIndex]!;
    const alias = addressFromPaymentStake("33".repeat(28), "77".repeat(28), "mainnet");
    const changed = new Transaction.Transaction({ ...result.tx, body: new TransactionBody.TransactionBody({ ...result.tx.body, outputs: result.tx.body.outputs.map((output, index) => index === refundIndex ? new TxOut.TransactionOutput({ ...refund, address: Address.fromBech32(alias) }) : output) }) });
    const built = { cbor: serializeOriginalDatum(changed, result.env), hash: TransactionHash.toHex(TransactionBody.toHash(changed.body)) };
    expect(datumWitnessPreimages(built.cbor)).toEqual([result.env.rawDatum]);
    expect(await harness.run({ cbor: built.cbor, rows: result.env.rows, protocol }, "TestBrowserScriptEvaluationFixture")).toContain("SCRIPT_EVALUATION:");
    await expect(harness.run(fixture(result.env, result.prepared, built), "TestBrowserProducedTransactionFixture")).rejects.toThrow(/settlement|payout|transfer/);
    const missing = new Transaction.Transaction({ ...result.tx, body: new TransactionBody.TransactionBody({ ...result.tx.body, requiredSigners: [KeyHash.fromHex(paymentKey)] }) });
    const cbor = serializeOriginalDatum(missing, result.env);
    await expect(harness.run({ cbor, rows: result.env.rows, protocol }, "TestBrowserScriptEvaluationFixture")).rejects.toThrow(/rejected/);
    await expect(harness.run(fixture(result.env, result.prepared, { cbor, hash: TransactionHash.toHex(TransactionBody.toHash(missing.body)) }), "TestBrowserProducedTransactionFixture")).rejects.toThrow(/signer|owner|authority/);
  }, 180_000);

  it("requires the actual stake owner signature rather than its seller payment key", async () => {
    const original = builtByAction.get("unlist:stake") ?? await build("unlist");
    const tx = new Transaction.Transaction({ ...original.tx, body: new TransactionBody.TransactionBody({ ...original.tx.body, requiredSigners: [KeyHash.fromHex(paymentKey)] }) });
    const cbor = serializeOriginalDatum(tx, original.env);
    expect(datumWitnessPreimages(cbor)).toContain(original.env.rawDatum);
    await expect(harness.run({ cbor, rows: original.env.rows, protocol }, "TestBrowserScriptEvaluationFixture")).rejects.toThrow(/rejected/);
  }, 120_000);

  it("rejects marker/address/underpay changes and protects delivery that the venue program leaves unrestricted", async () => {
    const original = builtByAction.get("buy:stake") ?? await build("buy"), { tx, env } = original;
    const sellerIndex = tx.body.outputs.findIndex(output => Address.toBech32(output.address) === env.listing.seller);
    const deliveryIndex = tx.body.outputs.findIndex(output => Assets.getByUnit(output.assets, env.sourceUnit) === 1n);
    const mutations = [
      { compiledRejects: true, change: (outputs: TxOut.TransactionOutput[]) => { const output = outputs[0]!; outputs[0] = new TxOut.TransactionOutput({ ...output, datumOption: new InlineDatum.InlineDatum({ data: new Uint8Array(32) }) }); } },
      { compiledRejects: true, change: (outputs: TxOut.TransactionOutput[]) => { const output = outputs[0]!; outputs[0] = new TxOut.TransactionOutput({ ...output, address: Address.fromBech32(addressFromPaymentStake("5f08a64f580e581735070e1b1d2ce29ae6942ab45ccff5a1747d2283", undefined, "mainnet")) }); } },
      { compiledRejects: true, change: (outputs: TxOut.TransactionOutput[]) => { const output = outputs[sellerIndex]!; outputs[sellerIndex] = new TxOut.TransactionOutput({ ...output, assets: Assets.merge(output.assets, Assets.fromLovelace(-1n)) }); } },
      { compiledRejects: false, change: (outputs: TxOut.TransactionOutput[]) => { const output = outputs[deliveryIndex]!; outputs[deliveryIndex] = new TxOut.TransactionOutput({ ...output, address: Address.fromBech32(env.listing.seller) }); } },
    ];
    for (const mutation of mutations) {
      const outputs = [...tx.body.outputs]; mutation.change(outputs);
      const before = tx.body.outputs.reduce((sum, output) => sum + Assets.lovelaceOf(output.assets), 0n), after = outputs.reduce((sum, output) => sum + Assets.lovelaceOf(output.assets), 0n);
      if (before !== after) {
        let index = -1;
        for (let i = outputs.length - 1; i >= 0; i--) if (Address.toBech32(outputs[i]!.address) === wallet && !outputs[i]!.datumOption && Assets.getUnits(outputs[i]!.assets).every(unit => unit === "lovelace")) { index = i; break; }
        if (index < 0) throw new Error("Expected ordinary wallet change.");
        const change = outputs[index]!; outputs[index] = new TxOut.TransactionOutput({ ...change, assets: Assets.merge(change.assets, Assets.fromLovelace(before - after)) });
      }
      const changed = new Transaction.Transaction({ ...tx, body: new TransactionBody.TransactionBody({ ...tx.body, outputs }) });
      const built = { cbor: serializeOriginalDatum(changed, env), hash: TransactionHash.toHex(TransactionBody.toHash(changed.body)) };
      expect(datumWitnessPreimages(built.cbor)).toContain(env.rawDatum);
      if (hasDB) await expect(harness.run(fixture(env, original.prepared, built), "TestBrowserProducedTransactionFixture")).rejects.toThrow();
      if (mutation.compiledRejects) await expect(harness.run({ cbor: built.cbor, rows: env.rows, protocol }, "TestBrowserScriptEvaluationFixture")).rejects.toThrow(/rejected/);
      else expect(await harness.run({ cbor: built.cbor, rows: env.rows, protocol }, "TestBrowserScriptEvaluationFixture")).toContain("SCRIPT_EVALUATION:");
    }
  }, 120_000);
});
