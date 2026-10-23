// @vitest-environment node
import { Address, Assets, Data, DatumHash, KeyHash, PrivateKey, Redeemer, Redeemers, ScriptHash, Time, Transaction, TransactionBody, TransactionHash, TransactionWitnessSet, TxOut, mainnet } from "@evolution-sdk/evolution";
import type { ContractRelease, PublicUTxO } from "@aggro/api";
import type { Listing, Offer, TxIntent } from "@aggro/types";
import { afterAll, beforeAll, describe, expect, it, vi } from "vitest";
import deployments from "../test-fixtures/jpg-deployments.json";
import protocol from "../test-fixtures/mainnet-protocol-2026-10-14.json";
import releases from "../test-fixtures/releases.json";
import { createForeignGoHarness } from "../test-fixtures/foreign-browser-harness.ts";
import { approvedReleases } from "./approved-release.ts";
import { buildUnsignedTx } from "./build-tx.ts";
import { decodeUTxO, makePublicChainClient, type PublicAPI } from "./public-provider.ts";
import { addressFromPaymentStake, scriptAddressFromHash } from "./scripts.ts";
import { hexToBytes } from "./hex.ts";
import { JPG_FEE_ADDRESS, classifyJpgOrder, parseJpgDatum, plutusAddress } from "./jpg-market.ts";
import { jpgPairProceedsTag } from "./jpg-pair-minimum.ts";
import { acceptOfferIntent, escrowContribution, intentSettlementAmounts } from "./intents.ts";
import { authenticateDatum, datumWitnessPreimages, serializeDatumTransaction, transactionRedeemers, walletWitnessFormat, withDatumWitnesses } from "./datum-witness.ts";

const seed = "11".repeat(32), owner = KeyHash.toHex(KeyHash.fromPrivateKey(PrivateKey.fromHex(seed)));
const wallet = addressFromPaymentStake(owner, "22".repeat(28), "mainnet"), sourceSeller = addressFromPaymentStake(owner, "77".repeat(28), "mainnet"), bidder = addressFromPaymentStake("33".repeat(28), "44".repeat(28), "mainnet"), royalty = addressFromPaymentStake("55".repeat(28), "66".repeat(28), "mainnet");
const deployment = deployments.profiles.find(profile => profile.id === "jpg-v2-swap")!, scriptAddress = scriptAddressFromHash(ScriptHash.fromHex(deployment.paymentHash), "mainnet");
const policy = "ab".repeat(28), c = (index: number, fields: Data.Data[]) => new Data.Constr({ index: BigInt(index), fields });
const expectedADA = (amount: bigint) => new Map<Data.Data, Data.Data>([[new Uint8Array(), c(0, [0n, new Map<Data.Data, Data.Data>([[new Uint8Array(), amount]])])]]);
let harness: ReturnType<typeof createForeignGoHarness>;
const previous = approvedReleases.mainnet;
beforeAll(() => { approvedReleases.mainnet = releases.mainnet as ContractRelease; harness = createForeignGoHarness({}); });
afterAll(() => { harness?.cleanup(); approvedReleases.mainnet = previous; vi.useRealTimers(); });
type Evaluation = { tag: "spend"; index: number; memory: string; cpu: string };

