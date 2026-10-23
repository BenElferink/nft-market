// @vitest-environment node
import { Address, Assets, Bytes, Data, KeyHash, PlutusV2, PrivateKey, ScriptHash, Time, Transaction, TransactionBody, TransactionHash, TxOut, mainnet } from "@evolution-sdk/evolution";
import { blake2b } from "@noble/hashes/blake2.js";
import type { ContractRelease, PublicUTxO } from "@aggro/api";
import type { Listing, TxIntent } from "@aggro/types";
import { afterAll, beforeAll, describe, expect, it, vi } from "vitest";
import evidence from "../test-fixtures/tokenriot-mainnet.json";
import protocol from "../test-fixtures/mainnet-protocol-2026-10-14.json";
import releases from "../test-fixtures/releases.json";
import { createForeignGoHarness } from "../test-fixtures/foreign-browser-harness.ts";
import { assertStagedBrowserRelisting } from "../test-fixtures/staged-browser-harness.ts";
import { approvedReleases } from "./approved-release.ts";
import { buildUnsignedTx } from "./build-tx.ts";
import { bytesToHex, hexToBytes } from "./hex.ts";
import { transactionRedeemers } from "./datum-witness.ts";
import { makePublicChainClient, rawInlineDatum, decodeUTxO, type PublicAPI } from "./public-provider.ts";
import { addressFromPaymentStake } from "./scripts.ts";
import { resolveVenueOrder } from "./venue-spend.ts";
import { planForeignTokenRiotBuy } from "./foreign-settlement.ts";
import { TOKENRIOT_CONFIG_HASH, TOKENRIOT_CONFIG_UNIT, TOKENRIOT_MARKET_HASH, decodeTokenRiotDatum, tokenRiotPayToAddress, tokenRiotPayToData } from "./tokenriot-market.ts";
import { databaseBackedIntegrationEnabled } from "./integration-prerequisites.ts";

const seed = "11".repeat(32), walletKey = KeyHash.toHex(KeyHash.fromPrivateKey(PrivateKey.fromHex(seed)));
const hasTestDatabase = databaseBackedIntegrationEnabled();
const wallet = addressFromPaymentStake(walletKey, "22".repeat(28), "mainnet");
const originalOwnerAddress = addressFromPaymentStake(walletKey, "66".repeat(28), "mainnet");
const c = (index: number, fields: Data.Data[]) => new Data.Constr({ index: BigInt(index), fields });
type Action = "buy" | "unlist";
type Evaluation = { tag: "spend"; index: number; memory: string; cpu: string };
type Query = { addresses?: string[]; address?: string; refs?: Array<{ txHash: string; index: number }>; unit?: string };
type Environment = ReturnType<typeof environment>;
type Built = { env: Environment; intent: TxIntent; built: { cbor: string; hash: string }; evaluated: string[] };
type ApiOptions = { query?: (query: Query, rows: PublicUTxO[], call: number) => PublicUTxO[]; script?: (hash: string) => string };

