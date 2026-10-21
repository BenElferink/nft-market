// @vitest-environment node
import { Address, Assets, Data, DatumHash, InlineDatum, KeyHash, PrivateKey, ScriptDataHash, ScriptHash, Time, Transaction, TransactionBody, TransactionHash, TxOut, mainnet } from "@evolution-sdk/evolution";
import type { Listing, Offer, TxIntent } from "@aggro/types";
import type { PublicUTxO } from "@aggro/api";
import { afterAll, beforeAll, describe, expect, it } from "vitest";
import deployments from "../test-fixtures/jpg-deployments.json";
import protocol from "../test-fixtures/mainnet-protocol-2026-10-14.json";
import releases from "../test-fixtures/releases.json";
import { createForeignGoHarness } from "../test-fixtures/foreign-browser-harness.ts";
import { buildUnsignedTx } from "./build-tx.ts";
import { makePublicChainClient, type PublicAPI } from "./public-provider.ts";
import { addressFromPaymentStake, scriptAddressFromHash } from "./scripts.ts";
import { hexToBytes } from "./hex.ts";
import { plutusAddress, JPG_FEE_ADDRESS } from "./jpg-market.ts";
import { registryDatum } from "./plutus-data.ts";
import { aggroServiceFee } from "./fees.ts";
import { historicalJpgPreimage } from "../test-fixtures/jpg-historical.ts";
import { classifyJpgOrder, parseJpgDatum } from "./jpg-market.ts";
import { datumWitnessPreimages, walletWitnessFormat } from "./datum-witness.ts";

