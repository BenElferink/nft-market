// @vitest-environment node
import { Address, Assets, Data, DatumHash, InlineDatum, KeyHash, PrivateKey, ScriptHash, Time, Transaction, TransactionBody, TransactionHash, TxOut, mainnet } from "@evolution-sdk/evolution";
import type { ContractRelease, PublicUTxO } from "@aggro/api";
import type { Listing, TxIntent } from "@aggro/types";
import { afterAll, beforeAll, describe, expect, it, vi } from "vitest";
import deployment from "../test-fixtures/wayup-deployment.json";
import witnesses from "../test-fixtures/wayup-mainnet-witnesses.json";
import protocol from "../test-fixtures/mainnet-protocol-2026-10-14.json";
import releases from "../test-fixtures/releases.json";
import { createForeignGoHarness } from "../test-fixtures/foreign-browser-harness.ts";
import { approvedReleases } from "./approved-release.ts";
import { buildUnsignedTx } from "./build-tx.ts";
import { transactionRedeemers, datumWitnessPreimages, walletWitnessFormat } from "./datum-witness.ts";
import { hexToBytes } from "./hex.ts";
import { plutusAddress } from "./jpg-market.ts";
import { makePublicChainClient, type PublicAPI } from "./public-provider.ts";
import { registryDatum, parseAskDatum } from "./plutus-data.ts";
import { addressFromPaymentStake, scriptAddressFromHash } from "./scripts.ts";
import { WAYUP_HASH, WAYUP_FEE_ADDRESS, decodeWayupDatum } from "./wayup-market.ts";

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
  if (action === "migrate") rows.push({ txHash: "dd".repeat(32), index: 0, address: releases.mainnet.scripts.registry.address, lovelace: "3000000", assets: [{ unit: releases.mainnet.scripts.registry.hash + sourcePolicy, quantity: "1" }], datumType: "inline", datum: Data.toCBORHex(registryDatum({ policyId: sourcePolicy, ownerVkh: "55".repeat(28), ownerStake: "66".repeat(28), royaltyBps: 500n, metadataHash: "99".repeat(32) })) });
  const intent: TxIntent = { kind: action, chain: "cardano", venue: "wayup", description: "Candidate Wayup acceptance proof", aggroService: action !== "unlist", payouts: action !== "unlist" ? [{ address: releases.mainnet.serviceAddress, lovelace: "5000000", label: "Aggro service fee" }] : [], notes: [], build: action === "migrate" ? { action, listing } : { action, listings: [listing] } };
  return { action, authority, rows, source, intent, listing, rawDatum, sourceUnit, decoded, inline };
}

function fixture(env: ReturnType<typeof environment>, intent: TxIntent, built?: { cbor: string; hash: string }) {
  const seeds = env.action !== "buy" && env.authority === "stake" ? [paymentSeed, stakeSeed] : [paymentSeed];
  return { release: releases.mainnet, request: { cbor: built?.cbor ?? "", bodyHash: built?.hash ?? "", intent, wallet: { changeAddress: wallet, addresses: [wallet] } }, rows: env.rows, protocol, tip: Number(Time.unixTimeToSlot(BigInt(Date.now()), mainnet.slotConfig)), seeds: seeds.map(seed => Buffer.from(seed, "hex").toString("base64")) };
}
function marker<T>(output: string, prefix: string): T {
  const line = output.split("\n").find(line => line.startsWith(prefix));
  if (!line) throw new Error(output);
  return JSON.parse(line.slice(prefix.length)) as T;
}
let harness: ReturnType<typeof createForeignGoHarness>;
const previousRelease = approvedReleases.mainnet;
beforeAll(() => { approvedReleases.mainnet = releases.mainnet as ContractRelease; harness = createForeignGoHarness({}); });
afterAll(() => { harness?.cleanup(); approvedReleases.mainnet = previousRelease; vi.useRealTimers(); });

