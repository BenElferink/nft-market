// @vitest-environment node
import { Address, Assets, Data, KeyHash, PrivateKey, Time, Transaction, TransactionBody, TransactionHash, TxOut, mainnet } from "@evolution-sdk/evolution";
import type { ProtocolParameters } from "@evolution-sdk/evolution/sdk/provider/Provider";
import { blake2b } from "@noble/hashes/blake2.js";
import type { ContractRelease, PublicUTxO } from "@aggro/api";
import type { Listing, Offer, TxIntent, Venue } from "@aggro/types";
import { afterAll, beforeAll, describe, expect, it, vi } from "vitest";

// Genesis candidate approval is test-local; Go receives a disposable catalog.
vi.mock("../../../backend/registry/market-profiles.json", async original => {
  const { default: catalog } = await original<{ default: typeof import("../../../backend/registry/market-profiles.json") }>();
  return { default: { ...catalog, profiles: catalog.profiles.map(profile => ["genesis-v1", "genesis-v2", "genesis-v4"].includes(profile.id) ? { ...profile, actions: { ...profile.actions, unlist: true } } : profile) } };
});
import deployments from "../test-fixtures/legacy-deployments.json";
import historical from "../test-fixtures/legacy-mainnet-witnesses.json";
import genesisDeployments from "../test-fixtures/genesis-remaining-deployments.json";
import genesisHistorical from "../test-fixtures/genesis-remaining-mainnet.json";
import protocol from "../test-fixtures/mainnet-protocol-2026-10-14.json";
import releases from "../test-fixtures/releases.json";
import { createForeignGoHarness } from "../test-fixtures/foreign-browser-harness.ts";
import { assertStagedBrowserRelisting } from "../test-fixtures/staged-browser-harness.ts";
import { approvedReleases } from "./approved-release.ts";
import { buildUnsignedTx } from "./build-tx.ts";
import { authenticateDatum, datumWitnessPreimages, serializeDatumTransaction, transactionRedeemers, withDatumWitnesses } from "./datum-witness.ts";
import { bytesToHex, hexToBytes } from "./hex.ts";
import { decodeCnftOrder } from "./cnft-protocol.ts";
import { classifyJpgOrder, parseJpgDatum } from "./jpg-market.ts";
import { decodeLegacyMarketDatum, legacyMarketAskPrice, type LegacyMarketProfile } from "./legacy-market.ts";
import { makePublicChainClient, type PublicAPI } from "./public-provider.ts";
import { addressFromPaymentStake, paymentKeyHashHex } from "./scripts.ts";
import { databaseBackedIntegrationEnabled } from "./integration-prerequisites.ts";

const ownerSeed = "11".repeat(32), activeSeed = "22".repeat(32);
const hasTestDatabase = databaseBackedIntegrationEnabled();
const syntheticOwner = KeyHash.toHex(KeyHash.fromPrivateKey(PrivateKey.fromHex(ownerSeed))), activeKey = KeyHash.toHex(KeyHash.fromPrivateKey(PrivateKey.fromHex(activeSeed)));
const venue = (profile: LegacyMarketProfile): Venue => profile.startsWith("jpg-") ? "jpg-v2" : profile.startsWith("cnft-") ? "cnftio" : profile.startsWith("flipr-") ? "flipr" : "genesishouse";
const hashDatum = (raw: string) => bytesToHex(blake2b(hexToBytes(raw), { dkLen: 32 }));
type Evaluation = { tag: "spend"; index: number; memory: string; cpu: string };
const c = (index: number, fields: Data.Data[]) => new Data.Constr({ index: BigInt(index), fields });

