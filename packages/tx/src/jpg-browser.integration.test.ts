// @vitest-environment node
import { Address, Assets, Data, DatumHash, InlineDatum, KeyHash, PrivateKey, ScriptDataHash, ScriptHash, Time, Transaction, TransactionBody, TransactionHash, TransactionWitnessSet, TxOut, VKey, mainnet } from "@evolution-sdk/evolution";
import { blake2b } from "@noble/hashes/blake2.js";
import type { Listing, Offer, TxIntent } from "@aggro/types";
import type { ContractRelease, PublicUTxO } from "@aggro/api";
import { afterAll, beforeAll, describe, expect, it } from "vitest";
import deployments from "../test-fixtures/jpg-deployments.json";
import protocol from "../test-fixtures/mainnet-protocol-2026-10-14.json";
import releases from "../test-fixtures/releases.json";
import { createForeignGoHarness } from "../test-fixtures/foreign-browser-harness.ts";
import { buildUnsignedTx } from "./build-tx.ts";
import { decodeUTxO, makePublicChainClient, type PublicAPI } from "./public-provider.ts";
import { addressFromPaymentStake, scriptAddressFromHash } from "./scripts.ts";
import { bytesToHex, hexToBytes } from "./hex.ts";
import { plutusAddress, JPG_FEE_ADDRESS } from "./jpg-market.ts";
import { registryDatum } from "./plutus-data.ts";
import { aggroServiceFee } from "./fees.ts";
import { historicalJpgPreimage } from "../test-fixtures/jpg-historical.ts";
import { classifyJpgOrder, parseJpgDatum } from "./jpg-market.ts";
import { authenticateDatum, datumWitnessPreimages, decodeDatumTransaction, serializeDatumTransaction, walletWitnessFormat } from "./datum-witness.ts";
import { readCborSlices, type CborSlice } from "./cbor-slices.ts";
import { assembleSignedCbor, signedTxFromCbor } from "./witness.ts";
import { decodeDatumCbor } from "./datum-codec.ts";
import { jpgValueSourceFromUtxo } from "./jpg-value-ask.ts";
import { parseJpgGeneralValue } from "./jpg-general-value.ts";
import { parseJpgPairedSource } from "./jpg-paired-value.ts";
import { parseJpgV3Basket } from "./jpg-v3-basket.ts";
import { approvedReleases } from "./approved-release.ts";
import { compileRelease } from "./release-cli.ts";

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
function fixture(rows: PublicUTxO[], intent: TxIntent, built?: { cbor: string; hash: string }, release: ContractRelease | typeof releases.mainnet = releases.mainnet) { return { release, request: { cbor: built?.cbor ?? "", bodyHash: built?.hash ?? "", intent, wallet: { changeAddress: wallet, addresses: [wallet] } }, rows, protocol, tip: Number(Time.unixTimeToSlot(BigInt(Date.now()), mainnet.slotConfig)), seed: Buffer.from(seed, "hex").toString("base64") }; }
async function buildPrepared(f: ReturnType<typeof environment>, release: ContractRelease | typeof releases.mainnet = releases.mainnet) {
  const output = await harness.run(fixture(f.rows, f.intent, undefined, release), "TestBrowserForeignPreparedFixture"), preparedLine = output.split("\n").find(line => line.startsWith("PREPARED_INTENT:"));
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
  const tx = decodeDatumTransaction(built.cbor);
  expect(TransactionHash.toHex(TransactionBody.toHash(tx.body))).toBe(built.hash);
  expect(datumWitnessPreimages(built.cbor)).toContain(f.rawDatum);
  expect(tx.body.collateralInputs?.length).toBeGreaterThan(0);
  await harness.run(fixture(f.rows, intent, built, release), "TestBrowserProducedTransactionFixture");
  return { built, tx, intent, evaluated };
}
const cases = [
  ["jpg-v3-ask", "buy", false, false], ["jpg-v3-ask", "unlist", false, false], ["jpg-v3-ask", "migrate", false, false], ["jpg-v3-ask", "migrate", false, true],
  ["jpg-v2-swap", "buy", false, false], ["jpg-v2-swap", "unlist", false, false], ["jpg-v2-swap", "migrate", false, false],
  ["jpg-v2-swap", "accept-offer", false, false], ["jpg-v2-swap", "accept-offer", true, false], ["jpg-v2-swap", "cancel-offer", false, false],
] as const;
describe("real JPG bytecode browser → Go preparation, evaluation, and independent validation", () => {
  describe("complete-source owner exits", () => {
    const originalRelease = approvedReleases.mainnet;
    let release: ContractRelease;
    beforeAll(() => {
      const authority = KeyHash.toHex(KeyHash.fromPrivateKey(PrivateKey.fromHex("79".repeat(32))));
      release = compileRelease("mainnet", "01".repeat(32) + "#0", "jpg-owner-exit-fixture", authority);
      approvedReleases.mainnet = release;
    });
    afterAll(() => { approvedReleases.mainnet = originalRelease; });
    for (const profile of ["jpg-v3-ask", "jpg-v2-swap"] as const) for (const recoveryOnly of [false, true]) it(`${profile} owner ${recoveryOnly ? "recovers an unpriced source" : "unlists a priced complete source"} with every raw asset disclosed`, async () => {
      const f = environment(profile, "unlist");
      if (f.intent.build?.action !== "unlist") throw new Error("Expected recovery fixture.");
      f.source.assets.push({ unit: "de".repeat(28), quantity: "500" }, { unit: "ef".repeat(28) + "42", quantity: "1" });
      if (recoveryOnly) {
        // Typed empty payouts retain executable owner cancellation authority,
        // while carrying no authenticated commercial ask. A priced basket must
        // instead keep its original complete manifest and positive source price.
        f.rawDatum = Data.toCBORHex(profile === "jpg-v3-ask" ? c(0, [[], hexToBytes(ownerKey)]) : c(0, [hexToBytes(ownerKey), []]));
        f.source.datum = f.rawDatum;
        f.source.datumHash = bytesToHex(blake2b(hexToBytes(f.rawDatum), { dkLen: 32 }));
      }
      const source = jpgValueSourceFromUtxo(decodeUTxO(f.source), authenticateDatum(f.rawDatum, f.source.datumHash!));
      const order = profile === "jpg-v2-swap" ? parseJpgPairedSource(source) : recoveryOnly ? undefined : parseJpgV3Basket(source);
      if (!recoveryOnly) {
        const commercial = profile === "jpg-v2-swap" ? parseJpgGeneralValue(source) : parseJpgV3Basket(source);
        expect(commercial.price).toBe(100_000_000n);
        expect(commercial.manifest.refundAddress).toBe(wallet);
      }
      const refundAddress = recoveryOnly ? addressFromPaymentStake(ownerKey, null, "mainnet") : wallet;
      f.intent.build.listings = [{ ...f.intent.build.listings[0]!, seller: order?.manifest.refundAddress ?? refundAddress, marketOwnerKey: ownerKey, priceLovelace: recoveryOnly ? "0" : order!.price.toString(), ...(order ? { marketOrder: order.manifest } : {}), ...(recoveryOnly ? { recoveryOnly: true } : {}) }];
      const { built, tx, intent } = await buildPrepared(f, release);
      const refund = tx.body.outputs.find(output => Address.toBech32(output.address) === refundAddress && f.source.assets.every(asset => Assets.getByUnit(output.assets, asset.unit) === BigInt(asset.quantity)));
      expect(refund).toBeDefined();
      for (const asset of f.source.assets) expect(Assets.getByUnit(refund!.assets, asset.unit)).toBe(BigInt(asset.quantity));
      expect(Assets.lovelaceOf(refund!.assets)).toBeGreaterThanOrEqual(BigInt(f.source.lovelace));
      expect(tx.body.mint).toBeUndefined();
      expect(tx.body.requiredSigners?.map(key => KeyHash.toHex(key))).toEqual([ownerKey]);
      expect(intent.aggroService).toBe(false);
      expect(intent.feeQuote).toBeUndefined();
      if (intent.build?.action !== "unlist") throw new Error("Prepared source lost its owner unlist action.");
      const listing = intent.build.listings[0]!;
      expect(listing.recoveryOnly === true).toBe(recoveryOnly);
      expect(listing.priceLovelace).toBe(recoveryOnly ? "0" : "100000000");
      if (order) {
        expect(listing.marketOrder?.source.value.assets).toEqual([...f.source.assets].sort((a,b) => a.unit.localeCompare(b.unit)));
        expect(listing.marketOrder?.source.datumHash).toBe(f.source.datumHash);
      }
      expect(intent.payouts.find(payout => payout.label === "Returned to you")?.assets).toEqual([...f.source.assets].sort((a,b) => a.unit.localeCompare(b.unit)));
      const omitted = { ...intent, payouts: intent.payouts.map(payout => payout.assets ? { ...payout, assets: payout.assets.slice(1) } : payout) };
      await expect(harness.run(fixture(f.rows, omitted, built, release), "TestBrowserProducedTransactionFixture")).rejects.toThrow();
      const dropped = new Transaction.Transaction({ ...tx, body: new TransactionBody.TransactionBody({ ...tx.body, outputs: tx.body.outputs.map(output => output === refund ? new TxOut.TransactionOutput({ ...output, assets: Assets.fromLovelace(Assets.lovelaceOf(output.assets)) }) : output) }) });
      await expect(harness.run(fixture(f.rows, intent, { cbor: Transaction.toCBORHexWithFormat(dropped, walletWitnessFormat(built.cbor)), hash: TransactionHash.toHex(TransactionBody.toHash(dropped.body)) }, release), "TestBrowserProducedTransactionFixture")).rejects.toThrow();
      const wrongMode = { ...intent, build: { action: "unlist" as const, listings: [{ ...listing, recoveryOnly: !recoveryOnly }] } };
      await expect(harness.run(fixture(f.rows, wrongMode, undefined, release), "TestBrowserForeignPreparedFixture")).rejects.toThrow(/manifest|source|recovery/i);
      if (recoveryOnly) await expect(harness.run(fixture(f.rows, { ...intent, kind: "buy", build: { action: "buy", listings: [listing] } }, undefined, release), "TestBrowserForeignPreparedFixture")).rejects.toThrow(/recovery/i);
    }, 180_000);
  });
  // These are synthetic encoding variants of the same supported ask, rather
  // than claims that each nonpreferred form was observed on mainnet.
  for (const form of ["bytes-16", "bytes-32", "bytes-64", "chunked-bytes", "chunked-bytes-64", "array-32", "array-64", "map-32", "map-64", "constructor-container-64", "integer-64"] as const) it(`evaluates and signs the exact ${form} datum preimage`, async () => {
    const f = environment("jpg-v2-swap", "buy"), original = f.rawDatum;
    const { root } = readCborSlices(original);
    const nodes = (item: CborSlice): CborSlice[] => [item, ...item.children.flatMap(nodes)];
    const all = nodes(root);
    let item: CborSlice | undefined, replacement: string;
    if (form === "bytes-16" || form === "bytes-32" || form === "bytes-64" || form === "chunked-bytes" || form === "chunked-bytes-64") {
      item = all.find(item => item.major === 2 && item.argument === 28n);
      if (!item) throw new Error("Missing fixture owner bytes.");
      const payload = original.slice(item.headerEnd * 2, item.end * 2);
      replacement = form === "bytes-16" ? "59001c" + payload : form === "bytes-32" ? "5a0000001c" + payload : form === "bytes-64" ? "5b000000000000001c" + payload : form === "chunked-bytes-64" ? "5f5b0000000000000008" + payload.slice(0, 16) + "5b0000000000000014" + payload.slice(16) + "ff" : "5f48" + payload.slice(0, 16) + "54" + payload.slice(16) + "ff";
    } else if (form === "integer-64") {
      item = all.find(item => item.major === 0 && item.argument === 2_000_000n);
      replacement = "1b00000000001e8480";
    } else if (form === "constructor-container-64") {
      item = root;
      if (root.major !== 6 || root.argument !== 121n || !root.children[0]) throw new Error("Missing constructor fixture.");
      replacement = "d8669b000000000000000200" + original.slice(root.children[0].start * 2, root.children[0].end * 2);
    } else {
      item = all.find(item => item.major === (form === "array-32" || form === "array-64" ? 4 : 5));
      if (!item) throw new Error("Missing fixture container.");
      const count = item.children.length / (item.major === 5 ? 2 : 1);
      const wide = form === "array-64" || form === "map-64";
      replacement = (item.major === 4 ? wide ? "9b" : "9a" : wide ? "bb" : "ba") + count.toString(16).padStart(wide ? 16 : 8, "0") + original.slice(item.headerEnd * 2, (item.end - (item.argument === null ? 1 : 0)) * 2);
    }
    if (!item) throw new Error("Missing fixture scalar.");
    f.rawDatum = original.slice(0, item.start * 2) + replacement + original.slice(item.end * 2);
    expect(Data.equals(decodeDatumCbor(f.rawDatum), Data.fromCBORHex(original))).toBe(true);
    expect(f.rawDatum).not.toBe(original);
    f.source.datum = f.rawDatum;
    f.source.datumHash = bytesToHex(blake2b(hexToBytes(f.rawDatum), { dkLen: 32 }));
    const { built, tx, intent } = await buildPrepared(f);
    const key = PrivateKey.fromHex(seed), signatures = TransactionWitnessSet.fromVKeyWitnesses([new TransactionWitnessSet.VKeyWitness({ vkey: VKey.fromPrivateKey(key), signature: PrivateKey.sign(key, TransactionHash.toBytes(TransactionBody.toHash(tx.body))) })]);
    const signed = assembleSignedCbor(built.cbor, TransactionWitnessSet.toCBORHex(signatures));
    expect(datumWitnessPreimages(signed.cbor)).toEqual([f.rawDatum]);
    expect(serializeDatumTransaction(signedTxFromCbor(signed.cbor).tx)).toBe(signed.cbor);
    expect(assembleSignedCbor(signed.cbor, TransactionWitnessSet.toCBORHex(signatures))).toEqual(signed);
    expect(Transaction.extractBodyBytes(hexToBytes(signed.cbor))).toEqual(Transaction.extractBodyBytes(hexToBytes(built.cbor)));
    await harness.run({ cbor: signed.cbor, rows: f.rows, protocol }, "TestBrowserScriptEvaluationFixture");
    await harness.run(fixture(f.rows, intent, signed), "TestBrowserProducedTransactionFixture");
    // Normalizing the datum without rebuilding its integrity commitment must
    // be rejected even though the semantic Data value is unchanged.
    const normalized = Transaction.toCBORHex(new Transaction.Transaction({ ...tx }));
    expect(datumWitnessPreimages(normalized)).not.toEqual([f.rawDatum]);
    await expect(harness.run({ cbor: normalized, rows: f.rows, protocol }, "TestBrowserScriptEvaluationFixture")).rejects.toThrow(/datum|script data hash/i);
  }, 180_000);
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
