// @vitest-environment node
import { Address, Assets, Data, DatumHash, InlineDatum, KeyHash, PrivateKey, ScriptHash, Time, Transaction, TransactionBody, TransactionHash, TxOut, mainnet } from "@evolution-sdk/evolution";
import type { ContractRelease, PublicUTxO } from "@aggro/api";
import type { Listing, TxIntent } from "@aggro/types";
import { afterAll, beforeAll, describe, expect, it, vi } from "vitest";
import jpgDeployments from "../test-fixtures/jpg-deployments.json";
import wayupDeployment from "../test-fixtures/wayup-deployment.json";
import protocol from "../test-fixtures/mainnet-protocol-2026-10-14.json";
import releases from "../test-fixtures/releases.json";
import { createForeignGoHarness } from "../test-fixtures/foreign-browser-harness.ts";
import { approvedReleases } from "./approved-release.ts";
import { buildUnsignedTx } from "./build-tx.ts";
import { makePublicChainClient, type PublicAPI } from "./public-provider.ts";
import { askDatum, registryDatum } from "./plutus-data.ts";
import { addressFromPaymentStake, scriptAddressFromHash } from "./scripts.ts";
import { plutusAddress } from "./jpg-market.ts";
import { WAYUP_HASH } from "./wayup-market.ts";
import { hexToBytes } from "./hex.ts";
import { aggroServiceFee, applyFeeQuote, type FeeQuote } from "./fees.ts";
import { datumWitnessPreimages, transactionRedeemers, walletWitnessFormat } from "./datum-witness.ts";
import { escrowContribution, intentSettlementAmounts } from "./intents.ts";
import { compileRelease } from "./release-cli.ts";
import { databaseBackedIntegrationEnabled } from "./integration-prerequisites.ts";

type Profile = "aggro" | "jpg-v3-ask" | "wayup-ask";
type Action = "buy" | "unlist";
type Evaluation = { tag: "spend"; index: number; memory: string; cpu: string };
const paymentSeed = "11".repeat(32), stakeSeed = "22".repeat(32);
const paymentKey = KeyHash.toHex(KeyHash.fromPrivateKey(PrivateKey.fromHex(paymentSeed))), stakeKey = KeyHash.toHex(KeyHash.fromPrivateKey(PrivateKey.fromHex(stakeSeed)));
const wallet = addressFromPaymentStake(paymentKey, stakeKey, "mainnet"), seller = addressFromPaymentStake("33".repeat(28), "44".repeat(28), "mainnet"), royalty = addressFromPaymentStake("55".repeat(28), "66".repeat(28), "mainnet");
const c = (index: number, fields: Data.Data[]) => new Data.Constr({ index: BigInt(index), fields });
const jpg = jpgDeployments.profiles.find(profile => profile.id === "jpg-v3-ask")!;
const program = new Map([[jpg.paymentHash, jpg.cbor], [WAYUP_HASH, wayupDeployment.cbor]]);
const groups = [["aggro", "jpg-v3-ask"], ["aggro", "wayup-ask"], ["jpg-v3-ask", "wayup-ask"], ["aggro", "jpg-v3-ask", "wayup-ask"]];
let harness: ReturnType<typeof createForeignGoHarness>;
const previousRelease = approvedReleases.mainnet;
beforeAll(() => {
  approvedReleases.mainnet = releases.mainnet as ContractRelease;
  harness = createForeignGoHarness({});
});
afterAll(() => { harness?.cleanup(); approvedReleases.mainnet = previousRelease; vi.useRealTimers(); });

