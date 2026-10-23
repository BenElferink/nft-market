// @vitest-environment node
import { Address, Assets, CBOR, Data, DatumHash, KeyHash, PrivateKey, ScriptHash, Time, Transaction, TransactionBody, TransactionHash, TxOut, mainnet } from "@evolution-sdk/evolution";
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
import { bytesToHex, hexToBytes } from "./hex.ts";
import { plutusAddress, JPG_FEE_ADDRESS } from "./jpg-market.ts";
import { registryDatum } from "./plutus-data.ts";



import { authenticateDatum, datumWitnessPreimages, decodeDatumTransaction, serializeDatumTransaction, withDatumWitnesses } from "./datum-witness.ts";
import { readCborSlices, transactionBodyBytes } from "./cbor-slices.ts";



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
function fixture(rows: PublicUTxO[], intent: TxIntent, built?: { cbor: string; hash: string }) { return { validateOnly: true, release: releases.mainnet, request: { cbor: built?.cbor ?? "", bodyHash: built?.hash ?? "", intent, wallet: { changeAddress: wallet, addresses: [wallet] } }, rows, protocol, tip: Number(Time.unixTimeToSlot(BigInt(Date.now()), mainnet.slotConfig)),  }; }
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
  const tx = decodeDatumTransaction(built.cbor);
  expect(TransactionHash.toHex(TransactionBody.toHash(tx.body))).toBe(built.hash);
  expect(datumWitnessPreimages(built.cbor)).toContain(f.rawDatum);
  expect(tx.body.collateralInputs?.length).toBeGreaterThan(0);
  expect(await harness.run(fixture(f.rows, intent, built), "TestBrowserProducedTransactionFixture")).toContain("PRIVATE_VALIDATION:");
  return { built, tx, intent, evaluated, client: makePublicChainClient(api as unknown as PublicAPI, "mainnet") };
}

function pointerAddress(key: string, script = false, zero = false) {
  return Address.toBech32(new Address.Address({ networkId: 1, paymentCredential: script ? ScriptHash.fromHex(key) : KeyHash.fromHex(key), pointer: zero ? { slot: 0, txIndex: 0, certIndex: 0 } : { slot: 2498243, txIndex: 27, certIndex: 3 } }));
}
function pointerEnvironment(profile: "jpg-v2-swap" | "jpg-v3-ask", scriptRoyalty = false, pointerSource = false, royaltyAmount = 1n) {
  const f = environment(profile, "buy"), seller = pointerAddress("33".repeat(28)), royalty = pointerAddress("55".repeat(28), scriptRoyalty, true);
  const data = profile === "jpg-v2-swap" ? c(0, [hexToBytes("33".repeat(28)), [c(0, [plutusAddress(JPG_FEE_ADDRESS), expectedAda(2_000_000n)]), c(0, [plutusAddress(royalty), expectedAda(royaltyAmount)]), c(0, [plutusAddress(seller), expectedAda(93_000_000n)])]]) : c(0, [[c(0, [plutusAddress(royalty), royaltyAmount]), c(0, [plutusAddress(seller), 93_000_000n])], hexToBytes("33".repeat(28))]);
  f.rawDatum = Data.toCBORHex(data); f.source.datum = f.rawDatum; f.source.datumHash = DatumHash.toHex(Data.toDatumHash(data));
  if (pointerSource) f.source.address = pointerAddress(f.deployment.paymentHash, true);
  if (f.intent.build?.action !== "buy") throw new Error("Buy fixture missing.");
  Object.assign(f.intent.build.listings[0]!, { marketAddress: f.source.address, seller, priceLovelace: "0" });
  return { ...f, seller, royalty };
}
function changedWire(result: Awaited<ReturnType<typeof buildPrepared>>, rawDatum: string, patch: Partial<TransactionBody.TransactionBody>) {
  const tx = new Transaction.Transaction({ ...result.tx, body: new TransactionBody.TransactionBody({ ...result.tx.body, ...patch }) });
  const parameters = { ...protocol, keyDeposit: 0n, poolDeposit: 0n, drepDeposit: 0n, govActionDeposit: 0n, maxTxExMem: BigInt(protocol.maxTxExMem), maxTxExSteps: BigInt(protocol.maxTxExSteps), coinsPerUtxoByte: BigInt(protocol.coinsPerUtxoByte) };
  const rebuilt = withDatumWitnesses(tx, [authenticateDatum(rawDatum, DatumHash.toHex(Data.toDatumHash(Data.fromCBORHex(rawDatum))))], parameters);
  return { cbor: serializeDatumTransaction(rebuilt), hash: TransactionHash.toHex(TransactionBody.toHash(rebuilt.body)) };
}