async function build(action: Action, authority: "stake" | "payment" = "stake", historical = false, emptyName = false, inline = false) {
  vi.useFakeTimers({ toFake: ["Date"] }); vi.setSystemTime(new Date("2026-10-21T00:00:00Z"));
  const env = environment(action, authority, historical, emptyName, inline);
  const prepared = marker<TxIntent>(await harness.run(fixture(env, env.intent), "TestBrowserForeignPreparedFixture"), "PREPARED_INTENT:");
  const evaluations: string[] = [];
  const api = {
    protocol: async () => protocol,
    chainContext: async () => ({ network: "mainnet", slot: Time.unixTimeToSlot(BigInt(Date.now()), mainnet.slotConfig).toString(), blockSlot: Time.unixTimeToSlot(BigInt(Date.now()), mainnet.slotConfig).toString(), unixTimeMs: Date.now().toString() }),
    script: async () => ({ cbor: deployment.cbor, language: "PlutusV2" as const }),
    datum: async ({ path }: { path: { hash: string } }) => { if (path.hash !== env.source.datumHash) throw new Error("Unknown Wayup datum"); return { cbor: env.rawDatum }; },
    utxos: async (input: { body: { address?: string; addresses?: string[]; unit?: string; refs?: Array<{ txHash: string; index: number }> } }) => env.rows.filter(row => input.body.addresses ? input.body.addresses.includes(row.address) : input.body.address ? row.address === input.body.address : input.body.unit ? row.assets.some(asset => asset.unit === input.body.unit) : input.body.refs?.some(ref => ref.txHash === row.txHash && ref.index === row.index)),
    evaluate: async (input: { body: { cbor: string } }) => { evaluations.push(input.body.cbor); return marker<Evaluation[]>(await harness.run({ cbor: input.body.cbor, rows: env.rows, protocol }, "TestBrowserScriptEvaluationFixture"), "SCRIPT_EVALUATION:"); },
  };
  const built = await buildUnsignedTx({ intent: prepared, wallet: { changeAddress: wallet, addresses: [wallet] }, client: makePublicChainClient(api as unknown as PublicAPI, "mainnet"), network: "mainnet" });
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
  if (!inline) expect(datumWitnessPreimages(built.cbor)).toContain(env.rawDatum);
  expect(await harness.run(fixture(env, prepared, built), "TestBrowserProducedTransactionFixture")).toContain("PASS");
  return { env, prepared, built, tx };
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
        expect(Address.toBech32(delivered[0]!.address)).toBe(releases.mainnet.scripts.ask.address);
        const ask = delivered[0]!.datumOption;
        expect(ask?._tag === "InlineDatum" && parseAskDatum(ask.data)?.sellerVkh).toBe(paymentKey);
        expect(tx.body.requiredSigners?.map(key => KeyHash.toHex(key))).toContain(paymentKey);
        expect(Assets.lovelaceOf(delivered[0]!.assets)).toBeGreaterThanOrEqual(BigInt(env.source.lovelace));
      }
    }
    if (!historical && !emptyName && !inline) builtByAction.set(`${action}:${authority}`, result);
  }, 120_000);

  it("requires the actual stake owner signature rather than its seller payment key", async () => {
    const original = builtByAction.get("unlist:stake") ?? await build("unlist");
    const tx = new Transaction.Transaction({ ...original.tx, body: new TransactionBody.TransactionBody({ ...original.tx.body, requiredSigners: [KeyHash.fromHex(paymentKey)] }) });
    const cbor = Transaction.toCBORHexWithFormat(tx, walletWitnessFormat(original.built.cbor));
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
      const built = { cbor: Transaction.toCBORHexWithFormat(changed, walletWitnessFormat(original.built.cbor)), hash: TransactionHash.toHex(TransactionBody.toHash(changed.body)) };
      expect(datumWitnessPreimages(built.cbor)).toContain(env.rawDatum);
      await expect(harness.run(fixture(env, original.prepared, built), "TestBrowserProducedTransactionFixture")).rejects.toThrow();
      if (mutation.compiledRejects) await expect(harness.run({ cbor: built.cbor, rows: env.rows, protocol }, "TestBrowserScriptEvaluationFixture")).rejects.toThrow(/rejected/);
      else expect(await harness.run({ cbor: built.cbor, rows: env.rows, protocol }, "TestBrowserScriptEvaluationFixture")).toContain("SCRIPT_EVALUATION:");
    }
  }, 120_000);
});