function environment(profiles: Profile[], action: Action, options: { distinct?: boolean; inline?: boolean; zeroRoyalty?: boolean; emptyName?: boolean; release?: ContractRelease } = {}) {
  const release = options.release ?? releases.mainnet;
  const rows: PublicUTxO[] = [{ txHash: "aa".repeat(32), index: 0, address: wallet, lovelace: "5000000000", assets: [] }, { txHash: "bb".repeat(32), index: 0, address: wallet, lovelace: "50000000", assets: [] }];
  const listings: Listing[] = [], registries = new Set<string>();
  for (const [index, profile] of profiles.entries()) {
    const policy = (options.distinct ? (0x70 + index).toString(16) : "ab").repeat(28), name = options.emptyName && index === 0 ? "" : index.toString(16).padStart(2, "0"), unit = policy + name;
    const owner = action === "unlist" ? profile === "wayup-ask" ? stakeKey : paymentKey : "33".repeat(28), payoutAddress = action === "unlist" ? profile === "wayup-ask" ? addressFromPaymentStake("77".repeat(28), stakeKey, "mainnet") : wallet : seller;
    const datum = profile === "aggro" ? askDatum({ sellerVkh: owner, stakeHex: action === "unlist" ? stakeKey : "44".repeat(28), policyId: policy, assetName: name, price: 100_000_000n, maxRoyaltyBps: 500n }) : c(0, [[c(0, [plutusAddress(royalty), 5_000_000n]), c(0, [plutusAddress(payoutAddress), 93_000_000n])], hexToBytes(owner)]);
    const address = profile === "aggro" ? release.scripts.ask!.address! : scriptAddressFromHash(ScriptHash.fromHex(profile === "jpg-v3-ask" ? jpg.paymentHash : WAYUP_HASH), "mainnet");
    const source: PublicUTxO = { txHash: "cc".repeat(32), index, address, lovelace: "3000000", assets: [{ unit, quantity: "1" }], datumType: profile === "aggro" || options.inline ? "inline" : "hash", datum: Data.toCBORHex(datum), ...(profile !== "aggro" && !options.inline ? { datumHash: DatumHash.toHex(Data.toDatumHash(datum)) } : {}) };
    rows.push(source);
    listings.push({ id: `source-${index}`, chain: "cardano", venue: profile === "aggro" ? "aggro" : profile === "jpg-v3-ask" ? "jpg-v3" : "wayup", ...(profile === "aggro" ? {} : { marketProfile: profile, marketAddress: address, marketOwnerKey: owner }), utxo: { txHash: source.txHash, index }, seller: payoutAddress, priceLovelace: "100000000", name: `NFT ${index}`, image: "", asset: { policyId: policy, assetName: name, unit, quantity: "1" }, collectionPolicyId: policy });
    if (profile === "aggro" && action === "buy" && !registries.has(policy)) {
      registries.add(policy);
      rows.push({ txHash: "dd".repeat(32), index, address: release.scripts.registry!.address!, lovelace: "3000000", assets: [{ unit: release.scripts.registry!.hash + policy, quantity: "1" }], datumType: "inline", datum: Data.toCBORHex(registryDatum({ policyId: policy, ownerVkh: "55".repeat(28), ownerStake: "66".repeat(28), royaltyBps: options.zeroRoyalty ? 0n : 500n, metadataHash: "99".repeat(32) })) });
    }
  }
  const service = action === "buy" || profiles.includes("aggro");
  const intent: TxIntent = { kind: action, chain: "cardano", venue: listings[0]!.venue, description: "Reviewed atomic mixed-venue transaction", aggroService: service, payouts: service ? [{ address: release.serviceAddress, lovelace: aggroServiceFee(profiles.length).toString(), label: "Aggro service fee", side: "debit" }] : [], notes: [], build: { action, listings } };
  return { profiles, action, rows, listings, intent, release: release as ContractRelease };
}
type Environment = ReturnType<typeof environment>;
function fixture(env: Environment, intent: TxIntent, built?: { cbor: string; hash: string }) {
  return { release: env.release, request: { cbor: built?.cbor ?? "", bodyHash: built?.hash ?? "", intent, wallet: { changeAddress: wallet, addresses: [wallet] } }, rows: env.rows, protocol, tip: Number(Time.unixTimeToSlot(BigInt(Date.now()), mainnet.slotConfig)), seeds: (env.action === "unlist" && env.profiles.includes("wayup-ask") ? [paymentSeed, stakeSeed] : [paymentSeed]).map(seed => Buffer.from(seed, "hex").toString("base64")) };
}
function marker<T>(output: string, prefix: string): T { const line = output.split("\n").find(line => line.startsWith(prefix)); if (!line) throw new Error(output); return JSON.parse(line.slice(prefix.length)) as T; }