let harness: ReturnType<typeof createForeignGoHarness>;
// Exercise the production catalog's reviewed capabilities without overrides.
beforeAll(() => { harness = createForeignGoHarness({}); });
afterAll(() => { harness.cleanup(); });
const seed = "11".repeat(32), ownerKey = KeyHash.toHex(KeyHash.fromPrivateKey(PrivateKey.fromHex(seed)));
const wallet = addressFromPaymentStake(ownerKey, "22".repeat(28), "mainnet"), foreignSeller = addressFromPaymentStake("33".repeat(28), "44".repeat(28), "mainnet"), royaltyAddress = addressFromPaymentStake("55".repeat(28), "66".repeat(28), "mainnet");
const policy = "ab".repeat(28), name = "41", unit = policy + name;
const c = (index: number, fields: Data.Data[]) => new Data.Constr({ index: BigInt(index), fields });
function expectedAda(quantity: bigint) { return new Map<Data.Data, Data.Data>([[new Uint8Array(), c(0, [0n, new Map<Data.Data, Data.Data>([[new Uint8Array(), quantity]])])]]); }
function expectedNft(collection: boolean) { return new Map<Data.Data, Data.Data>([[hexToBytes(policy), c(0, [collection ? 1n : 0n, new Map<Data.Data, Data.Data>(collection ? [] : [[hexToBytes(name), 1n]])])]]); }
function datum(kind: "jpg-v3-ask" | "jpg-v2-swap", owner: string, offer: boolean, collection: boolean) {
  if (kind === "jpg-v3-ask") return c(0, [[c(0, [plutusAddress(royaltyAddress), 5_000_000n]), c(0, [plutusAddress(owner === ownerKey ? wallet : foreignSeller), 93_000_000n])], hexToBytes(owner)]);
  return c(0, [hexToBytes(owner), [c(0, [plutusAddress(JPG_FEE_ADDRESS), expectedAda(2_000_000n)]), c(0, [plutusAddress(royaltyAddress), expectedAda(5_000_000n)]), c(0, [plutusAddress(owner === ownerKey ? wallet : foreignSeller), offer ? expectedNft(collection) : expectedAda(93_000_000n)])]]);
}
function environment(profile: "jpg-v3-ask" | "jpg-v2-swap", action: "buy" | "unlist" | "migrate" | "accept-offer" | "cancel-offer", collection = false) {
  const deployment = deployments.profiles.find(row => row.id === profile)!;
  const isOffer = action === "accept-offer" || action === "cancel-offer", isOwner = action === "unlist" || action === "migrate" || action === "cancel-offer";
  const owner = isOwner ? ownerKey : "33".repeat(28), data = datum(profile, owner, isOffer, collection), rawDatum = Data.toCBORHex(data), hash = DatumHash.toHex(Data.toDatumHash(data));
  const address = scriptAddressFromHash(ScriptHash.fromHex(deployment.paymentHash), "mainnet");
  const source: PublicUTxO = { txHash: "cc".repeat(32), index: 0, address, lovelace: isOffer ? "100000000" : "2000000", assets: isOffer ? [] : [{ unit, quantity: "1" }], datumType: "hash", datumHash: hash, datum: rawDatum };
  const rows: PublicUTxO[] = [source, { txHash: "aa".repeat(32), index: 0, address: wallet, lovelace: "500000000", assets: [] }, { txHash: "bb".repeat(32), index: 0, address: wallet, lovelace: "50000000", assets: [] }];
  if (isOffer) rows.push({ txHash: "ee".repeat(32), index: 0, address: wallet, lovelace: "3000000", assets: [{ unit, quantity: "1" }] });
  if (action === "migrate") rows.push({ txHash: "dd".repeat(32), index: 0, address: releases.mainnet.scripts.registry.address, lovelace: "3000000", assets: [{ unit: releases.mainnet.scripts.registry.hash + policy, quantity: "1" }], datumType: "inline", datum: Data.toCBORHex(registryDatum({ policyId: policy, ownerVkh: "55".repeat(28), ownerStake: "66".repeat(28), royaltyBps: 500n, metadataHash: "99".repeat(32) })) });
  const venue = profile === "jpg-v3-ask" ? "jpg-v3" as const : "jpg-v2" as const;
  const listing: Listing = { id: "foreign", venue, chain: "cardano", utxo: { txHash: source.txHash, index: 0 }, marketProfile: profile, marketAddress: address, seller: isOwner ? wallet : foreignSeller, priceLovelace: "100000000", name: "NFT", image: "", asset: { policyId: policy, assetName: name, unit, quantity: "1" }, collectionPolicyId: policy };
  const offer: Offer = { id: "foreign-offer", venue, chain: "cardano", utxo: listing.utxo, marketProfile: profile, marketAddress: address, offeror: isOwner ? wallet : foreignSeller, policyId: policy, kind: collection ? "collection" : "asset", ...(collection ? {} : { assetName: name }), amountLovelace: "100000000" };
  const intent: TxIntent = { kind: action, venue, chain: "cardano", description: "Candidate venue acceptance proof", notes: [], aggroService: action === "buy" || action === "migrate", payouts: action === "buy" || action === "migrate" ? [{ address: releases.mainnet.serviceAddress, lovelace: "5000000", label: "Aggro service fee" }] : [], build: action === "buy" || action === "unlist" ? { action, listings: [listing] } : action === "migrate" ? { action, listing } : action === "accept-offer" ? { action, offer, assetUnit: unit } : { action, offer } };
  return { deployment, rows, source, intent, rawDatum };
}
function fixture(rows: PublicUTxO[], intent: TxIntent, built?: { cbor: string; hash: string }) { return { release: releases.mainnet, request: { cbor: built?.cbor ?? "", bodyHash: built?.hash ?? "", intent, wallet: { changeAddress: wallet, addresses: [wallet] } }, rows, protocol, tip: Number(Time.unixTimeToSlot(BigInt(Date.now()), mainnet.slotConfig)), seed: Buffer.from(seed, "hex").toString("base64") }; }
async function buildPrepared(f: ReturnType<typeof environment>) {
  const output = await harness.run(fixture(f.rows, f.intent), "TestBrowserForeignPreparedFixture"), preparedLine = output.split("\n").find(line => line.startsWith("PREPARED_INTENT:"));
  if (!preparedLine) throw new Error(output);
  const intent: TxIntent = JSON.parse(preparedLine.slice("PREPARED_INTENT:".length));
  const evaluated: string[] = [];
  const api = {
    protocol: async () => protocol,
    chainContext: async () => ({ network: "mainnet", slot: Time.unixTimeToSlot(BigInt(Date.now()), mainnet.slotConfig).toString(), blockSlot: Time.unixTimeToSlot(BigInt(Date.now()), mainnet.slotConfig).toString(), unixTimeMs: Date.now().toString() }),
    utxos: async (input: { body: { addresses?: string[]; address?: string; refs?: Array<{ txHash: string; index: number }>; unit?: string } }) => f.rows.filter(row => input.body.addresses ? input.body.addresses.includes(row.address) : input.body.address ? input.body.address === row.address : input.body.unit ? row.assets.some(asset => asset.unit === input.body.unit) : input.body.refs?.some(ref => ref.txHash === row.txHash && ref.index === row.index)),
    datum: async () => ({ cbor: f.rawDatum }),
    script: async () => ({ language: "PlutusV2", cbor: f.deployment.cbor }),
    evaluate: async (input: { body: { cbor: string } }) => {
      const result = await harness.run({ cbor: input.body.cbor, rows: f.rows, protocol }, "TestBrowserScriptEvaluationFixture"), line = result.split("\n").find(row => row.startsWith("SCRIPT_EVALUATION:"));
      if (!line) throw new Error(result);
      evaluated.push(input.body.cbor);
      return JSON.parse(line.slice("SCRIPT_EVALUATION:".length));
    },
  };
  const built = await buildUnsignedTx({ intent, wallet: { changeAddress: wallet, addresses: [wallet] }, network: "mainnet", client: makePublicChainClient(api as unknown as PublicAPI, "mainnet") });
  expect(evaluated.at(-1)).toBe(built.cbor);
  const tx = Transaction.fromCBORHex(built.cbor);
  expect(TransactionHash.toHex(TransactionBody.toHash(tx.body))).toBe(built.hash);
  expect(datumWitnessPreimages(built.cbor)).toContain(f.rawDatum);
  expect(tx.body.collateralInputs?.length).toBeGreaterThan(0);
  await harness.run(fixture(f.rows, intent, built), "TestBrowserProducedTransactionFixture");
  return { built, tx, intent, evaluated };
}
const cases = [
  ["jpg-v3-ask", "buy", false, false], ["jpg-v3-ask", "unlist", false, false], ["jpg-v3-ask", "migrate", false, false], ["jpg-v3-ask", "migrate", false, true],
  ["jpg-v2-swap", "buy", false, false], ["jpg-v2-swap", "unlist", false, false], ["jpg-v2-swap", "migrate", false, false],
  ["jpg-v2-swap", "accept-offer", false, false], ["jpg-v2-swap", "accept-offer", true, false], ["jpg-v2-swap", "cancel-offer", false, false],
] as const;
describe("real JPG bytecode browser → Go preparation, evaluation, and independent validation", () => {
  for (const action of ["buy", "accept-offer"] as const) it(`jpg-v2-swap ${action} preserves original recorded mainnet datum bytes`, async () => {
    const witness = deployments.profiles[0]!.historicalWitnesses.find(witness => (witness.resolvedInput.assets.length > 0) === (action === "buy"))!;
    const original = historicalJpgPreimage(witness.datum), parsed = parseJpgDatum(original.data, "jpg-v2-swap", "mainnet");
    if (!parsed) throw new Error("Recorded JPG datum is not supported.");
    const f = environment("jpg-v2-swap", action);
    Object.assign(f.source, witness.resolvedInput, { datumType: "hash", datum: original.cbor });
    f.rawDatum = original.cbor;
    let sourceValue = Assets.fromLovelace(BigInt(f.source.lovelace));
    for (const asset of f.source.assets) sourceValue = Assets.merge(sourceValue, Assets.fromHexStrings(asset.unit.slice(0, 56), asset.unit.slice(56), BigInt(asset.quantity), 0n));
    const order = classifyJpgOrder(parsed, sourceValue);
    if (!order) throw new Error("Recorded JPG order is not a supported NFT order.");
    const ownerPayout = parsed.payouts.find(payout => { const key = Address.fromBech32(payout.address).paymentCredential; return key._tag === "KeyHash" && KeyHash.toHex(key) === parsed.owner; })!.address;
    if (action === "buy" && f.intent.build?.action === "buy" && order.kind === "ask") {
      f.intent.build.listings = [{ ...f.intent.build.listings[0]!, utxo: { txHash: f.source.txHash, index: f.source.index }, marketAddress: f.source.address, seller: ownerPayout, asset: { policyId: order.unit.slice(0, 56), assetName: order.unit.slice(56), unit: order.unit, quantity: "1" }, collectionPolicyId: order.unit.slice(0, 56), priceLovelace: order.price.toString() }];
    } else if (action === "accept-offer" && f.intent.build?.action === "accept-offer" && order.kind === "offer") {
      const selected = order.target.policyId + (order.target.kind === "asset" ? order.target.assetName : "414747524f");
      f.rows.find(row => row.txHash === "ee".repeat(32))!.assets = [{ unit: selected, quantity: "1" }];
      f.intent.build.offer = { ...f.intent.build.offer, utxo: { txHash: f.source.txHash, index: f.source.index }, marketAddress: f.source.address, offeror: ownerPayout, policyId: order.target.policyId, kind: order.target.kind, ...(order.target.kind === "asset" ? { assetName: order.target.assetName } : { assetName: undefined }), amountLovelace: order.amount.toString() };
      f.intent.build.assetUnit = selected;
    } else throw new Error("Historical fixture action does not match its decoded order.");
    const { built, tx, intent } = await buildPrepared(f);
    expect(built.cbor).toContain(original.cbor);
    expect(Data.toCBORHex(original.data)).not.toBe(original.cbor);
    const altered = new Transaction.Transaction({ ...tx, body: new TransactionBody.TransactionBody({ ...tx.body, scriptDataHash: new ScriptDataHash.ScriptDataHash({ hash: new Uint8Array(32) }) }) });
    const alteredCbor = Transaction.toCBORHexWithFormat(altered, walletWitnessFormat(built.cbor));
    expect(datumWitnessPreimages(alteredCbor)).toEqual(datumWitnessPreimages(built.cbor));
    await expect(harness.run({ cbor: alteredCbor, rows: f.rows, protocol }, "TestBrowserScriptEvaluationFixture")).rejects.toThrow(/script data hash/i);
    await expect(harness.run(fixture(f.rows, intent, { cbor: alteredCbor, hash: TransactionHash.toHex(TransactionBody.toHash(altered.body)) }), "TestBrowserProducedTransactionFixture")).rejects.toThrow(/script data hash/i);
  }, 180_000);
  for (const [profile, action, collection, emptyName] of cases) it(`${profile} ${action}${collection ? " collection" : ""}${emptyName ? " empty-name" : ""}`, async () => {
    const f = environment(profile, action, collection);
    if (emptyName) {
      f.source.assets = [{ unit: policy, quantity: "1" }];
      if (f.intent.build?.action !== "migrate") throw new Error("Empty-name fixture requires migration.");
      f.intent.build.listing.asset = { policyId: policy, assetName: "", unit: policy, quantity: "1" };
    }
    const { built, tx } = await buildPrepared(f);
    if (profile === "jpg-v3-ask" && action === "buy") {
      const first = tx.body.outputs[0]!;
      const wrong = new TxOut.TransactionOutput({ ...first, datumOption: new InlineDatum.InlineDatum({ data: new Uint8Array(32) }) });
      const invalid = new Transaction.Transaction({ ...tx, body: new TransactionBody.TransactionBody({ ...tx.body, outputs: [wrong, ...tx.body.outputs.slice(1)] }) });
      await expect(harness.run({ cbor: Transaction.toCBORHex(invalid), rows: f.rows, protocol }, "TestBrowserScriptEvaluationFixture")).rejects.toThrow();
      const reordered = new Transaction.Transaction({ ...tx, body: new TransactionBody.TransactionBody({ ...tx.body, outputs: [tx.body.outputs[1]!, first, ...tx.body.outputs.slice(2)] }) });
      await expect(harness.run({ cbor: Transaction.toCBORHex(reordered), rows: f.rows, protocol }, "TestBrowserScriptEvaluationFixture")).rejects.toThrow();
    }
  }, 180_000);
  for (const profile of ["jpg-v3-ask", "jpg-v2-swap"] as const) it(`${profile} verified cart preserves duplicate datums, obligations and offsets`, async () => {
    const f = environment(profile, "buy");
    if (f.intent.build?.action !== "buy") throw new Error("Expected buy fixture.");
    f.rows.find(row => row.txHash === "aa".repeat(32))!.lovelace = "3000000000";
    const initial = f.intent.build.listings[0]!, count = profile === "jpg-v3-ask" ? 10 : 2;
    for (let index = 1; index < count; index++) {
      const assetName = (0x41 + index).toString(16), assetUnit = policy + assetName;
      f.rows.push({ ...f.source, index, assets: [{ unit: assetUnit, quantity: "1" }] });
      f.intent.build.listings.push({ ...initial, id: `foreign-${index}`, utxo: { txHash: f.source.txHash, index }, asset: { ...initial.asset, assetName, unit: assetUnit } });
    }
    f.intent.payouts = [{ address: releases.mainnet.serviceAddress, lovelace: aggroServiceFee(count).toString(), label: "Aggro service fee" }];
    const { tx } = await buildPrepared(f);
    expect(tx.witnessSet.plutusData).toHaveLength(1);
    const declared = tx.witnessSet.redeemers;
    if (!declared) throw new Error("Missing script redeemers.");
    const redeemers = declared._tag === "RedeemerMap" ? declared.toArray() : declared.value;
    expect(redeemers).toHaveLength(count);
    expect(tx.body.outputs.filter(output => Assets.getUnits(output.assets).some(unit => unit !== "lovelace"))).toHaveLength(count);
    if (profile === "jpg-v3-ask") expect(redeemers.map(item => (item.data as Data.Constr).fields[0])).toEqual(Array.from({ length: count }, (_, index) => BigInt(index * 5)));
  }, 180_000);

});
