// @vitest-environment node
import { execFile } from "node:child_process";
import { promisify } from "node:util";
const execFileAsync = promisify(execFile);
import { mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { Address, Assets, CBOR, Data, KeyHash, NativeScripts, PrivateKey, ScriptHash, Time, Transaction, TransactionHash, mainnet } from "@evolution-sdk/evolution";
import type { ContractRelease, PublicUTxO } from "@aggro/api";
import { afterEach, beforeAll, describe, expect, it, vi } from "vitest";
const privateFixture = vi.hoisted(() => ({ releases: {} as Record<string, ContractRelease>, service: "addr1q9dwryatu622vp6nrcs0shvrtzk7nfr55n69438pt6tzmgfzyg3zyg3zyg3zyg3zyg3zyg3zyg3zyg3zyg3zyg3zyg3qm3vv43" }));
vi.mock("@aggro/types", async importOriginal => ({ ...await importOriginal<typeof import("@aggro/types")>(), SERVICE_ADDRESS: privateFixture.service }));
vi.mock("./approved-release.ts", () => ({ approvedReleases: privateFixture.releases }));
import { compileRelease } from "./release-cli.ts";
import { buildUnsignedRegistryTx, registryThreadDatum, REGISTRY_THREAD_NAME, type RegistryBuildAction } from "./registry-build.ts";
import { type FeeQuote, type HolderEvidence } from "./fees.ts";
import mainnetProtocol from "../test-fixtures/mainnet-protocol-2026-10-14.json";
import { parseRegistryDatum, registryDatum, serviceTag } from "./plutus-data.ts";
import { addressFromPaymentStake, paymentKeyHashHex } from "./scripts.ts";
import { makePublicChainClient, type PublicAPI } from "./public-provider.ts";
import { databaseBackedIntegrationEnabled } from "./integration-prerequisites.ts";
const hasTestDatabase = databaseBackedIntegrationEnabled();
const seed = "11".repeat(32), policy = "aa".repeat(28), metadata = "99".repeat(32);
const protocol = { minFeeA: 44, minFeeB: 155381, maxTxSize: 16384, maxValSize: 5000, keyDeposit: "2000000", poolDeposit: "500000000", drepDeposit: "500000000", govActionDeposit: "100000000000", priceMem: 0.0577, priceStep: 0.0000721, maxTxExMem: "14000000", maxTxExSteps: "10000000000", coinsPerUtxoByte: "4310", collateralPercentage: 150, maxCollateralInputs: 3, minFeeRefScriptCostPerByte: 15, costModels: { PlutusV1: { "0": 1 }, PlutusV2: { "0": 1 }, PlutusV3: { "0": 1 } } };
const authorizationSeed = "79".repeat(32);
const authorizationKey = KeyHash.toHex(KeyHash.fromPrivateKey(PrivateKey.fromHex(authorizationSeed)));
let legacyRelease: ContractRelease, holderRelease: ContractRelease;
beforeAll(() => {
 legacyRelease = compileRelease("mainnet", "01".repeat(32) + "#0", "private-registry-signature-fixture", undefined, true);
 holderRelease = compileRelease("mainnet", "01".repeat(32) + "#0", "private-holder-registry-fixture", authorizationKey);
 privateFixture.releases.mainnet = legacyRelease;
}, 60000);
afterEach(() => { vi.useRealTimers(); privateFixture.releases.mainnet = legacyRelease; });
function fixture(action: RegistryBuildAction["action"], payerSeed = seed, parameters = protocol) {
 const release = privateFixture.releases.mainnet!;
 const owner = addressFromPaymentStake(KeyHash.toHex(KeyHash.fromPrivateKey(PrivateKey.fromHex(seed))), "22".repeat(28), "mainnet");
 const wallet = addressFromPaymentStake(KeyHash.toHex(KeyHash.fromPrivateKey(PrivateKey.fromHex(payerSeed))), "22".repeat(28), "mainnet");
 const funding: PublicUTxO = { txHash: "01".repeat(32), index: 0, address: wallet, lovelace: "500000000", assets: [] }, collateral: PublicUTxO = { txHash: "02".repeat(32), index: 0, address: wallet, lovelace: "10000000", assets: [] };
 const root: PublicUTxO = { txHash: "03".repeat(32), index: 0, address: release.scripts.registry.address, lovelace: "3000000", assets: [{ unit: release.scripts.registry.hash + REGISTRY_THREAD_NAME, quantity: "1" }], datumType: "inline", datum: Data.toCBORHex(registryThreadDatum("bb".repeat(28))) };
 const record: PublicUTxO = { txHash: "04".repeat(32), index: 0, address: release.scripts.registry.address, lovelace: "4000000", assets: [{ unit: release.scripts.registry.hash + policy, quantity: "1" }], datumType: "inline", datum: Data.toCBORHex(registryDatum({ policyId: policy, ownerVkh: paymentKeyHashHex(owner), ownerStake: "22".repeat(28), royaltyBps: 500n, metadataHash: metadata, nextPolicy: "bb".repeat(28) })) };
 const rows = action === "initialize" ? [funding, collateral] : action === "publish" ? [funding, collateral, root] : [funding, collateral, record];
 const api = { chainContext: async () => ({ network: "mainnet", slot: Time.unixTimeToSlot(BigInt(Date.now()),mainnet.slotConfig).toString(), blockSlot: Time.unixTimeToSlot(BigInt(Date.now()),mainnet.slotConfig).toString(), unixTimeMs: Date.now().toString() }),
  protocol: vi.fn(async () => parameters),
  utxos: vi.fn(async (input: { body: { address?: string; addresses?: string[]; refs?: Array<{ txHash: string; index: number }>; unit?: string } }) => rows.filter(row => input.body.addresses ? input.body.addresses.includes(row.address) : input.body.address ? row.address === input.body.address : input.body.unit ? row.assets.some(asset => asset.unit === input.body.unit) : input.body.refs?.some(ref => ref.txHash === row.txHash && ref.index === row.index))),
  evaluate: vi.fn(async (input: { body: { cbor: string } }) => { const tx = Transaction.fromCBORHex(input.body.cbor); const active = tx.body.inputs.findIndex(ref => rows.some(row => row.address === release.scripts.registry.address && row.txHash === TransactionHash.toHex(ref.transactionId))); const result = active >= 0 ? [{ tag: "spend", index: active, memory: "1000", cpu: "5000" }] : []; if (tx.body.mint) result.push({ tag: "mint", index: 0, memory: "1000", cpu: "5000" }); return result; }),
 };
 const client = makePublicChainClient(api as unknown as PublicAPI, "mainnet");
 const newOwnerAddress = addressFromPaymentStake("55".repeat(28), "66".repeat(28), "mainnet");
 const operation: RegistryBuildAction = action === "initialize" ? { action } : action === "publish" ? { action, policyId: policy, royaltyBps: 500n, metadataHash: metadata, predecessor: { txHash: root.txHash, index: root.index } } : action === "update" ? { action, policyId: policy, royaltyBps: 750n, metadataHash: "88".repeat(32) } : { action, policyId: policy, newOwnerAddress };
 return { release, wallet, owner, addresses: [...new Set([wallet,owner])], seeds:[...new Set([seed,payerSeed])], rows, api, client, operation, protocol: parameters };
}
type HolderPublication = { categories: Array<{ id: string; policyId: string; title: string; nativeScript: string; mintCutoffSlot: number; singleDiscountLovelace: string; batchDiscountLovelace: string }>; evidence: HolderEvidence[] };
async function runGoFixture(input: object, test: string) {
 const directory = mkdtempSync(path.join(tmpdir(), "nft-market-private-registry-"));
 try {
  const file = path.join(directory, "fixture.json");
  writeFileSync(file, JSON.stringify(input, (_key, value: unknown) => typeof value === "bigint" ? value.toString() : value));
  let result: string; try { result = (await execFileAsync(process.env.GO_TEST_BINARY ?? "go", ["test", "./internal/transactions", "-run", `^${test}$`, "-count=1", "-v"], { cwd: path.resolve(import.meta.dirname, "../../../backend"), env: { ...process.env, NFT_MARKET_PRIVATE_BROWSER_FIXTURE: file }, encoding: "utf8", timeout: 60000 })).stdout; } catch (error) { throw new Error(`Private Go registry validation failed: ${error && typeof error === "object" && "stdout" in error ? String(error.stdout) : String(error)}`); }
  expect(result).toContain("PASS");
  return result;
 } finally { rmSync(directory, { recursive: true, force: true }); }
}
async function validateAndSubmitInGo(input: ReturnType<typeof fixture>, built: { cbor: string; hash: string }, loyalty = false, holderPublication?: HolderPublication) {
 const result = await runGoFixture({ loyalty, holderPublication, release: input.release, registryRequest: { cbor: built.cbor, bodyHash: built.hash, operation: input.operation, wallet: { changeAddress: input.wallet, addresses: input.addresses } }, rows: input.rows, protocol: input.protocol, tip: Number(Time.unixTimeToSlot(BigInt(Date.now()), mainnet.slotConfig)), seeds:input.seeds.map(value=>Buffer.from(value,"hex").toString("base64")) }, "TestBrowserProducedTransactionFixture");
 if (holderPublication) expect(result).toContain("HOLDER_PUBLICATION: authorized, submitted, credited once");
}
describe("actual browser operator construction → private Go validation/signature", () => {
 for (const action of ["initialize", "publish", "update", "transfer", "claim"] as const) it(`balances and signs ${action} against actual private Aiken parameters`, async () => {
  vi.useFakeTimers({ toFake: ["Date"] }); vi.setSystemTime(new Date("2026-10-13T12:00:00Z"));
  const f = fixture(action), built = await buildUnsignedRegistryTx({ operation: f.operation, client: f.client, network: "mainnet", wallet: { changeAddress: f.wallet, addresses: [f.wallet] } });
  expect(f.api.evaluate).toHaveBeenCalled(); expect(built.hash).toMatch(/^[a-f0-9]{64}$/); await validateAndSubmitInGo(f, built);
 }, 90000);
});


it.skipIf(!hasTestDatabase)("quoted registry update preserves the owner signer and adds a distinct payer for production Go loyalty",async()=>{
 vi.useFakeTimers({toFake:["Date"]});vi.setSystemTime(new Date("2026-10-13T12:00:00Z"));
 const f=fixture("update","77".repeat(32));
 const quote:FeeQuote={id:"client-display-metadata",programId:"browser-program",network:"mainnet",releaseId:f.release.id,changeAddress:f.wallet,action:"update",assetCount:1,confirmedCount:0,tier:0,serviceLovelace:"5000000",expiresAt:new Date(Date.now()+300_000).toISOString(),expiresAtSlot:(Time.unixTimeToSlot(BigInt(Date.now()),mainnet.slotConfig)+300n).toString(),identityVerified:false};
 const built=await buildUnsignedRegistryTx({operation:f.operation,feeQuote:quote,client:f.client,network:"mainnet",wallet:{changeAddress:f.wallet,addresses:f.addresses}});
 const tx=Transaction.fromCBORHex(built.cbor);
 expect(tx.body.requiredSigners?.map(key => KeyHash.toHex(key))).toEqual(expect.arrayContaining([paymentKeyHashHex(f.owner),paymentKeyHashHex(f.wallet)]));
 await validateAndSubmitInGo(f,built,true);
},90_000);


describe("holder-v1 browser publication → private Go authorization and stable credit", () => {
 for (const categories of [1, 2]) for (const mixed of [false, true]) it.skipIf(!hasTestDatabase)(`publishes with ${categories === 1 ? "one ADA" : "zero"} service fee and ${mixed ? "mixed proof funding" : "reference proofs"}`, async () => {
  vi.useFakeTimers({ toFake: ["Date"] }); vi.setSystemTime(new Date("2026-10-14T12:00:00Z"));
  privateFixture.releases.mainnet = holderRelease;
  const f = fixture("publish", seed, mainnetProtocol), holderSeed = "39".repeat(32);
  const holder = addressFromPaymentStake(KeyHash.toHex(KeyHash.fromPrivateKey(PrivateKey.fromHex(holderSeed))), null, "mainnet");
  f.addresses.push(holder); f.seeds.push(holderSeed);
  // Synthetic native policies and prior credits are private test prerequisites.
  const cutoff = 144121491;
  const configured = Array.from({ length: categories }, (_, index) => {
   const nativeScript = CBOR.toCBORHex([5n, BigInt(cutoff - index)]);
   return { id: `synthetic-publish-${index}`, policyId: ScriptHash.toHex(ScriptHash.fromScript(NativeScripts.fromCBORHex(nativeScript))), title: "Synthetic publication holder", nativeScript, mintCutoffSlot: cutoff - index, singleDiscountLovelace: "1000000", batchDiscountLovelace: "5000000" };
  });
  const evidence: HolderEvidence[] = configured.map((category, index) => ({ categoryId: category.id, policyId: category.policyId, unit: category.policyId + "01", outRef: { txHash: (index ? "ee" : "ff").repeat(32), index: 0 }, holderPaymentKey: paymentKeyHashHex(holder), holderAddress: holder }));
  f.rows.push(...evidence.map(item => ({ ...item.outRef, address: holder, lovelace: mixed ? "500000000" : "3000000", assets: [{ unit: item.unit, quantity: "1" }] })));
  if (mixed) { f.rows[0]!.lovelace = "1000000"; f.rows[1]!.lovelace = "1000000"; }
  f.api.evaluate.mockImplementation(async input => {
   const output = await runGoFixture({ cbor: input.body.cbor, rows: f.rows, protocol: f.protocol }, "TestBrowserScriptEvaluationFixture");
   const line = output.split("\n").find(row => row.startsWith("SCRIPT_EVALUATION:"));
   if (!line) throw new Error(output);
   return JSON.parse(line.slice("SCRIPT_EVALUATION:".length)) as Array<{ tag: string; index: number; memory: string; cpu: string }>;
  });
  const slot = Time.unixTimeToSlot(BigInt(Date.now()), mainnet.slotConfig);
  const quote: FeeQuote = { id: "private-holder-publish", programId: "browser-program", network: "mainnet", releaseId: f.release.id, changeAddress: f.wallet, action: "publish", assetCount: 1, confirmedCount: 300, tier: 3, baseServiceLovelace: "2000000", holderDiscountLovelace: (BigInt(categories) * 1000000n).toString(), serviceLovelace: categories === 1 ? "1000000" : "0", holderCategories: configured.map(category => category.id), holderEvidence: evidence, benefitsConfigVersion: "private-display-metadata", feeAuthorizationKeyHash: authorizationKey, expiresAt: new Date(Date.now() + 300000).toISOString(), expiresAtSlot: (slot + 300n).toString(), identityVerified: true };
  const built = await buildUnsignedRegistryTx({ operation: f.operation, feeQuote: quote, client: f.client, network: "mainnet", wallet: { changeAddress: f.wallet, addresses: f.addresses } });
  const tx = Transaction.fromCBORHex(built.cbor);
  const created = tx.body.outputs.filter(output => Assets.getByUnit(output.assets, f.release.scripts.registry.hash + policy) === 1n);
  expect(created).toHaveLength(1);
  expect(created[0]!.datumOption?._tag).toBe("InlineDatum");
  if (created[0]!.datumOption?._tag !== "InlineDatum") throw new Error("Missing published registry datum");
  expect(parseRegistryDatum(created[0]!.datumOption.data)).toMatchObject({ ownerVkh: paymentKeyHashHex(f.release.serviceAddress), ownerStake: null, royaltyBps: 500n, nextPolicy: "bb".repeat(28) });
  const service = tx.body.outputs.filter(output => output.datumOption?._tag === "InlineDatum" && Data.toCBORHex(output.datumOption.data) === Data.toCBORHex(serviceTag()));
  expect(service).toHaveLength(categories === 1 ? 1 : 0);
  if (service.length) { expect(Assets.lovelaceOf(service[0]!.assets)).toBe(1000000n); expect(Address.toBech32(service[0]!.address)).toBe(f.release.serviceAddress); }
  expect(tx.body.requiredSigners?.map(key => KeyHash.toHex(key))).toEqual(expect.arrayContaining([authorizationKey, paymentKeyHashHex(f.wallet), paymentKeyHashHex(holder)]));
  for (const proof of evidence) {
   const matches = (ref: { transactionId: TransactionHash.TransactionHash; index: bigint }) => TransactionHash.toHex(ref.transactionId) === proof.outRef.txHash && Number(ref.index) === proof.outRef.index;
   expect(tx.body.inputs.some(matches)).toBe(mixed);
   expect(tx.body.referenceInputs?.some(matches) ?? false).toBe(!mixed);
   expect(tx.body.collateralInputs?.some(matches) ?? false).toBe(false);
   if (mixed) expect(tx.body.outputs.filter(output => Address.toBech32(output.address) === f.wallet && !output.datumOption && Assets.getByUnit(output.assets, proof.unit) === 1n)).toHaveLength(1);
  }
  const measured = await f.api.evaluate({ body: { cbor: built.cbor } });
  expect(measured.map(row => row.tag).sort()).toEqual(["mint", "spend"]);
  const redeemers = tx.witnessSet.redeemers!;
  const budgets = redeemers._tag === "RedeemerMap" ? redeemers.toArray() : redeemers.value;
  expect(budgets).toHaveLength(2);
  expect(budgets.reduce((total, row) => total + row.exUnits.mem, 0n)).toBeLessThanOrEqual(BigInt(f.protocol.maxTxExMem));
  expect(budgets.reduce((total, row) => total + row.exUnits.steps, 0n)).toBeLessThanOrEqual(BigInt(f.protocol.maxTxExSteps));
  expect(built.cbor.length / 2 + 3 * 101).toBeLessThan(f.protocol.maxTxSize);
  for (const row of measured) {
   const budget = budgets.find(item => item.tag === row.tag && item.index === BigInt(row.index));
   expect(budget?.exUnits.mem).toBeGreaterThanOrEqual(BigInt(row.memory));
   expect(budget?.exUnits.steps).toBeGreaterThanOrEqual(BigInt(row.cpu));
  }
  await validateAndSubmitInGo(f, built, true, { categories: configured, evidence });
 }, 120000);
});