async function build(env: Environment) {
  vi.useFakeTimers({ toFake: ["Date"] }); vi.setSystemTime(new Date("2026-10-21T00:00:00Z"));
  approvedReleases.mainnet = env.release;
  const evaluated: string[] = [];
  const api = {
    protocol: async () => protocol,
    chainContext: async () => ({ network: "mainnet", slot: Time.unixTimeToSlot(BigInt(Date.now()), mainnet.slotConfig).toString(), blockSlot: Time.unixTimeToSlot(BigInt(Date.now()), mainnet.slotConfig).toString(), unixTimeMs: Date.now().toString() }),
    utxos: async ({ body }: { body: { address?: string; addresses?: string[]; unit?: string; refs?: Array<{ txHash: string; index: number }> } }) => env.rows.filter(row => body.addresses ? body.addresses.includes(row.address) : body.address ? body.address === row.address : body.unit ? row.assets.some(asset => asset.unit === body.unit) : body.refs?.some(ref => ref.txHash === row.txHash && ref.index === row.index)),
    datum: async ({ path }: { path: { hash: string } }) => { const source = env.rows.find(row => row.datumHash === path.hash); if (!source) throw new Error("Unknown mixed datum"); return { cbor: source.datum }; },
    script: async ({ path }: { path: { hash: string } }) => { const cbor = program.get(path.hash); if (!cbor) throw new Error("Unknown mixed program"); return { language: "PlutusV2" as const, cbor }; },
    evaluate: async ({ body }: { body: { cbor: string } }) => { evaluated.push(body.cbor); return marker<Evaluation[]>(await harness.run({ cbor: body.cbor, rows: env.rows, protocol }, "TestBrowserScriptEvaluationFixture"), "SCRIPT_EVALUATION:"); },
  };
  const client = makePublicChainClient(api as unknown as PublicAPI, "mainnet");
  const prepared = marker<TxIntent>(await harness.run(fixture(env, env.intent), "TestBrowserForeignPreparedFixture"), "PREPARED_INTENT:");
  const slot = Time.unixTimeToSlot(BigInt(Date.now()), mainnet.slotConfig);
  const quote: FeeQuote | undefined = env.release.serviceFeeVersion === "holder-v1" ? { id: "private-mixed-display-quote", programId: "browser-program", network: "mainnet", releaseId: env.release.id, changeAddress: wallet, action: env.action, assetCount: env.profiles.length, confirmedCount: 0, tier: 0, serviceLovelace: aggroServiceFee(env.profiles.length).toString(), feeAuthorizationKeyHash: env.release.feeAuthorizationKeyHash, identityVerified: false, expiresAt: new Date(Date.now() + 300_000).toISOString(), expiresAtSlot: (slot + 300n).toString() } : undefined;
  const intent = quote ? applyFeeQuote(prepared, quote) : prepared;
  const built = await buildUnsignedTx({ intent, wallet: { changeAddress: wallet, addresses: [wallet] }, network: "mainnet", client });
  expect(evaluated.at(-1) === built.cbor, "Evaluation must use the exact final returned CBOR").toBe(true);
  const tx = Transaction.fromCBORHex(built.cbor), measured = await api.evaluate({ body: { cbor: built.cbor } });
  expect(measured).toHaveLength(env.profiles.length);
  expect(TransactionHash.toHex(TransactionBody.toHash(tx.body))).toBe(built.hash);
  for (const result of measured) {
    const budget = transactionRedeemers(tx).find(value => value.tag === result.tag && value.index === BigInt(result.index));
    expect(budget?.exUnits.mem).toBeGreaterThanOrEqual(BigInt(result.memory)); expect(budget?.exUnits.steps).toBeGreaterThanOrEqual(BigInt(result.cpu));
  }
  for (const source of env.rows.filter(row => row.datumType === "hash")) expect(datumWitnessPreimages(built.cbor)).toContain(source.datum);
  expect(tx.body.outputs.filter(out => out.datumOption?._tag === "InlineDatum" && out.datumOption.data instanceof Data.Constr && out.datumOption.data.index === 2n)).toHaveLength(intent.aggroService ? 1 : 0);
  for (const listing of env.listings) {
    const outputs = tx.body.outputs.filter(out => Assets.getByUnit(out.assets, listing.asset.unit) === 1n);
    expect(outputs).toHaveLength(1); expect(Address.toBech32(outputs[0]!.address)).toBe(wallet);
  }
  if (env.action === "buy") {
    expect(escrowContribution(intent)).toBe(3_000_000n * BigInt(env.profiles.length));
    expect(intentSettlementAmounts(intent).nftDeposit).toBe(2_000_000n * BigInt(env.profiles.length));
  }
  const output = await harness.run({ ...fixture(env, intent, built), ...(quote ? { loyalty: true } : {}) }, "TestBrowserProducedTransactionFixture");
  expect(output).toContain("PASS");
  if (quote) expect(tx.body.requiredSigners?.map(key => KeyHash.toHex(key))).toContain(env.release.feeAuthorizationKeyHash);
  return { env, intent, built, tx, client };
}
type Built = Awaited<ReturnType<typeof build>>;
const completed = new Map<string, Built>();
function permutations<T>(items: T[]): T[][] { return items.length ? items.flatMap((item, index) => permutations(items.filter((_, i) => i !== index)).map(rest => [item, ...rest])) : [[]]; }