function environment(collection: boolean, reverse: boolean, emptyName = false) {
  const name = emptyName ? "" : "41", unit = policy + name;
  const nftTarget = new Map<Data.Data, Data.Data>([[hexToBytes(policy), c(0, [collection ? 1n : 0n, new Map<Data.Data, Data.Data>(collection ? [] : [[name ? hexToBytes(name) : new Uint8Array(), 1n]])])]]);
  const askDatum = c(0, [hexToBytes(owner), [c(0, [plutusAddress(JPG_FEE_ADDRESS), expectedADA(2_000_000n)]), c(0, [plutusAddress(sourceSeller), expectedADA(998_000_000n)])]]);
  const bidDatum = c(0, [hexToBytes("33".repeat(28)), [c(0, [plutusAddress(JPG_FEE_ADDRESS), expectedADA(2_000_000n)]), c(0, [plutusAddress(royalty), expectedADA(5_000_000n)]), c(0, [plutusAddress(bidder), nftTarget])]]);
  const source: PublicUTxO = { txHash: (reverse ? "ee" : "cc").repeat(32), index: 0, address: scriptAddress, lovelace: "4000000", assets: [{ unit, quantity: "1" }], datumType: "hash", datum: Data.toCBORHex(askDatum), datumHash: DatumHash.toHex(Data.toDatumHash(askDatum)) };
  const offerSource: PublicUTxO = { txHash: "dd".repeat(32), index: 0, address: scriptAddress, lovelace: "100000000", assets: [], datumType: "hash", datum: Data.toCBORHex(bidDatum), datumHash: DatumHash.toHex(Data.toDatumHash(bidDatum)) };
  const listing: Listing = { id: "source-ask", chain: "cardano", venue: "jpg-v2", marketProfile: "jpg-v2-swap", marketAddress: scriptAddress, utxo: { txHash: source.txHash, index: 0 }, seller: sourceSeller, priceLovelace: "1000000000", asset: { policyId: policy, assetName: name, unit, quantity: "1" }, collectionPolicyId: policy, name: "Owned listed NFT", image: "" };
  const offer: Offer = { id: "existing-offer", chain: "cardano", venue: "jpg-v2", marketProfile: "jpg-v2-swap", marketAddress: scriptAddress, utxo: { txHash: offerSource.txHash, index: 0 }, offeror: bidder, amountLovelace: "100000000", policyId: policy, kind: collection ? "collection" : "asset", ...(collection ? {} : { assetName: name }) };
  const rows: PublicUTxO[] = [source, offerSource, { txHash: "aa".repeat(32), index: 0, address: wallet, lovelace: "100000000", assets: [] }, { txHash: "bb".repeat(32), index: 0, address: wallet, lovelace: "5000000", assets: [] }];
  return { source, offerSource, listing, offer, rows, unit, intent: acceptOfferIntent(offer, { listing, assetUnit: unit, sellerAddress: sourceSeller }) };
}
type Environment = ReturnType<typeof environment>;
function fixture(env: Environment, intent: TxIntent, built?: { cbor: string; hash: string }) { return { release: releases.mainnet, request: { cbor: built?.cbor ?? "", bodyHash: built?.hash ?? "", intent, wallet: { changeAddress: wallet, addresses: [wallet] } }, rows: env.rows, protocol, tip: Number(Time.unixTimeToSlot(BigInt(Date.now()), mainnet.slotConfig)), seed: Buffer.from(seed, "hex").toString("base64") }; }
function marker<T>(output: string, prefix: string): T { const line = output.split("\n").find(line => line.startsWith(prefix)); if (!line) throw new Error(output); return JSON.parse(line.slice(prefix.length)) as T; }
async function build(env: Environment, prepare = true) {
  vi.useFakeTimers({ toFake: ["Date"] }); vi.setSystemTime(new Date("2026-10-21T00:00:00Z"));
  const intent = prepare ? marker<TxIntent>(await harness.run(fixture(env, env.intent), "TestBrowserForeignPreparedFixture"), "PREPARED_INTENT:") : env.intent;
  const evaluated: string[] = [];
  const api = {
    protocol: async () => protocol,
    chainContext: async () => ({ network: "mainnet", slot: Time.unixTimeToSlot(BigInt(Date.now()), mainnet.slotConfig).toString(), blockSlot: Time.unixTimeToSlot(BigInt(Date.now()), mainnet.slotConfig).toString(), unixTimeMs: Date.now().toString() }),
    utxos: async ({ body }: { body: { addresses?: string[]; address?: string; unit?: string; refs?: Array<{ txHash: string; index: number }> } }) => env.rows.filter(row => body.addresses ? body.addresses.includes(row.address) : body.address ? body.address === row.address : body.unit ? row.assets.some(asset => asset.unit === body.unit) : body.refs?.some(ref => ref.txHash === row.txHash && ref.index === row.index)),
    datum: async ({ path }: { path: { hash: string } }) => { const row = env.rows.find(row => row.datumHash === path.hash); if (!row) throw new Error("Unknown pair datum"); return { cbor: row.datum }; },
    script: async () => ({ language: "PlutusV2" as const, cbor: deployment.cbor }),
    evaluate: async ({ body }: { body: { cbor: string } }) => { evaluated.push(body.cbor); return marker<Evaluation[]>(await harness.run({ cbor: body.cbor, rows: env.rows, protocol }, "TestBrowserScriptEvaluationFixture"), "SCRIPT_EVALUATION:"); },
  };
  const client = makePublicChainClient(api as unknown as PublicAPI, "mainnet");
  const built = await buildUnsignedTx({ intent, wallet: { changeAddress: wallet, addresses: [wallet] }, network: "mainnet", client });
  const tx = Transaction.fromCBORHex(built.cbor);
  expect(evaluated.at(-1) === built.cbor, "Evaluation must use the exact final returned paired-offer CBOR").toBe(true);
  expect(transactionRedeemers(tx).map(value => (value.data as Data.Constr).index)).toEqual([1n, 1n]);
  expect(tx.body.requiredSigners?.map(key => KeyHash.toHex(key))).toEqual([owner]);
  expect(datumWitnessPreimages(built.cbor)).toContain(env.source.datum); expect(datumWitnessPreimages(built.cbor)).toContain(env.offerSource.datum);
  expect(escrowContribution(intent)).toBe(BigInt(env.offerSource.lovelace) + 4_000_000n);
  const rawSeller = BigInt(env.offerSource.lovelace) - 7_000_000n;
  expect(intentSettlementAmounts(intent).seller).toBe(rawSeller);
  const refund = tx.body.outputs.filter(out => Address.toBech32(out.address) === sourceSeller && Assets.lovelaceOf(out.assets) === 4_000_000n);
  const proceeds = tx.body.outputs.filter(out => Address.toBech32(out.address) === sourceSeller && Assets.lovelaceOf(out.assets) === (rawSeller < 1_000_000n ? 2_000_000n : rawSeller));
  expect(refund).toHaveLength(1); expect(proceeds).toHaveLength(1);
  const delivery = tx.body.outputs.filter(out => Assets.getByUnit(out.assets, env.unit) === 1n); expect(delivery).toHaveLength(1); expect(Address.toBech32(delivery[0]!.address)).toBe(bidder);
  expect(await harness.run(fixture(env, intent, built), "TestBrowserProducedTransactionFixture")).toContain("PASS");
  return { env, intent, built, tx, client };
}
type Built = Awaited<ReturnType<typeof build>>;
let original: Built | undefined;
describe("deployed same-script owned JPG V2 ask plus existing offer", () => {
  for (const collection of [false, true]) for (const reverse of [false, true]) it(`accepts ${collection ? "collection" : "exact"} offer with source ${reverse ? "after" : "before"} offer`, async () => { original = await build(environment(collection, reverse)); }, 180_000);
  it("preserves a valid empty native asset name", async () => { await build(environment(false, false, true)); }, 180_000);
  it("qualifies a normalized low residual with separate source-bound minimum funding", async () => {
    const env = environment(false, false);
    env.offerSource.lovelace = "7500000";
    env.offer.amountLovelace = env.offerSource.lovelace;
    const datum = parseJpgDatum(Data.fromCBORHex(env.offerSource.datum!), "jpg-v2-swap", "mainnet");
    if (!datum) throw new Error("Expected a valid existing offer datum");
    const order = classifyJpgOrder(datum, decodeUTxO(env.offerSource).assets);
    expect(order?.kind).toBe("offer");
    expect(order?.kind === "offer" && order.sellerLovelace).toBe(500_000n);
    const accepted = await build(env);
    expect(intentSettlementAmounts(accepted.intent).seller).toBe(500_000n);
    expect(accepted.intent.payouts.find(row => row.label === "Additional output funding")?.lovelace).toBe("2000000");
    expect(accepted.intent.payouts.find(row => row.label === "Seller output minimum funding")?.side).toBe("info");
    const proceeds = accepted.tx.body.outputs.find(out => out.datumOption?._tag === "InlineDatum");
    expect(proceeds?.datumOption?._tag === "InlineDatum" && proceeds.datumOption.data).toEqual(jpgPairProceedsTag(env.listing.utxo,env.offer.utxo));
  }, 180_000);
  it.each([false, true])("rejects Cancel+Accept instead of Accept+Accept (source after offer: %s)", async reverse => {
    const accepted = await build(environment(false, reverse));
    const sourceIndex = accepted.tx.body.inputs.findIndex(input => TransactionHash.toHex(input.transactionId) === accepted.env.source.txHash && input.index === BigInt(accepted.env.source.index));
    const redeemers = transactionRedeemers(accepted.tx).map(value => value.tag === "spend" && value.index === BigInt(sourceIndex) ? new Redeemer.Redeemer({ ...value, data: c(0, []) }) : value);
    const changed = withDatumWitnesses(new Transaction.Transaction({ ...accepted.tx, witnessSet: new TransactionWitnessSet.TransactionWitnessSet({ ...accepted.tx.witnessSet, redeemers: Redeemers.makeRedeemerMap(redeemers) }) }), [accepted.env.source, accepted.env.offerSource].map(source => authenticateDatum(source.datum!, source.datumHash!)), await accepted.client.getProtocolParameters());
    const built = { cbor: serializeDatumTransaction(changed), hash: TransactionHash.toHex(TransactionBody.toHash(changed.body)) };
    await expect(harness.run(fixture(accepted.env, accepted.intent, built), "TestBrowserProducedTransactionFixture")).rejects.toThrow(/branch differs/);
  }, 180_000);
  it("rejects refund diversion, underpaid proceeds and NFT diversion while preserving conservation", async () => {
    const accepted = original ?? await build(environment(false, false));
    const variants: Array<(outputs: TxOut.TransactionOutput[]) => void> = [
      outputs => { const index = outputs.findIndex(out => Address.toBech32(out.address) === sourceSeller && Assets.lovelaceOf(out.assets) === 4_000_000n); const out = outputs[index]!; outputs[index] = new TxOut.TransactionOutput({ ...out, address: Address.fromBech32(wallet) }); },
      outputs => { const index = outputs.findIndex(out => Address.toBech32(out.address) === sourceSeller && Assets.lovelaceOf(out.assets) === 93_000_000n); const out = outputs[index]!; outputs[index] = new TxOut.TransactionOutput({ ...out, assets: Assets.merge(out.assets, Assets.fromLovelace(-1n)) }); const changeIndex = outputs.findIndex(out => Address.toBech32(out.address) === wallet); const change = outputs[changeIndex]!; outputs[changeIndex] = new TxOut.TransactionOutput({ ...change, assets: Assets.merge(change.assets, Assets.fromLovelace(1n)) }); },
      outputs => { const index = outputs.findIndex(out => Assets.getByUnit(out.assets, accepted.env.unit) === 1n); const out = outputs[index]!; outputs[index] = new TxOut.TransactionOutput({ ...out, address: Address.fromBech32(wallet) }); },
    ];
    for (const mutate of variants) {
      const outputs = [...accepted.tx.body.outputs]; mutate(outputs);
      const changed = new Transaction.Transaction({ ...accepted.tx, body: new TransactionBody.TransactionBody({ ...accepted.tx.body, outputs }) });
      const built = { cbor: Transaction.toCBORHexWithFormat(changed, walletWitnessFormat(accepted.built.cbor)), hash: TransactionHash.toHex(TransactionBody.toHash(changed.body)) };
      await expect(harness.run(fixture(accepted.env, accepted.intent, built), "TestBrowserProducedTransactionFixture")).rejects.toThrow();
    }
  }, 180_000);
  it("rejects substituted source ownership", async () => {
    const env = environment(false, false), datum = Data.fromCBORHex(env.source.datum!);
    if (!(datum instanceof Data.Constr)) throw new Error("Expected source datum");
    const changed = c(0, [hexToBytes("88".repeat(28)), datum.fields[1]!]);
    env.source.datum = Data.toCBORHex(changed); env.source.datumHash = DatumHash.toHex(Data.toDatumHash(changed));
    await expect(build(env)).rejects.toThrow();
  }, 180_000);
});