describe("exact pointer payouts through real SDK, pinned programs and private unsigned validation", () => {
  for (const profile of ["jpg-v2-swap", "jpg-v3-ask"] as const) for (const scriptRoyalty of [false, true]) it(`${profile} pointer seller and ${scriptRoyalty ? "script" : "key"} royalty retain identity and current minima`, async () => {
    const f = pointerEnvironment(profile, scriptRoyalty, profile === "jpg-v2-swap"), result = await buildPrepared(f);
    for (const address of [f.seller, f.royalty]) {
      const output = result.tx.body.outputs.find(output => Address.toBech32(output.address) === address);
      expect(output).toBeDefined(); expect(output!.address.pointer).toBeDefined();
      expect(Assets.lovelaceOf(output!.assets)).toBeGreaterThanOrEqual(BigInt(protocol.coinsPerUtxoByte) * (160n + BigInt(TxOut.toCBORBytes(output!).length)));
      expect(result.built.cbor).toContain(Address.toHex(Address.fromBech32(address)));
    }
    expect(datumWitnessPreimages(result.built.cbor)).toContain(f.rawDatum);
    expect(serializeDatumTransaction(decodeDatumTransaction(result.built.cbor))).toBe(result.built.cbor);
    expect(bytesToHex(transactionBodyBytes(result.built.cbor))).toBe(bytesToHex(TransactionBody.toCBORBytes(result.tx.body)));
  }, 180_000);

  it("private and pinned-program checks reject altered pointer identity, payment/network and owner authority", async () => {
    const f = pointerEnvironment("jpg-v2-swap"), result = await buildPrepared(f), index = result.tx.body.outputs.findIndex(o => Address.toBech32(o.address) === f.seller), output = result.tx.body.outputs[index]!;
    const pointer = Address.fromBech32(f.seller).pointer!;
    const wrong = [
      new Address.Address({ networkId: 1, paymentCredential: output.address.paymentCredential, pointer: { ...pointer, certIndex: pointer.certIndex + 1 } }),
      new Address.Address({ networkId: 1, paymentCredential: KeyHash.fromHex("77".repeat(28)), pointer }),
      new Address.Address({ networkId: 0, paymentCredential: output.address.paymentCredential, pointer }),
    ];
    for (const address of wrong) {
      const built = changedWire(result, f.rawDatum, { outputs: result.tx.body.outputs.map((old, i) => i === index ? new TxOut.TransactionOutput({ ...old, address }) : old) });
      await expect(harness.run(fixture(f.rows, result.intent, built), "TestBrowserProducedTransactionFixture")).rejects.toThrow();
      // Payment/network mutations may be normalized differently by Plutus; the
      // independent validator always binds the exact ledger recipient.
      if (address.networkId === 1) await expect(harness.run({ cbor: built.cbor, rows: f.rows, protocol }, "TestBrowserScriptEvaluationFixture")).rejects.toThrow(/rejected/);
    }
    const authority = changedWire(result, f.rawDatum, { requiredSigners: [KeyHash.fromHex("77".repeat(28))] });
    await expect(harness.run(fixture(f.rows, result.intent, authority), "TestBrowserProducedTransactionFixture")).rejects.toThrow(/signer|wallet|owner/i);
    const royaltyIndex = result.tx.body.outputs.findIndex(o => Address.toBech32(o.address) === f.royalty), original = result.tx.body.outputs[royaltyIndex]!;
    const belowMinimum = changedWire(result, f.rawDatum, { outputs: result.tx.body.outputs.map((old, i) => i === royaltyIndex ? new TxOut.TransactionOutput({ ...original, assets: Assets.fromLovelace(1n) }) : old) });
    await expect(harness.run(fixture(f.rows, result.intent, belowMinimum), "TestBrowserProducedTransactionFixture")).rejects.toThrow(/minimum|conserve|payout/i);
  }, 180_000);

  it("keeps original in-range padded pointer bytes through decoding and evaluation, while private validation rejects changed recipient bytes", async () => {
    const f = pointerEnvironment("jpg-v2-swap", false, false, 5_000_000n), result = await buildPrepared(f);
    const { root } = readCborSlices(result.built.cbor), body = root.children[0]!;
    const keyIndex = body.children.findIndex((item, index) => index % 2 === 0 && item.argument === 1n);
    const outputs = body.children[keyIndex + 1]!;
    const recipient = Address.fromBech32(f.royalty);
    if (recipient.paymentCredential._tag !== "KeyHash") throw new Error("Expected key payout.");
    const padded = hexToBytes("41" + KeyHash.toHex(recipient.paymentCredential) + "8080808000808000808000");
    const index = result.tx.body.outputs.findIndex(o => Address.toBech32(o.address) === f.royalty), output = outputs.children[index]!;
    const address = output.major === 4 ? output.children[0]! : output.children[output.children.findIndex((item, i) => i % 2 === 0 && item.argument === 0n) + 1]!;
    // Replace exactly this address's byte string. Keep datum/script/redeemer
    // bytes and their integrity commitment untouched in the original wire.
    const cbor = result.built.cbor.slice(0, address.start * 2) + CBOR.toCBORHex(padded) + result.built.cbor.slice(address.end * 2);
    const tx = decodeDatumTransaction(cbor), hash = TransactionHash.toHex(TransactionBody.toHashFromBytes(transactionBodyBytes(cbor)));
    expect(serializeDatumTransaction(tx)).toBe(cbor); expect(TransactionHash.toHex(TransactionBody.toHash(tx.body))).toBe(hash);
    expect(Address.toHex(tx.body.outputs[index]!.address)).toBe(bytesToHex(padded));
    expect(await harness.run({ cbor, rows: f.rows, protocol }, "TestBrowserScriptEvaluationFixture")).toContain("SCRIPT_EVALUATION:");
    await expect(harness.run(fixture(f.rows, result.intent, { cbor, hash }), "TestBrowserProducedTransactionFixture")).rejects.toThrow(/actual browser-built transaction rejected by Go:/);
  }, 180_000);
});