function withDatum(row: PublicUTxO, data: Data.Data): PublicUTxO {
  const datum = Data.toCBORHex(data);
  return { ...row, datum, datumHash: bytesToHex(blake2b(hexToBytes(datum), { dkLen: 32 })) };
}
function replaceField(row: PublicUTxO, index: number, replacement: Data.Data): PublicUTxO {
  const data = Data.fromCBORHex(String(row.datum));
  if (!(data instanceof Data.Constr)) throw new Error("Expected constructor fixture.");
  return withDatum(row, c(Number(data.index), data.fields.map((field, i) => i === index ? replacement : field)));
}
function environment(action: Action) {
  const historical = evidence.witnesses[1]!.input;
  let source: PublicUTxO = { txHash: historical.txHash, index: historical.index, address: historical.address, lovelace: historical.lovelace, assets: historical.assets, datumType: "inline", datum: historical.datumCbor, datumHash: historical.datumHash };
  if (action === "unlist") source = replaceField(source, 0, tokenRiotPayToData({ payment: walletKey, stake: "66".repeat(28) }));
  const decoded = decodeTokenRiotDatum(source.datum);
  if (decoded?.kind !== "ask") throw new Error("Expected historical Swappable.");
  const configuration: PublicUTxO = { ...evidence.configuration, datum: evidence.configuration.datumCbor, datumType: "inline" };
  const inlineWallet: PublicUTxO = { txHash: "dd".repeat(32), index: 0, address: wallet, lovelace: "900000000", assets: [], datumType: "inline", datum: "d87980" };
  const rows: PublicUTxO[] = [source, configuration, inlineWallet, { txHash: "aa".repeat(32), index: 0, address: wallet, lovelace: "500000000", assets: [] }, { txHash: "bb".repeat(32), index: 0, address: wallet, lovelace: "50000000", assets: [] }];
  const unit = source.assets[0]!.unit;
  const listing: Listing = { id: "tokenriot-mainnet-ask", chain: "cardano", venue: "tokenriot", utxo: { txHash: source.txHash, index: source.index }, marketProfile: "tokenriot-market", marketAddress: source.address, seller: tokenRiotPayToAddress(decoded.owner), marketOwnerKey: decoded.owner.payment, priceLovelace: "5000000", name: "Recorded Token Riot NFT", image: "", asset: { policyId: unit.slice(0, 56), assetName: unit.slice(56), unit, quantity: "1" }, collectionPolicyId: unit.slice(0, 56) };
  const intent: TxIntent = { kind: action, venue: "tokenriot", chain: "cardano", description: "Token Riot candidate mainnet program acceptance", aggroService: action === "buy", notes: [], payouts: action === "buy" ? [{ address: releases.mainnet.serviceAddress, lovelace: "5000000", label: "Aggro service fee" }] : [], build: { action, listings: [listing] } };
  return { action, rows, source, configuration, inlineWallet, unit, intent, walletContext: { changeAddress: wallet, addresses: [wallet] } };
}
function fixture(env: Environment, intent: TxIntent, built?: { cbor: string; hash: string }) {
  return { release: releases.mainnet, request: { cbor: built?.cbor ?? "", bodyHash: built?.hash ?? "", intent, wallet: env.walletContext }, rows: env.rows, protocol, tip: Number(Time.unixTimeToSlot(BigInt(Date.now()), mainnet.slotConfig)), seed: Buffer.from(seed, "hex").toString("base64") };
}
function marker<T>(output: string, prefix: string): T {
  const line = output.split("\n").find(row => row.startsWith(prefix));
  if (!line) throw new Error(output);
  return JSON.parse(line.slice(prefix.length)) as T;
}
let harness: ReturnType<typeof createForeignGoHarness>;
const previousRelease = approvedReleases.mainnet;
beforeAll(() => {
  approvedReleases.mainnet = releases.mainnet as ContractRelease;
  harness = createForeignGoHarness({});
  vi.useFakeTimers({ toFake: ["Date"] }); vi.setSystemTime(new Date("2026-10-21T00:00:00.875Z"));
});
afterAll(() => { harness?.cleanup(); approvedReleases.mainnet = previousRelease; vi.useRealTimers(); });