function environment(profile: LegacyMarketProfile, synthetic = false, hdWallet = false, assetFunding = false, jpgAsk = false) {
  const recorded = [...historical.witnesses, ...genesisHistorical.transactions].find(witness => witness.profile === profile)!;
  const originalOwner = decodeLegacyMarketDatum(recorded.datumCbor, profile)!.owner;
  let rawDatum = synthetic ? recorded.datumCbor.replaceAll(originalOwner, syntheticOwner) : recorded.datumCbor;
  const owner = synthetic ? syntheticOwner : originalOwner;
  const ownerAddress = addressFromPaymentStake(owner, "77".repeat(28), "mainnet"), changeAddress = hdWallet ? addressFromPaymentStake(activeKey, "88".repeat(28), "mainnet") : ownerAddress;
  const source: PublicUTxO = { ...recorded.source, assets: recorded.source.assets.map(asset => ({ ...asset })), txHash: "cc".repeat(32), datumType: "hash", datum: rawDatum, datumHash: hashDatum(rawDatum) };
  if (jpgAsk) {
    const datum = Data.fromCBORHex(rawDatum) as Data.Constr, payouts = datum.fields[1] as Data.Constr[], last = payouts.at(-1)!;
    const expected = new Map<Data.Data, Data.Data>([[new Uint8Array(), c(0, [0n, new Map<Data.Data, Data.Data>([[new Uint8Array(), 93_000_000n]])])]]);
    const newPayouts = [...payouts.slice(0, -1), c(0, [last.fields[0]!, expected])];
    rawDatum = Data.toCBORHex(c(0, [datum.fields[0]!, newPayouts]));
    source.datum = rawDatum; source.datumHash = hashDatum(rawDatum); source.lovelace = "2000000"; source.assets = [{ unit: "ab".repeat(28) + "41", quantity: "1" }];
  }
  const isOffer = profile === "jpg-legacy-offers" && !jpgAsk;
  const action = isOffer ? "cancel-offer" as const : "unlist" as const;
  const rows: PublicUTxO[] = [source,
    { txHash: "aa".repeat(32), index: 0, address: ownerAddress, lovelace: "500000000", assets: assetFunding ? [{ unit: "ee".repeat(28) + "dead", quantity: "17" }] : [] },
    { txHash: "bb".repeat(32), index: 0, address: ownerAddress, lovelace: "50000000", assets: [] },
    { txHash: "dd".repeat(32), index: 0, address: ownerAddress, lovelace: "10000000000", assets: [], datumType: "inline", datum: Data.toCBORHex(0n) },
  ];
  const common = { id: "legacy-order", chain: "cardano" as const, venue: venue(profile), marketProfile: profile, marketAddress: source.address, marketOwnerKey: owner, utxo: { txHash: source.txHash, index: source.index } };
  let intent: TxIntent;
  if (isOffer) {
    const parsed = parseJpgDatum(Data.fromCBORHex(rawDatum), "jpg-v2-swap", "mainnet")!, order = classifyJpgOrder(parsed, Assets.fromLovelace(BigInt(source.lovelace)));
    if (!order || order.kind !== "offer") throw new Error("Legacy witness does not represent an offer");
    const offeror = parsed.payouts.find(payout => paymentKeyHashHex(payout.address) === owner)!.address;
    const offer: Offer = { ...common, offeror, policyId: order.target.policyId, kind: order.target.kind, ...(order.target.kind === "asset" ? { assetName: order.target.assetName } : {}), amountLovelace: order.amount.toString() };
    intent = { kind: action, chain: "cardano", venue: common.venue, description: "Legacy owner recovery", aggroService: false, payouts: [], notes: [], build: { action: "cancel-offer", offer } };
  } else {
    const cnft = profile === "cnft-v3-direct" ? decodeCnftOrder({ profile, sourceAddress: source.address, datumType: "hash", datumCbor: rawDatum, datumHash: source.datumHash!, inputLovelace: BigInt(source.lovelace), inputAssets: source.assets, network: "mainnet" }) : undefined;
    const asset = (cnft ? source.assets.find(asset => asset.unit === cnft.unit) : source.assets[0])!, price = cnft?.price ?? legacyMarketAskPrice(Data.fromCBORHex(rawDatum), profile, source.assets);
    if (price === null) throw new Error("Legacy witness does not represent an ADA ask");
    const seller = profile === "jpg-legacy-offers" ? parseJpgDatum(Data.fromCBORHex(rawDatum), "jpg-v2-swap", "mainnet")!.payouts.find(payout => paymentKeyHashHex(payout.address) === owner)!.address : addressFromPaymentStake(owner, null, "mainnet");
    const listing: Listing = { ...common, ...(cnft?.recoveryOnly ? { recoveryOnly: true } : {}), ...(cnft?.priceAssets?.length ? { priceAssets: cnft.priceAssets } : {}), seller, priceLovelace: price.toString(), name: "Legacy NFT", image: "", asset: { policyId: asset.unit.slice(0, 56), assetName: asset.unit.slice(56), unit: asset.unit, quantity: "1" }, collectionPolicyId: asset.unit.slice(0, 56) };
    intent = { kind: action, chain: "cardano", venue: common.venue, description: "Legacy owner recovery", aggroService: false, payouts: [], notes: [], build: { action: "unlist", listings: [listing] } };
  }
  return { profile, source, rows, intent, rawDatum, owner, ownerAddress, changeAddress, synthetic, wallet: { changeAddress, addresses: [...new Set([changeAddress, ownerAddress])] } };
}
type Environment = ReturnType<typeof environment>;
function fixture(env: Environment, intent: TxIntent, built?: { cbor: string; hash: string }) {
  return { release: releases.mainnet, request: { cbor: built?.cbor ?? "", bodyHash: built?.hash ?? "", intent, wallet: env.wallet }, rows: env.rows, protocol, tip: Number(Time.unixTimeToSlot(BigInt(Date.now()), mainnet.slotConfig)), seed: Buffer.from(ownerSeed, "hex").toString("base64") };
}
function marker<T>(output: string, prefix: string): T {
  const line = output.split("\n").find(line => line.startsWith(prefix)); if (!line) throw new Error(output);
  return JSON.parse(line.slice(prefix.length)) as T;
}
let harness: ReturnType<typeof createForeignGoHarness>;
const previousRelease = approvedReleases.mainnet;
beforeAll(() => {
  approvedReleases.mainnet = releases.mainnet as ContractRelease;
  harness = createForeignGoHarness({ "genesis-v1": ["unlist"], "genesis-v2": ["unlist"], "genesis-v4": ["unlist"] });
});
afterAll(() => { harness?.cleanup(); approvedReleases.mainnet = previousRelease; vi.useRealTimers(); });

