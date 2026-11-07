// @vitest-environment node
import { execFile } from "node:child_process";
import { mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { promisify } from "node:util";
import { Address, Assets, Data, DatumHash, KeyHash, Mint, NativeScripts, PrivateKey, Time, Transaction, TransactionBody, TransactionHash, TxOut, UTxO, mainnet } from "@evolution-sdk/evolution";
import { blake2b } from "@noble/hashes/blake2.js";
import type { ContractRelease, PublicUTxO } from "@aggro/api";
import type { Listing, TxIntent } from "@aggro/types";
import { afterAll, beforeAll, describe, expect, it, vi } from "vitest";

// Candidate-only qualification: no production capability or release is changed.
vi.mock("../../../backend/registry/market-profiles.json", async original => {
  const { default: catalog } = await original<{ default: typeof import("../../../backend/registry/market-profiles.json") }>();
  return { default: { ...catalog, profiles: catalog.profiles.map(profile => profile.id === "flipr-v2" ? { ...profile, actions: { ...profile.actions, buy: true } } : profile) } };
});
import deployments from "../test-fixtures/legacy-deployments.json";
import protocol from "../test-fixtures/mainnet-protocol-2026-10-14.json";
import { approvedReleases } from "./approved-release.ts";
import { finishTransaction, type BuildWallet } from "./build-tx.ts";
import { authenticateDatum, datumWitnessPreimages, decodeDatumTransaction, serializeDatumTransaction, withDatumWitnesses } from "./datum-witness.ts";
import { assertFinalFliprNativeOperation, assertFinalFliprNativeRecoveryOperation, buildFliprNativeOperation, fliprNativePresentation, fliprNativeRecoveryPresentation, isFliprNativeBuild, planFliprNativeRecoverySettlement, planFliprNativeSettlement, type FliprNativeOperation } from "./flipr-native-browser-flow.ts";
import { fliprNativeSourceManifest } from "./flipr-native-value.ts";
import { FLIPR_FEE_KEY } from "./flipr-purchase.ts";
import { bytesToHex, hexToBytes } from "./hex.ts";
import { legacyFeeReceipt } from "./legacy-fee-authorization.ts";
import { serviceTag } from "./plutus-data.ts";
import { decodeUTxO, makePublicChainClient, type PublicAPI } from "./public-provider.ts";
import { compileRelease } from "./release-cli.ts";
import { addressFromPaymentStake, paymentKeyHashHex } from "./scripts.ts";
import { databaseBackedIntegrationEnabled } from "./integration-prerequisites.ts";
import { assertStagedRecoveryOutput, deriveStagedRecoveryProof } from "./staged-recovery.ts";

const exec = promisify(execFile), seed = "11".repeat(32), buyerKey = KeyHash.toHex(KeyHash.fromPrivateKey(PrivateKey.fromHex(seed)));
const buyer = addressFromPaymentStake(buyerKey, "77".repeat(28), "mainnet"), paymentPolicy = "aa".repeat(28), nftUnit = "33".repeat(28) + "44", otherUnit = "cc".repeat(28) + "55";
const authorizationKey = KeyHash.toHex(KeyHash.fromPrivateKey(PrivateKey.fromHex("79".repeat(32)))), sourceAddress = "addr1w8cklyxvkfu4k9k9tevcnqsrk5fxc5rvw2fqwxfvjaswrrgzlu9dt", sourceRef = { txHash: "88".repeat(32), index: 0 };
const c = (fields: Data.Data[]) => new Data.Constr({ index: 0n, fields });
let release: ContractRelease, directory: string, binary: string, vmCompile: Promise<void> | undefined, requestCount = 0;
let privateCompile: Promise<void> | undefined;
const hasDB = databaseBackedIntegrationEnabled();
const oldRelease = approvedReleases.mainnet, evaluated: string[] = [];
beforeAll(() => {
  vi.useFakeTimers({ toFake: ["Date"] }); vi.setSystemTime(new Date("2026-10-22T00:00:00.875Z"));
  release = compileRelease("mainnet", "01".repeat(32) + "#0", "private-flipr-native-browser", authorizationKey);
  approvedReleases.mainnet = release;
  directory = mkdtempSync(path.join(tmpdir(), "aggro-flipr-native-browser-")); binary = path.join(directory, "flipr-indexer.test");
});
afterAll(() => { approvedReleases.mainnet = oldRelease; vi.useRealTimers(); if (directory) rmSync(directory, { recursive: true, force: true }); });

/** Uses the independent pinned-program ledger VM only. It never compiles or
 * replaces private transaction Prepare/Validate or fee authorization. */
async function evaluate(cbor: string, rows: PublicUTxO[]) {
  const backend = path.resolve(import.meta.dirname, "../../../backend");
  vmCompile ??= exec(process.env.GO_TEST_BINARY ?? "go", ["test", "-c", "-p=2", "-o", binary, "./internal/indexer"], { cwd: backend, env: { ...process.env, GOMAXPROCS: "2" }, timeout: 90_000, maxBuffer: 4 * 1024 * 1024 }).then(() => undefined);
  await vmCompile;
  const fixture = path.join(directory, `fixture-${requestCount++}.json`); writeFileSync(fixture, JSON.stringify({ cbor, rows, protocol }));
  try {
    const result = await exec(binary, ["-test.run", "^TestFliprNativeBrowserEvaluationFixture$", "-test.v", "-test.count=1"], { cwd: path.join(backend, "internal/indexer"), env: { ...process.env, NFT_MARKET_FLIPR_NATIVE_BROWSER_FIXTURE: fixture, GOMAXPROCS: "2" }, timeout: 60_000, maxBuffer: 4 * 1024 * 1024 });
    const line = result.stdout.split("\n").find(line => line.startsWith("FLIPR_NATIVE_EVALUATION:"));
    if (!line) throw new Error(result.stdout);
    return JSON.parse(line.slice("FLIPR_NATIVE_EVALUATION:".length)) as Array<{ tag: "spend"; index: number; memory: string; cpu: string }>;
  } catch (error) {
    const output = error as { stdout?: string; stderr?: string };
    throw new Error(`Native Flipr ledger VM failed: ${output.stdout ?? String(error)}\n${output.stderr ?? ""}`);
  } finally { rmSync(fixture, { force: true }); }
}

async function environment(input: { name?: string; quantity?: bigint; owner?: string; royaltyKey?: string; royaltyRate?: bigint; extraKey?: string; wideWire?: boolean; sourceADA?: bigint; incidental?: Array<{unit:string;quantity:string}> } = {}) {
  const name = input.name ?? "bb", quantity = input.quantity ?? 9007199254740993n, owner = input.owner ?? "11".repeat(28), paymentUnit = paymentPolicy + name;
  const fields: Data.Data[] = [hexToBytes(owner), quantity, hexToBytes(nftUnit.slice(0, 56)), hexToBytes(nftUnit.slice(56)), hexToBytes(input.royaltyKey ?? "22".repeat(28)), input.royaltyRate ?? 100n, hexToBytes(paymentPolicy), name ? hexToBytes(name) : new Uint8Array(), hexToBytes(input.extraKey ?? "55".repeat(28)), 5n];
  let raw = Data.toCBORHex(c(fields));
  if (input.wideWire) {
    if (!raw.startsWith("d8799f") || !raw.endsWith("ff")) throw new Error("Expected original indefinite constructor fixture.");
    raw = "d8799b000000000000000a" + raw.slice(6, -2);
  }
  const hash = bytesToHex(blake2b(hexToBytes(raw), { dkLen: 32 }));
  const source: PublicUTxO = { ...sourceRef, address: sourceAddress, lovelace: (input.sourceADA ?? 7000000n).toString(), assets: [{ unit: nftUnit, quantity: "1" },...(input.incidental ?? []).map(a=>({...a}))], datumType: "hash", datumHash: hash, datum: raw };
  const rows: PublicUTxO[] = [source,
    { txHash: "a1".repeat(32), index: 0, address: buyer, lovelace: "500000000", assets: [{ unit: paymentUnit, quantity: (quantity > 10n ? quantity - 10n : quantity).toString() }, { unit: otherUnit, quantity: "4" }] },
    { txHash: "a2".repeat(32), index: 0, address: buyer, lovelace: "100000000", assets: [{ unit: paymentUnit, quantity: "100" }] },
    { txHash: "b1".repeat(32), index: 0, address: buyer, lovelace: "60000000", assets: [] },
    { txHash: "b2".repeat(32), index: 0, address: buyer, lovelace: "60000000", assets: [] },
  ];
  const api = { protocol: async () => protocol, chainContext: async () => { const slot = Time.unixTimeToSlot(BigInt(Date.now()), mainnet.slotConfig).toString(); return { network: "mainnet", slot, blockSlot: slot, unixTimeMs: Date.now().toString() }; }, script: async () => ({ language: "PlutusV1" as const, cbor: deployments.profiles.find(p => p.id === "flipr-v2")!.cbor }), datum: async () => ({ cbor: raw }), utxos: async ({ body }: { body: { refs?: Array<{ txHash: string; index: number }>; addresses?: string[]; address?: string; unit?: string } }) => rows.filter(row => body.refs ? body.refs.some(ref => ref.txHash === row.txHash && ref.index === row.index) : body.addresses ? body.addresses.includes(row.address) : body.address ? body.address === row.address : row.assets.some(a => a.unit === body.unit)), evaluate: async ({ body }: { body: { cbor: string } }) => { evaluated.push(body.cbor); return evaluate(body.cbor, rows); } };
  const client = makePublicChainClient(api as unknown as PublicAPI, "mainnet"), utxo = decodeUTxO(source), witness = authenticateDatum(raw, hash);
  const settlement = planFliprNativeSettlement({ utxo, witness, buyerAddress: buyer, network: "mainnet", protocol: await client.getProtocolParameters(), authorizationKey });
  const listing: Listing = { ...(source.assets.length>1 ? {marketOrder:fliprNativeSourceManifest(settlement.source)}:{}), id: "flipr-native-source", chain: "cardano", venue: "flipr", marketProfile: "flipr-v2", marketAddress: sourceAddress, marketOwnerKey: owner, utxo: sourceRef, asset: { unit: nftUnit, policyId: nftUnit.slice(0, 56), assetName: nftUnit.slice(56), quantity: "1" }, collectionPolicyId: nftUnit.slice(0, 56), seller: addressFromPaymentStake(owner, null, "mainnet"), priceLovelace: settlement.price.toString(), nativePrice: settlement.plan.nativePrice, priceAssets: settlement.plan.priceAssets, marketTerms: settlement.terms, name: "Native Flipr proof", image: "" };
  const service = 5000000n, intent: TxIntent = { kind: "buy", chain: "cardano", venue: "flipr", aggroService: true, description: "Buy exact-unit Flipr ask", notes: [], payouts: [...fliprNativePresentation(settlement), { address: release.serviceAddress, lovelace: service.toString(), label: "Aggro service fee", side: "debit" }], build: { action: "buy", listings: [listing] } };
  const expiry = new Date(Date.now() + 300_000).toISOString(), wallet: BuildWallet = { changeAddress: buyer, addresses: [buyer], operationWalletSpends: new Map(), operationServiceRequired: true, expectedServiceAddress: release.serviceAddress, expectedServiceLovelace: service, feeQuote: { id: "local-flipr-quote", programId: "local-flipr-program", network: "mainnet", releaseId: release.id, changeAddress: buyer, action: "buy", assetCount: 1, confirmedCount: 0, tier: 0, serviceLovelace: service.toString(), identityVerified: false, feeAuthorizationKeyHash: authorizationKey, expiresAt: expiry, expiresAtSlot: (Time.unixTimeToSlot(BigInt(Date.now()), mainnet.slotConfig) + 300n).toString() } };
  const from = BigInt(Date.now()) / 1000n * 1000n, until = (BigInt(Date.now()) + 300_000n) / 1000n * 1000n;
  const operation: FliprNativeOperation = { utxo, settlement, outputs: [...settlement.outputs, settlement.nftOutput!, { address: release.serviceAddress, assets: Assets.fromLovelace(service), label: "Aggro service fee", hashDatum: DatumHash.toHex(Data.toDatumHash(serviceTag())) }], authorizationKey, serviceAddress: release.serviceAddress, serviceLovelace: service, validity: { from, until } };
  return { client, rows, source, raw, utxo, witness, listing, intent, wallet, settlement, operation, available: rows.filter(row => row.address === buyer).map(decodeUTxO), paymentUnit };
}
type Environment = Awaited<ReturnType<typeof environment>>;
async function build(env: Environment) { return buildFliprNativeOperation({ client: env.client, wallet: env.wallet, network: "mainnet", available: env.available, intent: env.intent, finish: finishTransaction }); }

async function privateRun(fixture: object, test: "TestBrowserForeignPreparedFixture" | "TestBrowserProducedTransactionFixture") {
  const backend = path.resolve(import.meta.dirname, "../../../backend"), privateBinary = path.join(directory, "flipr-transactions.test");
  privateCompile ??= exec(process.env.GO_TEST_BINARY ?? "go", ["test", "-c", "-p=2", "-o", privateBinary, "./internal/transactions"], { cwd: backend, env: { ...process.env, GOMAXPROCS: "2" }, timeout: 90_000, maxBuffer: 4 * 1024 * 1024 }).then(() => undefined);
  await privateCompile;
  const file = path.join(directory, `private-fixture-${requestCount++}.json`); writeFileSync(file, JSON.stringify(fixture));
  try { return (await exec(privateBinary, ["-test.run", `^${test}$`, "-test.v", "-test.count=1"], { cwd: backend, env: { ...process.env, GOMAXPROCS: "2", NFT_MARKET_PRIVATE_BROWSER_FIXTURE: file }, timeout: 90_000, maxBuffer: 4 * 1024 * 1024 })).stdout; }
  catch (error) { const output = error as { stdout?: string; stderr?: string }; throw new Error(`Native Flipr actual private fixture failed: ${output.stdout ?? String(error)}\n${output.stderr ?? ""}`); }
  finally { rmSync(file, { force: true }); }
}
function privateFixture(env: { intent: TxIntent; wallet: BuildWallet; rows: PublicUTxO[] }, built?: { cbor: string; hash: string }) {
  return { release, protocol, rows: env.rows, tip: Number(Time.unixTimeToSlot(BigInt(Date.now()), mainnet.slotConfig)), request: { cbor: built?.cbor ?? "", bodyHash: built?.hash ?? "", intent: env.intent, wallet: { changeAddress: env.wallet.changeAddress, addresses: env.wallet.addresses } }, loyalty: env.intent.kind === "buy", seeds: [Buffer.from(seed, "hex").toString("base64")] };
}
async function privatePrepare<T extends { intent: TxIntent; wallet: BuildWallet; rows: PublicUTxO[] }>(env: T) {
  const output = await privateRun(privateFixture(env), "TestBrowserForeignPreparedFixture"), row = output.split("\n").find(row => row.startsWith("PREPARED_INTENT:"));
  if (!row) throw new Error(output);
  env.intent = JSON.parse(row.slice("PREPARED_INTENT:".length)) as TxIntent;
  return env;
}

async function recoveryEnvironment(nonstandard = false) {
  const data = c([hexToBytes(buyerKey), nonstandard ? -7n : 1001n, hexToBytes(nftUnit.slice(0, 56)), hexToBytes(nftUnit.slice(56)), hexToBytes("22".repeat(28)), nonstandard ? -1n : 100n, hexToBytes(paymentPolicy), new Uint8Array(), hexToBytes("55".repeat(28)), 5n]);
  const raw = Data.toCBORHex(data), hash = bytesToHex(blake2b(hexToBytes(raw), { dkLen: 32 }));
  const source: PublicUTxO = { ...sourceRef, address: sourceAddress, lovelace: "7000000", assets: [{ unit: nftUnit, quantity: "1" }, ...(nonstandard ? [{ unit: otherUnit, quantity: "17" }] : [])], datumType: "hash", datumHash: hash, datum: raw };
  const rows: PublicUTxO[] = [source, { txHash: "a1".repeat(32), index: 0, address: buyer, lovelace: "500000000", assets: [{ unit: paymentPolicy, quantity: "123" }] }, { txHash: "b1".repeat(32), index: 0, address: buyer, lovelace: "60000000", assets: [] }, { txHash: "b2".repeat(32), index: 0, address: buyer, lovelace: "60000000", assets: [] }];
  const api = { protocol: async () => protocol, chainContext: async () => { const slot = Time.unixTimeToSlot(BigInt(Date.now()), mainnet.slotConfig).toString(); return { network: "mainnet", slot, blockSlot: slot, unixTimeMs: Date.now().toString() }; }, script: async () => ({ language: "PlutusV1" as const, cbor: deployments.profiles.find(p => p.id === "flipr-v2")!.cbor }), datum: async () => ({ cbor: raw }), utxos: async ({ body }: { body: { refs?: Array<{ txHash: string; index: number }>; addresses?: string[]; address?: string; unit?: string } }) => rows.filter(row => body.refs ? body.refs.some(ref => ref.txHash === row.txHash && ref.index === row.index) : body.addresses ? body.addresses.includes(row.address) : body.address ? body.address === row.address : row.assets.some(a => a.unit === body.unit)), evaluate: async ({ body }: { body: { cbor: string } }) => evaluate(body.cbor, rows) };
  const client = makePublicChainClient(api as unknown as PublicAPI, "mainnet"), utxo = decodeUTxO(source), witness = authenticateDatum(raw, hash), settlement = planFliprNativeRecoverySettlement({ utxo, witness, ownerAddress: buyer, network: "mainnet", protocol: await client.getProtocolParameters() });
  const listing: Listing = { id: "flipr-native-cancel", chain: "cardano", venue: "flipr", marketProfile: "flipr-v2", marketAddress: sourceAddress, marketOwnerKey: buyerKey, utxo: sourceRef, asset: { unit: nftUnit, policyId: nftUnit.slice(0, 56), assetName: nftUnit.slice(56), quantity: "1" }, collectionPolicyId: nftUnit.slice(0, 56), seller: addressFromPaymentStake(buyerKey, null, "mainnet"), priceLovelace: "0", marketTerms: settlement.terms, name: "Native Flipr owner recovery", image: "", ...(nonstandard ? { recoveryOnly: true } : { nativePrice: { policyId: paymentPolicy, assetName: "", quantity: "1001", anyToken: false }, priceAssets: [{ unit: paymentPolicy, quantity: "1001" }] }) };
  const intent: TxIntent = { kind: "unlist", chain: "cardano", venue: "flipr", aggroService: false, description: "Cancel exact native Flipr source", notes: [], payouts: fliprNativeRecoveryPresentation(settlement, buyer), build: { action: "unlist", listings: [listing] } };
  const wallet: BuildWallet = { changeAddress: buyer, addresses: [buyer], operationWalletSpends: new Map(), operationServiceRequired: false, expectedServiceAddress: release.serviceAddress, expectedServiceLovelace: 0n };
  return { client, source, rows, raw, utxo, witness, listing, settlement, wallet, intent, available: rows.filter(row => row.address === buyer).map(decodeUTxO) };
}

describe("native Flipr browser construction and independent final-body checks", () => {
  it.skipIf(!hasDB).each([
    {name:"bb",incidental:[{unit:"00".repeat(28),quantity:"18446744073709551615"},{unit:"00".repeat(28)+"41",quantity:"7"}]},
    {name:"",incidental:[{unit:paymentPolicy,quantity:"18446744073709551615"}]},
    {name:"bb",incidental:[{unit:paymentPolicy+"bb",quantity:"18446744073709551615"}]},
    {name:"",quantity:1001n,sourceADA:500000n,royaltyKey:"11".repeat(28),incidental:[{unit:paymentPolicy,quantity:"7"},{unit:"00".repeat(28),quantity:"1"}]},
  ])("incidental native source privately binds full maker refund and exact raw price ($name)",async options=>{
    const env=await privatePrepare(await environment(options)),built=await build(env),tx=decodeDatumTransaction(built.cbor);
    const listing=env.intent.build?.action==="buy"?env.intent.build.listings[0]!:null;
    expect(listing?.marketOrder?.offered).toEqual([{unit:nftUnit,quantity:"1"}]);
    const refund=tx.body.outputs[env.settlement.outputs.findIndex(p=>p.label==="Source escrow returned to owner")]!;
    for(const asset of options.incidental)expect(Assets.getByUnit(refund.assets,asset.unit)).toBe(BigInt(asset.quantity));
    expect(paymentKeyHashHex(Address.toBech32(refund.address))).toBe("11".repeat(28));
    expect(BigInt(env.listing.priceAssets![0]!.quantity)).toBe(env.settlement.plan.nominalQuantity);
    const authorized=await privateRun(privateFixture(env,built),"TestBrowserProducedTransactionFixture");
    expect(authorized).toContain("LEGACY_AUTHORIZATION: exact one-signer body; private witness mandatory");expect(authorized).toContain("PASS");
  },180000);

  it.skipIf(!hasDB)("incidental source rejects diverted or reused escrow, stale manifests and mixed source batches",async()=>{
    const env=await privatePrepare(await environment({name:"",incidental:[{unit:paymentPolicy,quantity:"18446744073709551615"},{unit:"00".repeat(28),quantity:"7"}]})),built=await build(env),tx=decodeDatumTransaction(built.cbor),parameters=await env.client.getProtocolParameters();
    const index=env.settlement.outputs.findIndex(p=>p.label==="Source escrow returned to owner"),refund=tx.body.outputs[index]!;
    for(const changedRefund of [new TxOut.TransactionOutput({...refund,address:Address.fromBech32(buyer)}),new TxOut.TransactionOutput({...refund,assets:Assets.merge(refund.assets,Assets.fromHexStrings(paymentPolicy,"",-1n,0n))})]){
      const body=new TransactionBody.TransactionBody({...tx.body,outputs:tx.body.outputs.map((o,i)=>i===index?changedRefund:o)}),changed=withDatumWitnesses(new Transaction.Transaction({...tx,body}),[env.witness],parameters),altered={cbor:serializeDatumTransaction(changed),hash:TransactionHash.toHex(TransactionBody.toHash(body))};
      await expect(privateRun({...privateFixture(env,altered),validateOnly:true},"TestBrowserProducedTransactionFixture")).rejects.toThrow();
      await expect(assertFinalFliprNativeOperation(env.client,changed,env.wallet,env.operation)).rejects.toThrow(/complete Value|refund/);
    }
    // Preserve the whole source refund while reusing it as seller consideration.
    // Moving the separate price to buyer change conserves the entire Value.
    const seller=tx.body.outputs[0]!,price=Assets.getByUnit(seller.assets,paymentPolicy),changeIndex=tx.body.outputs.map((o,i)=>Address.toBech32(o.address)===buyer&&Assets.getByUnit(o.assets,nftUnit)===0n&&Assets.getByUnit(o.assets,paymentPolicy)>0n?i:-1).filter(i=>i>=0).at(-1)!;
    const body=new TransactionBody.TransactionBody({...tx.body,outputs:tx.body.outputs.map((o,i)=>i===0?new TxOut.TransactionOutput({...o,assets:Assets.fromLovelace(Assets.lovelaceOf(o.assets))}):i===changeIndex?new TxOut.TransactionOutput({...o,assets:Assets.merge(o.assets,Assets.fromHexStrings(paymentPolicy,"",price,0n))}):o)}),changed=withDatumWitnesses(new Transaction.Transaction({...tx,body}),[env.witness],parameters),altered={cbor:serializeDatumTransaction(changed),hash:TransactionHash.toHex(TransactionBody.toHash(body))};
    await expect(privateRun({...privateFixture(env,altered),validateOnly:true},"TestBrowserProducedTransactionFixture")).rejects.toThrow();
    await expect(assertFinalFliprNativeOperation(env.client,changed,env.wallet,env.operation)).rejects.toThrow(/complete Value|refund/);
    const stale=await environment({name:"",incidental:[{unit:paymentPolicy,quantity:"7"}]});stale.listing.marketOrder!.source.value.assets![0]!.quantity="6";
    await expect(build(stale)).rejects.toThrow(/complete source review/);
    const reused=await environment({name:"",incidental:[{unit:paymentPolicy,quantity:"7"}]});reused.wallet.operationWalletSpends!.set("a1".repeat(32)+"#0",new Set([paymentPolicy]));
    await expect(build(reused)).rejects.toThrow(/already selected/);
    const missing=await environment({name:"",incidental:[{unit:paymentPolicy,quantity:"18446744073709551615"}]});missing.available=missing.available.filter(u=>Assets.getByUnit(u.assets,paymentPolicy)===0n);
    await expect(build(missing)).rejects.toThrow(/lacks.*consideration/);
    const batch=await environment({name:"",incidental:[{unit:paymentPolicy,quantity:"7"}]});if(batch.intent.build?.action!=="buy")throw new Error();batch.intent.build.listings.push({...batch.listing,utxo:{...sourceRef,index:1}});
    await expect(build(batch)).rejects.toThrow(/one.*mainnet/);
  },180000);

  it.each([
    { title: "named price above 2^53", options: {} },
    { title: "empty payment name", options: { name: "" } },
    { title: "original eight-byte field count", options: { wideWire: true } },
    { title: "royalty-owner alias and refund minimum top-up", options: { royaltyKey: "11".repeat(28), quantity: 1001n, sourceADA: 500000n } },
    { title: "zero seller token proceeds", options: { quantity: 1000n, royaltyRate: 980n } },
  ])("balances and executes the exact V1 program: $title", async ({ options }) => {
    const env = await environment(options), built = await build(env), tx = decodeDatumTransaction(built.cbor), receipt = legacyFeeReceipt(authorizationKey, sourceRef);
    expect(evaluated.at(-1)).toBe(built.cbor);
    expect(datumWitnessPreimages(built.cbor)).toEqual([env.raw]);
    expect(tx.body.requiredSigners?.map(key => KeyHash.toHex(key))).toEqual([buyerKey]);
    expect(tx.body.referenceInputs?.length ?? 0).toBe(0);
    expect(tx.body.inputs.filter(ref => ["a1".repeat(32), "a2".repeat(32)].includes(TransactionHash.toHex(ref.transactionId)))).toHaveLength(2);
    const delivery = tx.body.outputs.filter(output => Assets.getByUnit(output.assets, nftUnit) === 1n);
    expect(delivery).toHaveLength(1); expect(Address.toBech32(delivery[0]!.address)).toBe(buyer); expect(Assets.getByUnit(delivery[0]!.assets, receipt.unit)).toBe(1n);
    expect(tx.body.mint && Mint.getByHex(tx.body.mint, receipt.policy, receipt.unit.slice(56))).toBe(1n);
    expect(tx.witnessSet.nativeScripts?.map(script => NativeScripts.toCBORHex(script))).toEqual([receipt.cbor]);
    const change = tx.body.outputs.filter(output => Address.toBech32(output.address) === buyer);
    expect(change.reduce((sum, output) => sum + Assets.getByUnit(output.assets, env.paymentUnit), 0n)).toBe(90n);
    expect(change.reduce((sum, output) => sum + Assets.getByUnit(output.assets, otherUnit), 0n)).toBe(4n);
    expect(env.listing.priceAssets![0]!.quantity).toBe(env.settlement.plan.nominalQuantity.toString());
    expect(BigInt(env.listing.priceLovelace)).toBe(env.settlement.plan.fundingLovelace - env.settlement.nftDeposit);
  }, 180_000);

  it.each(["native-unit", "native-quantity", "native-wildcard", "native-assets", "owner", "nft", "terms", "summary", "missing-funds", "unconnected-funds", "datum-funds", "wrong-release-key"])("rejects stale or incompatible %s before balancing", async scenario => {
    const env = await environment(), finish = vi.fn<typeof finishTransaction>();
    switch (scenario) {
      case "native-unit": env.listing.nativePrice!.assetName = "bc"; break;
      case "native-quantity": env.listing.nativePrice!.quantity = "1"; break;
      case "native-wildcard": env.listing.nativePrice!.anyToken = true; break;
      case "native-assets": env.listing.priceAssets = []; break;
      case "owner": env.listing.marketOwnerKey = "99".repeat(28); break;
      case "nft": env.listing.asset.quantity = "2"; break;
      case "terms": env.listing.marketTerms!.payouts[0]!.lovelace = "1"; break;
      case "summary": env.intent.payouts[0]!.assets = []; break;
      case "missing-funds": env.available = env.available.filter(utxo => Assets.getByUnit(utxo.assets, env.paymentUnit) === 0n); break;
      case "unconnected-funds": env.available = env.available.map(utxo => new UTxO.UTxO({ ...utxo, address: Address.fromBech32(addressFromPaymentStake("99".repeat(28), null, "mainnet")) })); break;
      case "datum-funds": env.available = env.available.map(utxo => new UTxO.UTxO({ ...utxo, datumOption: DatumHash.fromHex("ff".repeat(32)) })); break;
      case "wrong-release-key": env.wallet.feeQuote!.feeAuthorizationKeyHash = "99".repeat(28); break;
    }
    await expect(buildFliprNativeOperation({ ...env, network: "mainnet", finish })).rejects.toThrow();
    expect(finish).not.toHaveBeenCalled();
  });

  it("rejects changed final native payments, escrow, buyer delivery and wallet residuals", async () => {
    const env = await environment(), built = await build(env), tx = decodeDatumTransaction(built.cbor), parameters = await env.client.getProtocolParameters();
    const outputs = tx.body.outputs, nftIndex = env.settlement.outputs.length, refundIndex = env.settlement.outputs.findIndex(output => output.label === "Source escrow returned to owner"), changeIndex = outputs.map((output, index) => Address.toBech32(output.address) === buyer && Assets.getByUnit(output.assets, nftUnit) === 0n ? index : -1).filter(index => index >= 0).at(-1)!;
    const replaceOutput = (index: number, output: TxOut.TransactionOutput) => new TransactionBody.TransactionBody({ ...tx.body, outputs: outputs.map((old, i) => i === index ? output : old) });
    const mutations = [
      ...env.settlement.outputs.flatMap((output, index) => Assets.getByUnit(output.assets, env.paymentUnit) > 0n ? [replaceOutput(index, new TxOut.TransactionOutput({ ...outputs[index]!, assets: Assets.merge(outputs[index]!.assets, Assets.fromHexStrings(paymentPolicy, "bb", -1n, 0n)) }))] : []),
      replaceOutput(refundIndex, new TxOut.TransactionOutput({ ...outputs[refundIndex]!, assets: Assets.merge(outputs[refundIndex]!.assets, Assets.fromLovelace(-1n)) })),
      replaceOutput(nftIndex, new TxOut.TransactionOutput({ ...outputs[nftIndex]!, address: Address.fromBech32(addressFromPaymentStake("99".repeat(28), null, "mainnet")) })),
      replaceOutput(changeIndex, new TxOut.TransactionOutput({ ...outputs[changeIndex]!, address: Address.fromBech32(addressFromPaymentStake("99".repeat(28), null, "mainnet")) })),
      replaceOutput(changeIndex, new TxOut.TransactionOutput({ ...outputs[changeIndex]!, assets: Assets.merge(outputs[changeIndex]!.assets, Assets.fromHexStrings(paymentPolicy, "bb", -1n, 0n)) })),
      new TransactionBody.TransactionBody({ ...tx.body, requiredSigners: [...tx.body.requiredSigners!, KeyHash.fromHex(authorizationKey)] }),
      new TransactionBody.TransactionBody({ ...tx.body, mint: undefined }),
    ];
    for (const body of mutations) {
      const changed = withDatumWitnesses(new Transaction.Transaction({ ...tx, body }), [env.witness], parameters);
      await expect(assertFinalFliprNativeOperation(env.client, changed, env.wallet, env.operation)).rejects.toThrow();
    }
    env.rows[0] = { ...env.source, lovelace: "6999999" };
    await expect(assertFinalFliprNativeOperation(env.client, tx, env.wallet, env.operation)).rejects.toThrow(/unchanged source/);
  }, 180_000);

  it("selects native buys and typed owner cancellation while leaving ordinary ADA buys on their existing path", async () => {
    const env = await environment();
    expect(isFliprNativeBuild(env.intent.build!)).toBe(true);
    expect(isFliprNativeBuild({ action: "unlist", listings: [env.listing] })).toBe(true);
    expect(isFliprNativeBuild({ action: "buy", listings: [{ ...env.listing, nativePrice: undefined, priceAssets: undefined }] })).toBe(false);
    expect(() => planFliprNativeSettlement({ utxo: env.utxo, witness: { ...env.witness, hash: "00".repeat(32) }, buyerAddress: buyer, network: "mainnet", protocol: { coinsPerUtxoByte: 4310n } as Awaited<ReturnType<typeof env.client.getProtocolParameters>>, authorizationKey })).toThrow(/original hash/);
    expect(paymentKeyHashHex(buyer)).not.toBe(FLIPR_FEE_KEY);
  });

  it.each([false, true])("executes typed native owner cancellation and full Value refund (nonstandard=%s)", async nonstandard => {
    const env = await recoveryEnvironment(nonstandard), built = await buildFliprNativeOperation({ ...env, network: "mainnet", finish: finishTransaction }), tx = decodeDatumTransaction(built.cbor);
    expect(tx.body.mint).toBeUndefined(); expect(tx.witnessSet.nativeScripts?.length ?? 0).toBe(0);
    expect(datumWitnessPreimages(built.cbor)).toEqual([env.raw]);
    const refund = tx.body.outputs[0]!;
    expect(Address.toBech32(refund.address)).toBe(buyer); expect(Assets.lovelaceOf(refund.assets)).toBe(7000000n);
    expect(Assets.getByUnit(refund.assets, nftUnit)).toBe(1n); expect(Assets.getByUnit(refund.assets, otherUnit)).toBe(nonstandard ? 17n : 0n);
    const stagedWallet = { changeAddress: env.wallet.changeAddress, addresses: env.wallet.addresses ?? [] };
    const proof = deriveStagedRecoveryProof({ cbor: built.cbor, hash: built.hash, listing: env.listing, wallet: stagedWallet, network: "mainnet" });
    expect(proof).toMatchObject({ sourceUtxo: sourceRef, returnedUtxo: { txHash: built.hash, index: 0 }, unit: nftUnit, address: buyer, lovelace: "7000000" });
    const recovered: PublicUTxO = { ...proof.returnedUtxo, address: proof.address, lovelace: proof.lovelace, assets: proof.assets };
    expect(() => assertStagedRecoveryOutput(proof, [recovered], "mainnet", stagedWallet)).not.toThrow();
    expect(() => assertStagedRecoveryOutput(proof, [{ ...recovered, index: 1 }], "mainnet", stagedWallet)).toThrow(/differs/);
    expect(() => assertStagedRecoveryOutput(proof, [{ ...recovered, lovelace: "6999999" }], "mainnet", stagedWallet)).toThrow(/differs/);
    const changed = withDatumWitnesses(new Transaction.Transaction({ ...tx, body: new TransactionBody.TransactionBody({ ...tx.body, outputs: tx.body.outputs.map((output, index) => index === 0 ? new TxOut.TransactionOutput({ ...output, assets: Assets.fromLovelace(Assets.lovelaceOf(output.assets)) }) : output) }) }), [env.witness], await env.client.getProtocolParameters());
    const from = BigInt(Date.now())/1000n*1000n, until = (BigInt(Date.now())+300000n)/1000n*1000n;
    await expect(assertFinalFliprNativeRecoveryOperation(env.client, changed, env.wallet, { utxo: env.utxo, settlement: env.settlement, validity: { from, until } })).rejects.toThrow(/complete source Value/);
  }, 180_000);

  it.skipIf(!hasDB).each([{ name: "bb" }, { name: "", quantity: 1000n, royaltyRate: 980n }, { name: "bb", quantity: 1001n, wideWire: true }])("privately prepares and validates/signs the exact native buy with a mandatory source-bound authorizer ($name)", async options => {
    const env = await privatePrepare(await environment(options)), built = await build(env);
    const result = await privateRun(privateFixture(env, built), "TestBrowserProducedTransactionFixture");
    expect(result).toContain("LEGACY_AUTHORIZATION: exact one-signer body; private witness mandatory"); expect(result).toContain("PASS");
  }, 180_000);

  it.each([false, true])("privately prepares and validates/signs synthetic native C1 with no fee authority (nonstandard=%s)", async nonstandard => {
    const env = await privatePrepare(await recoveryEnvironment(nonstandard)), built = await buildFliprNativeOperation({ ...env, network: "mainnet", finish: finishTransaction });
    const result = await privateRun(privateFixture(env, built), "TestBrowserProducedTransactionFixture");
    expect(result).toContain("PASS"); expect(result).not.toContain("LEGACY_AUTHORIZATION:");
  }, 180_000);

  it.skipIf(!hasDB)("private validation rejects changed native amounts, refund, NFT/receipt delivery, body authority and source preimage", async () => {
    const env = await privatePrepare(await environment()), built = await build(env), tx = decodeDatumTransaction(built.cbor), parameters = await env.client.getProtocolParameters();
    const refundIndex = env.settlement.outputs.findIndex(output => output.label === "Source escrow returned to owner"), nftIndex = env.settlement.outputs.length;
    const replace = (index: number, output: TxOut.TransactionOutput) => new TransactionBody.TransactionBody({ ...tx.body, outputs: tx.body.outputs.map((current, i) => i === index ? output : current) });
    const bodies = [replace(0, new TxOut.TransactionOutput({ ...tx.body.outputs[0]!, assets: Assets.merge(tx.body.outputs[0]!.assets, Assets.fromHexStrings(paymentPolicy, "bb", -1n, 0n)) })), replace(refundIndex, new TxOut.TransactionOutput({ ...tx.body.outputs[refundIndex]!, assets: Assets.merge(tx.body.outputs[refundIndex]!.assets, Assets.fromLovelace(-1n)) })), replace(nftIndex, new TxOut.TransactionOutput({ ...tx.body.outputs[nftIndex]!, address: Address.fromBech32(addressFromPaymentStake("99".repeat(28), null, "mainnet")) })), new TransactionBody.TransactionBody({ ...tx.body, requiredSigners: [...tx.body.requiredSigners!, KeyHash.fromHex(authorizationKey)] }), new TransactionBody.TransactionBody({ ...tx.body, mint: undefined })];
    for (const body of bodies) {
      const changed = withDatumWitnesses(new Transaction.Transaction({ ...tx, body }), [env.witness], parameters);
      const altered = { cbor: serializeDatumTransaction(changed), hash: TransactionHash.toHex(TransactionBody.toHash(body)) };
      await expect(privateRun(privateFixture(env, altered), "TestBrowserProducedTransactionFixture")).rejects.toThrow();
    }
    const original = env.rows[0]!; env.rows[0] = { ...original, datumHash: "00".repeat(32) };
    await expect(privateRun(privateFixture(env, built), "TestBrowserProducedTransactionFixture")).rejects.toThrow();
  }, 180_000);

  it("private C1 rejects lost source assets, minting, added fee authority and fee quotes", async () => {
    const env = await privatePrepare(await recoveryEnvironment(true)), built = await buildFliprNativeOperation({ ...env, network: "mainnet", finish: finishTransaction }), tx = decodeDatumTransaction(built.cbor), parameters = await env.client.getProtocolParameters(), receipt = legacyFeeReceipt(authorizationKey, sourceRef);
    const bodies = [new TransactionBody.TransactionBody({ ...tx.body, outputs: tx.body.outputs.map((output, index) => index === 0 ? new TxOut.TransactionOutput({ ...output, assets: Assets.merge(output.assets, Assets.fromHexStrings(otherUnit.slice(0,56), otherUnit.slice(56), -1n, 0n)) }) : output) }), new TransactionBody.TransactionBody({ ...tx.body, requiredSigners: [...tx.body.requiredSigners!, KeyHash.fromHex(authorizationKey)] }), new TransactionBody.TransactionBody({ ...tx.body, mint: Mint.fromCBORHex(`a1581c${receipt.policy}a15820${receipt.unit.slice(56)}01`) })];
    for (const body of bodies) {
      const changed = withDatumWitnesses(new Transaction.Transaction({ ...tx, body }), [env.witness], parameters), altered = { cbor: serializeDatumTransaction(changed), hash: TransactionHash.toHex(TransactionBody.toHash(body)) };
      await expect(privateRun(privateFixture(env, altered), "TestBrowserProducedTransactionFixture")).rejects.toThrow();
    }
    const fixture = privateFixture(env, built);
    await expect(privateRun({ ...fixture, request: { ...fixture.request, feeQuoteId: "unexpected-private-quote" } }, "TestBrowserProducedTransactionFixture")).rejects.toThrow();
  }, 180_000);
});