describe("production atomic mixed admission, deployed programs and independent Go validation", () => {
  for (const group of groups) for (const profiles of permutations(group as Profile[])) for (const action of ["buy", "unlist"] as const) it(`${action}: ${profiles.join(" + ")}`, async () => {
    completed.set(`${action}:${profiles.join(",")}`, await build(environment(profiles, action)));
  }, 180_000);

  it.each([
    ["aggro", ...Array<Profile>(9).fill("jpg-v3-ask")], [...Array<Profile>(9).fill("aggro"), "jpg-v3-ask"],
    [...Array<Profile>(9).fill("aggro"), "wayup-ask"], [...Array<Profile>(9).fill("jpg-v3-ask"), "wayup-ask"],
    [...Array<Profile>(8).fill("aggro"), "wayup-ask", "jpg-v3-ask"],
  ] as Profile[][])("executes the ten-order boundary %j", async (...profiles: Profile[]) => {
    const result = await build(environment(profiles, "buy", { distinct: true, emptyName: true }));
    expect(transactionRedeemers(result.tx)).toHaveLength(10);
  }, 180_000);

  it("preserves inline foreign sources with a zero-royalty Aggro output block", async () => {
    await build(environment(["aggro", "wayup-ask", "jpg-v3-ask"], "buy", { inline: true, zeroRoyalty: true }));
  }, 180_000);

  it("rejects changed mixed payments, tags, delivery and refunds even with conserved value", async () => {
    const original = completed.get("buy:aggro,jpg-v3-ask,wayup-ask") ?? await build(environment(["aggro", "jpg-v3-ask", "wayup-ask"], "buy"));
    const sourceUnits = original.env.listings.map(listing => listing.asset.unit);
    const mutations: Array<(outputs: TxOut.TransactionOutput[]) => void> = [
      outputs => { const index = outputs.findIndex(out => Address.toBech32(out.address) === seller && !out.datumOption); const out = outputs[index]!; outputs[index] = new TxOut.TransactionOutput({ ...out, assets: Assets.merge(out.assets, Assets.fromLovelace(-1n)) }); },
      outputs => { const index = outputs.findIndex(out => out.datumOption?._tag === "InlineDatum" && out.datumOption.data instanceof Uint8Array); const out = outputs[index]!; outputs[index] = new TxOut.TransactionOutput({ ...out, datumOption: new InlineDatum.InlineDatum({ data: new Uint8Array(32) }) }); },
      outputs => { const index = outputs.findIndex(out => Assets.getByUnit(out.assets, sourceUnits[2]!) === 1n); const out = outputs[index]!; outputs[index] = new TxOut.TransactionOutput({ ...out, address: Address.fromBech32(seller) }); },
      outputs => { const index = outputs.findIndex(out => Address.toBech32(out.address) === seller && !out.datumOption && Assets.lovelaceOf(out.assets) === 3_000_000n); const out = outputs[index]!; outputs[index] = new TxOut.TransactionOutput({ ...out, assets: Assets.merge(out.assets, Assets.fromLovelace(-1n)) }); },
      outputs => { const index = outputs.findIndex(out => out.datumOption?._tag === "InlineDatum" && out.datumOption.data instanceof Uint8Array); [outputs[index], outputs[index + 1]] = [outputs[index + 1]!, outputs[index]!]; },
    ];
    for (const [mutationIndex, mutate] of mutations.entries()) {
      const outputs = [...original.tx.body.outputs]; mutate(outputs);
      const difference = original.tx.body.outputs.reduce((sum, out) => sum + Assets.lovelaceOf(out.assets), 0n) - outputs.reduce((sum, out) => sum + Assets.lovelaceOf(out.assets), 0n);
      if (difference) { const index = outputs.findIndex(out => Address.toBech32(out.address) === wallet && !out.datumOption && Assets.getUnits(out.assets).every(unit => unit === "lovelace")); const change = outputs[index]!; outputs[index] = new TxOut.TransactionOutput({ ...change, assets: Assets.merge(change.assets, Assets.fromLovelace(difference)) }); }
      const changed = new Transaction.Transaction({ ...original.tx, body: new TransactionBody.TransactionBody({ ...original.tx.body, outputs }) });
      const built = { cbor: Transaction.toCBORHexWithFormat(changed, walletWitnessFormat(original.built.cbor)), hash: TransactionHash.toHex(TransactionBody.toHash(changed.body)) };
      await expect(harness.run(fixture(original.env, original.intent, built), "TestBrowserProducedTransactionFixture")).rejects.toThrow();
      if ([0, 1, 4].includes(mutationIndex)) await expect(harness.run({ cbor: built.cbor, rows: original.env.rows, protocol }, "TestBrowserScriptEvaluationFixture")).rejects.toThrow(/rejected/);
    }
  }, 180_000);

  it("requires every cancellation owner, including the Wayup stake signer", async () => {
    const original = completed.get("unlist:aggro,jpg-v3-ask,wayup-ask") ?? await build(environment(["aggro", "jpg-v3-ask", "wayup-ask"], "unlist"));
    const changed = new Transaction.Transaction({ ...original.tx, body: new TransactionBody.TransactionBody({ ...original.tx.body, requiredSigners: [KeyHash.fromHex(paymentKey)] }) });
    const cbor = Transaction.toCBORHexWithFormat(changed, walletWitnessFormat(original.built.cbor));
    await expect(harness.run({ cbor, rows: original.env.rows, protocol }, "TestBrowserScriptEvaluationFixture")).rejects.toThrow(/rejected/);
  }, 180_000);

  for (const action of ["buy", "unlist"] as const) it.skipIf(!databaseBackedIntegrationEnabled())(`authorizes a quoted holder-v1 mixed ${action} through the private DB and exact fee witness merge`, async () => {
    const authorizationKey = KeyHash.toHex(KeyHash.fromPrivateKey(PrivateKey.fromHex("79".repeat(32))));
    const release = compileRelease("mainnet", "01".repeat(32) + "#0", "private-mixed-holder-release", authorizationKey);
    const result = await build(environment(["aggro", "jpg-v3-ask", "wayup-ask"], action, { release }));
    expect(result.tx.body.mint).toBeUndefined();
    expect(result.tx.witnessSet.nativeScripts?.length ?? 0).toBe(0);
  }, 180_000);
});