async function prepare(env: Environment): Promise<TxIntent> {
  return marker<TxIntent>(await harness.run(fixture(env, env.intent), "TestBrowserForeignPreparedFixture"), "PREPARED_INTENT:");
}
function apiFor(env: Environment, options: ApiOptions = {}) {
  const evaluated: string[] = [];
  let unitCalls = 0;
  const api = {
    protocol: async () => protocol,
    chainContext: async () => ({ network: "mainnet", slot: Time.unixTimeToSlot(BigInt(Date.now()), mainnet.slotConfig).toString(), blockSlot: Time.unixTimeToSlot(BigInt(Date.now()), mainnet.slotConfig).toString(), unixTimeMs: Date.now().toString() }),
    utxos: async ({ body }: { body: Query }) => {
      const rows = env.rows.filter(row => body.addresses ? body.addresses.includes(row.address) : body.address ? body.address === row.address : body.unit ? row.assets.some(asset => asset.unit === body.unit) : body.refs?.some(ref => ref.txHash === row.txHash && ref.index === row.index));
      if (body.unit === TOKENRIOT_CONFIG_UNIT) unitCalls++;
      return options.query ? options.query(body, rows, unitCalls) : rows;
    },
    script: async ({ path }: { path: { hash: string } }) => {
      const program = Object.values(evidence.programs).find(program => program.hash === path.hash);
      if (!program) throw new Error("Unknown fixture program.");
      return { language: "PlutusV2" as const, cbor: options.script ? options.script(path.hash) : program.cbor };
    },
    evaluate: async ({ body }: { body: { cbor: string } }) => {
      evaluated.push(body.cbor);
      return marker<Evaluation[]>(await harness.run({ cbor: body.cbor, rows: env.rows, protocol }, "TestBrowserScriptEvaluationFixture"), "SCRIPT_EVALUATION:");
    },
  };
  return { api, evaluated };
}
async function build(env: Environment, intent: TxIntent, options: ApiOptions = {}): Promise<Built> {
  const { api, evaluated } = apiFor(env, options);
  const client = makePublicChainClient(api as unknown as PublicAPI, "mainnet");
  if (intent.build?.action === "buy" && !options.query && !options.script) {
    const listing = intent.build.listings[0]!, source = decodeUTxO(env.source);
    const resolved = await resolveVenueOrder(client, source, listing, "mainnet", "buy", new Map());
    const now = BigInt(Date.now());
    const settlement = planForeignTokenRiotBuy(resolved, source, await client.getProtocolParameters(), wallet, { from: now / 1000n * 1000n, until: (now + 300_000n) / 1000n * 1000n });
    expect(listing.marketTerms).toEqual(settlement.terms);
  }
  const built = await buildUnsignedTx({ intent, wallet: env.walletContext, network: "mainnet", client });
  expect(evaluated.at(-1) === built.cbor, "The production builder must evaluate the exact returned CBOR").toBe(true);
  const measured = await api.evaluate({ body: { cbor: built.cbor } });
  expect(evaluated.at(-1)).toBe(built.cbor);
  const tx = Transaction.fromCBORHex(built.cbor);
  expect(TransactionHash.toHex(TransactionBody.toHash(tx.body))).toBe(built.hash);
  expect(tx.witnessSet.plutusV2Scripts?.some(program => ScriptHash.toHex(ScriptHash.fromScript(program)) === TOKENRIOT_MARKET_HASH)).toBe(true);
  expect(built.cbor.length / 2).toBeLessThan(protocol.maxTxSize);
  expect(tx.body.collateralInputs?.length).toBeGreaterThan(0);
  expect(tx.body.inputs.some(input => TransactionHash.toHex(input.transactionId) === env.inlineWallet.txHash)).toBe(false);
  expect(measured).toHaveLength(1);
  expect(measured.reduce((sum, value) => sum + BigInt(value.memory), 0n)).toBeLessThan(BigInt(protocol.maxTxExMem));
  expect(measured.reduce((sum, value) => sum + BigInt(value.cpu), 0n)).toBeLessThan(BigInt(protocol.maxTxExSteps));
  for (const value of measured) {
    const budget = transactionRedeemers(tx).find(redeemer => redeemer.tag === value.tag && redeemer.index === BigInt(value.index));
    expect(budget?.exUnits.mem).toBeGreaterThanOrEqual(BigInt(value.memory));
    expect(budget?.exUnits.steps).toBeGreaterThanOrEqual(BigInt(value.cpu));
  }
  expect(await harness.run(fixture(env, intent, built), "TestBrowserProducedTransactionFixture")).toContain("PASS");
  return { env, intent, built, evaluated };
}