function apiFor(env: Environment, evaluated: string[]) {
  return {
    protocol: async () => protocol,
    chainContext: async () => ({ network: "mainnet", slot: Time.unixTimeToSlot(BigInt(Date.now()), mainnet.slotConfig).toString(), blockSlot: Time.unixTimeToSlot(BigInt(Date.now()), mainnet.slotConfig).toString(), unixTimeMs: Date.now().toString() }),
    script: async () => ({ cbor: [...deployments.profiles, ...genesisDeployments.profiles].find(profile => profile.id === env.profile)!.cbor, language: "PlutusV1" as const }),
    datum: async ({ path }: { path: { hash: string } }) => { if (path.hash !== env.source.datumHash) throw new Error("Unknown legacy datum"); return { cbor: env.rawDatum }; },
    utxos: async (input: { body: { address?: string; addresses?: string[]; unit?: string; refs?: Array<{ txHash: string; index: number }> } }) => env.rows.filter(row => input.body.addresses ? input.body.addresses.includes(row.address) : input.body.address ? row.address === input.body.address : input.body.unit ? row.assets.some(asset => asset.unit === input.body.unit) : input.body.refs?.some(ref => ref.txHash === row.txHash && ref.index === row.index)),
    evaluate: async (input: { body: { cbor: string } }) => { evaluated.push(input.body.cbor); return marker<Evaluation[]>(await harness.run({ cbor: input.body.cbor, rows: env.rows, protocol }, "TestBrowserScriptEvaluationFixture"), "SCRIPT_EVALUATION:"); },
  };
}
async function build(env: Environment) {
  vi.useFakeTimers({ toFake: ["Date"] }); vi.setSystemTime(new Date("2026-10-21T00:00:00Z"));
  const prepared = marker<TxIntent>(await harness.run(fixture(env, env.intent), "TestBrowserForeignPreparedFixture"), "PREPARED_INTENT:");
  const evaluated: string[] = [], api = apiFor(env, evaluated);
  const built = await buildUnsignedTx({ intent: prepared, wallet: env.wallet, client: makePublicChainClient(api as unknown as PublicAPI, "mainnet"), network: "mainnet" }), tx = Transaction.fromCBORHex(built.cbor);
  expect(evaluated.at(-1)).toBe(built.cbor);
  expect(datumWitnessPreimages(built.cbor)).toEqual([env.rawDatum]);
  expect(tx.body.requiredSigners?.map(key => KeyHash.toHex(key))).toEqual([env.owner]);
  expect(tx.body.referenceInputs?.length ?? 0).toBe(0);
  expect([...tx.body.outputs, ...(tx.body.collateralReturn ? [tx.body.collateralReturn] : [])].some(output => output.datumOption?._tag === "InlineDatum")).toBe(false);
  expect(tx.body.inputs.some(input => TransactionHash.toHex(input.transactionId) === "dd".repeat(32))).toBe(false);
  expect(tx.body.collateralInputs?.some(input => TransactionHash.toHex(input.transactionId) === "dd".repeat(32))).toBe(false);
  expect(TransactionHash.toHex(TransactionBody.toHash(tx.body))).toBe(built.hash);
  const refund = tx.body.outputs[0]!;
  expect(Address.toBech32(refund.address)).toBe(env.ownerAddress);
  expect(Assets.lovelaceOf(refund.assets)).toBeGreaterThanOrEqual(BigInt(env.source.lovelace));
  for (const asset of env.source.assets) expect(Assets.getByUnit(refund.assets, asset.unit)).toBe(BigInt(asset.quantity));
  const measured = await api.evaluate({ body: { cbor: built.cbor } });
  expect(measured).toHaveLength(1);
  expect(measured[0]!.memory).not.toBe("0");
  const budget = transactionRedeemers(tx)[0]!;
  expect(budget.exUnits.mem).toBeGreaterThanOrEqual(BigInt(measured[0]!.memory));
  expect(budget.exUnits.steps).toBeGreaterThanOrEqual(BigInt(measured[0]!.cpu));
  expect(built.cbor.length / 2).toBeLessThan(protocol.maxTxSize);
  expect(await harness.run(fixture(env, prepared, built), "TestBrowserLegacyUnsignedValidationFixture")).toContain("LEGACY_UNSIGNED_VALIDATED:");
  if (env.synthetic) expect(await harness.run(fixture(env, prepared, built), "TestBrowserProducedTransactionFixture")).toContain("PASS");
  return { env, prepared, built, tx };
}