describe("Token Riot browser → Go live preparation, deployed program and independent validation", () => {
  const completed = new Map<Action, Built>();
  it.skipIf(!hasTestDatabase)("confirms unlocked recovery then separately quotes, builds, signs and submits an exact-source Aggro listing", async () => {
    const env = environment("unlist"), intent = await prepare(env), result = await build(env, intent);
    if (intent.build?.action !== "unlist") throw new Error("Staged relisting requires an ask recovery.");
    await assertStagedBrowserRelisting({ harness, recovery: result.built, listing: intent.build.listings[0]!, rows: env.rows, wallet: env.walletContext, release: releases.mainnet as ContractRelease, protocol, seed });
  }, 180_000);
  it("retains immutable original inline evidence without accepting unregistered SDK objects", () => {
    const env = environment("buy"), input = decodeUTxO(env.source);
    expect(rawInlineDatum(input)).toEqual({ cbor: env.source.datum, hash: env.source.datumHash });
    expect(Object.isFrozen(rawInlineDatum(input))).toBe(true);
    for (const program of Object.values(evidence.programs)) expect(ScriptHash.toHex(ScriptHash.fromScript(new PlutusV2.PlutusV2({ bytes: Bytes.fromHex(program.cbor) })))).toBe(program.hash);
  });
  it.each(["buy", "unlist"] as const)("builds, executes and independently validates final %s CBOR", async action => {
    const env = environment(action), intent = await prepare(env), result = await build(env, intent);
    const tx = Transaction.fromCBORHex(result.built.cbor), target = tx.body.outputs.filter(output => Assets.getByUnit(output.assets, env.unit) === 1n);
    expect(target).toHaveLength(1);
    expect(Address.toBech32(target[0]!.address)).toBe(action === "buy" ? wallet : originalOwnerAddress);
    expect(Assets.lovelaceOf(target[0]!.assets)).toBeGreaterThanOrEqual(BigInt(env.source.lovelace));
    const redeemer = transactionRedeemers(tx)[0]!.data;
    expect(redeemer instanceof Data.Constr && redeemer.index).toBe(action === "buy" ? 6n : 0n);
    if (action === "buy") {
      expect(tx.body.referenceInputs?.some(ref => TransactionHash.toHex(ref.transactionId) === env.configuration.txHash && Number(ref.index) === env.configuration.index)).toBe(true);
      if (intent.build?.action !== "buy") throw new Error("Missing prepared buy.");
      const terms = intent.build.listings[0]!.marketTerms!;
      expect(terms.sellerLovelace).toBe("3868000");
      expect(terms.escrowLovelace).toBe(env.source.lovelace);
      expect(terms.nftDepositLovelace).toBe(Assets.lovelaceOf(target[0]!.assets).toString());
      expect(terms.payouts.every(payout => payout.label !== "ADA with your NFT")).toBe(true);
    } else {
      expect(tx.body.referenceInputs?.length ?? 0).toBe(0);
      expect(tx.body.outputs.some(output => Address.toBech32(output.address) === releases.mainnet.serviceAddress)).toBe(false);
    }
    completed.set(action, result);
  }, 90_000);

  it("recovers an older controlled payment key while returning to its original full datum address", async () => {
    const env = environment("unlist"), change = addressFromPaymentStake("77".repeat(28), "88".repeat(28), "mainnet");
    env.walletContext = { changeAddress: change, addresses: [change, wallet] };
    const result = await build(env, await prepare(env)), tx = Transaction.fromCBORHex(result.built.cbor);
    const refund = tx.body.outputs.find(output => Assets.getByUnit(output.assets, env.unit) === 1n);
    expect(refund && Address.toBech32(refund.address)).toBe(originalOwnerAddress);
    expect(tx.body.requiredSigners?.map(key => KeyHash.toHex(key))).toContain(walletKey);
  }, 90_000);

  it("rejects duplicate, stale, substituted and changed configuration dependencies before returning CBOR", async () => {
    const env = environment("buy"), intent = await prepare(env);
    const cases: ApiOptions[] = [
      { query: (query, rows) => query.unit ? [...rows, ...rows] : rows },
      { query: (query, rows) => query.refs?.some(ref => ref.txHash === env.configuration.txHash) ? [] : rows },
      { query: (query, rows) => query.unit ? rows.map(row => ({ ...row, assets: [{ unit: TOKENRIOT_CONFIG_UNIT, quantity: "2" }] })) : rows },
      { script: hash => hash === TOKENRIOT_CONFIG_HASH ? evidence.programs.market.cbor : evidence.programs.market.cbor },
      { query: (query, rows, calls) => query.unit && calls > 1 ? rows.map(row => replaceField(row, 1, c(0, [26n, 1_000_000n, 5_000_000n]))) : rows },
    ];
    for (const options of cases) await expect(build(env, intent, options)).rejects.toThrow();
  }, 90_000);

  it("rejects active timelocks and exact seller prices below minimum ADA", async () => {
    for (const scenario of ["timelock", "subsecond-lock-end", "underfunded"] as const) {
      const env = environment("buy"), intent = await prepare(env), now = BigInt(Date.now());
      const changed = scenario === "timelock" ? replaceField(env.source, 2, c(0, [now - 1000n, now + 600_000n])) : scenario === "subsecond-lock-end" ? replaceField(env.source, 2, c(0, [0n, now - 500n])) : replaceField(env.source, 1, c(0, [new Uint8Array(), new Uint8Array(), 1n, 0n]));
      Object.assign(env.source, changed);
      await expect(build(env, intent)).rejects.toThrow(scenario === "underfunded" ? /exact seller price|minimum UTxO/ : /timelocked/);
      await expect(prepare(env)).rejects.toThrow();
    }
  }, 90_000);

  it("rejects seller overpayment, NFT diversion and source-deposit reduction in final body validation and deployed execution", async () => {
    const original = completed.get("buy") ?? await (async () => { const env = environment("buy"); return build(env, await prepare(env)); })();
    const tx = Transaction.fromCBORHex(original.built.cbor), seller = tokenRiotPayToAddress(decodeTokenRiotDatum(original.env.source.datum)!.owner);
    const sellerIndex = tx.body.outputs.findIndex(output => Address.toBech32(output.address) === seller);
    const nftIndex = tx.body.outputs.findIndex(output => Assets.getByUnit(output.assets, original.env.unit) === 1n);
    const variants: Array<(outputs: TxOut.TransactionOutput[]) => void> = [
      outputs => { const o = outputs[sellerIndex]!; outputs[sellerIndex] = new TxOut.TransactionOutput({ ...o, assets: Assets.merge(o.assets, Assets.fromLovelace(1n)) }); },
      outputs => { const o = outputs[nftIndex]!; outputs[nftIndex] = new TxOut.TransactionOutput({ ...o, address: Address.fromBech32(seller) }); },
      outputs => { const o = outputs[nftIndex]!; outputs[nftIndex] = new TxOut.TransactionOutput({ ...o, assets: Assets.merge(o.assets, Assets.fromLovelace(-1n)) }); },
    ];
    for (const mutate of variants) {
      const outputs = [...tx.body.outputs]; mutate(outputs);
      const before = tx.body.outputs.reduce((sum, output) => sum + Assets.lovelaceOf(output.assets), 0n), after = outputs.reduce((sum, output) => sum + Assets.lovelaceOf(output.assets), 0n);
      if (before !== after) {
        let index = -1;
        for (let i = outputs.length - 1; i >= 0; i--) if (Address.toBech32(outputs[i]!.address) === wallet && Assets.getUnits(outputs[i]!.assets).every(unit => unit === "lovelace")) { index = i; break; }
        if (index < 0) throw new Error("Mutation needs ordinary change.");
        const change = outputs[index]!; outputs[index] = new TxOut.TransactionOutput({ ...change, assets: Assets.merge(change.assets, Assets.fromLovelace(before - after)) });
      }
      const changed = new Transaction.Transaction({ ...tx, body: new TransactionBody.TransactionBody({ ...tx.body, outputs }) });
      const built = { cbor: Transaction.toCBORHex(changed), hash: TransactionHash.toHex(TransactionBody.toHash(changed.body)) };
      await expect(harness.run(fixture(original.env, original.intent, built), "TestBrowserProducedTransactionFixture")).rejects.toThrow();
      await expect(harness.run({ cbor: built.cbor, rows: original.env.rows, protocol }, "TestBrowserScriptEvaluationFixture")).rejects.toThrow(/rejected/);
    }
  }, 90_000);

  it("requires the original full refund address and owner signer on recovery", async () => {
    const original = completed.get("unlist") ?? await (async () => { const env = environment("unlist"); return build(env, await prepare(env)); })();
    const tx = Transaction.fromCBORHex(original.built.cbor), index = tx.body.outputs.findIndex(output => Assets.getByUnit(output.assets, original.env.unit) === 1n);
    const outputs = [...tx.body.outputs], refund = outputs[index]!;
    outputs[index] = new TxOut.TransactionOutput({ ...refund, address: Address.fromBech32(wallet) });
    for (const body of [new TransactionBody.TransactionBody({ ...tx.body, outputs }), new TransactionBody.TransactionBody({ ...tx.body, requiredSigners: undefined })]) {
      const altered = new Transaction.Transaction({ ...tx, body }), built = { cbor: Transaction.toCBORHex(altered), hash: TransactionHash.toHex(TransactionBody.toHash(body)) };
      await expect(harness.run(fixture(original.env, original.intent, built), "TestBrowserProducedTransactionFixture")).rejects.toThrow();
      await expect(harness.run({ cbor: built.cbor, rows: original.env.rows, protocol }, "TestBrowserScriptEvaluationFixture")).rejects.toThrow(/rejected/);
    }
  }, 90_000);
});