describe("deployed Plutus V1 recovery through browser, exact evaluation and independent Go rules", () => {
  for (const deployment of [...deployments.profiles, ...genesisDeployments.profiles]) {
    it(`${deployment.id} preserves the original recorded mainnet datum in final unsigned CBOR`, async () => { await build(environment(deployment.id as LegacyMarketProfile)); }, 180_000);
    it(`${deployment.id} validates synthetic owner signatures and the private submission path`, async () => { await build(environment(deployment.id as LegacyMarketProfile, true)); }, 180_000);
    it.skipIf(!hasTestDatabase)(`${deployment.id} confirms recovery then separately quotes, builds, signs and submits an exact-source Aggro listing`, async () => {
      const profile = deployment.id as LegacyMarketProfile;
      const result = await build(environment(profile, true, false, false, profile === "jpg-legacy-offers"));
      if (result.prepared.build?.action !== "unlist") throw new Error("Staged relisting requires an ask recovery.");
      await assertStagedBrowserRelisting({ harness, recovery: result.built, listing: result.prepared.build.listings[0]!, rows: result.env.rows, wallet: result.env.wallet, release: releases.mainnet as ContractRelease, protocol, seed: ownerSeed });
    }, 180_000);
  }
  it("recovers to the matching HD owner address while the active change payment key differs", async () => { await build(environment("jpg-legacy-buysell", true, true)); }, 180_000);
  it("consumes a CNFT owner funding input and preserves every accompanying wallet asset", async () => {
    const result = await build(environment("cnft-v2", true, false, true));
    expect(result.tx.body.inputs.some(input => TransactionHash.toHex(input.transactionId) === "aa".repeat(32))).toBe(true);
    expect(result.tx.body.outputs.reduce((sum, output) => sum + Assets.getByUnit(output.assets, "ee".repeat(28) + "dead"), 0n)).toBe(17n);
  }, 180_000);
  it("cancels an existing ask in the legacy JPG Offers deployment", async () => { await build(environment("jpg-legacy-offers", true, false, false, true)); }, 180_000);
  it.each(["jpg-legacy-buysell", "genesis-v1", "genesis-v2", "genesis-v4"] as const)("rejects changed %s refunds and additional authority even when owner cancellation itself is permissive", async profile => {
    const result = await build(environment(profile, true));
    const p = { ...protocol, keyDeposit: 0n, poolDeposit: 0n, drepDeposit: 0n, govActionDeposit: 0n, maxTxExMem: BigInt(protocol.maxTxExMem), maxTxExSteps: BigInt(protocol.maxTxExSteps), coinsPerUtxoByte: BigInt(protocol.coinsPerUtxoByte) } satisfies ProtocolParameters;
    const first = result.tx.body.outputs[0]!;
    const changed = new Transaction.Transaction({ ...result.tx, body: new TransactionBody.TransactionBody({ ...result.tx.body, outputs: [new TxOut.TransactionOutput({ ...first, address: Address.fromBech32(addressFromPaymentStake(activeKey, null, "mainnet")) }), ...result.tx.body.outputs.slice(1)] }) });
    const mutated = withDatumWitnesses(changed, [authenticateDatum(result.env.rawDatum, result.env.source.datumHash!)], p), cbor = serializeDatumTransaction(mutated), hash = TransactionHash.toHex(TransactionBody.toHash(mutated.body));
    expect(await harness.run({ cbor, rows: result.env.rows, protocol }, "TestBrowserScriptEvaluationFixture")).toContain("SCRIPT_EVALUATION:");
    await expect(harness.run(fixture(result.env, result.prepared, { cbor, hash }), "TestBrowserLegacyUnsignedValidationFixture")).rejects.toThrow();
    const extraSigner = new Transaction.Transaction({ ...result.tx, body: new TransactionBody.TransactionBody({ ...result.tx.body, requiredSigners: [...result.tx.body.requiredSigners!, KeyHash.fromHex(activeKey)] }) });
    const signerCbor = serializeDatumTransaction(withDatumWitnesses(extraSigner, [authenticateDatum(result.env.rawDatum, result.env.source.datumHash!)], p));
    await expect(harness.run(fixture(result.env, result.prepared, { cbor: signerCbor, hash: TransactionHash.toHex(TransactionBody.toHash(extraSigner.body)) }), "TestBrowserLegacyUnsignedValidationFixture")).rejects.toThrow(/one owner signer|recovery|signer/i);
  }, 180_000);
  it("keeps purchases on incompatible fee releases and atomic migration closed", async () => {
    const env = environment("jpg-legacy-buysell", true), intent = env.intent;
    if (intent.build?.action !== "unlist") throw new Error("Expected ask fixture");
    for (const action of ["buy", "migrate"] as const) {
      const changed: TxIntent = { ...intent, kind: action, aggroService: true, build: action === "buy" ? { action, listings: intent.build.listings } : { action, listing: intent.build.listings[0]! } };
      await expect(harness.run(fixture(env, changed), "TestBrowserForeignPreparedFixture")).rejects.toThrow(/disabled|staged|verified|capability|action|recovery|private fee authorization/i);
    }
  }, 180_000);
});
