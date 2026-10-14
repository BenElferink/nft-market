// @vitest-environment node
import { execFile } from "node:child_process";
import { promisify } from "node:util";
const execFileAsync = promisify(execFile);
import { mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { Data, KeyHash, PrivateKey, Time, Transaction, TransactionHash, mainnet } from "@evolution-sdk/evolution";
import type { ContractRelease, PublicUTxO } from "@aggro/api";
import { afterEach, beforeAll, describe, expect, it, vi } from "vitest";
const privateFixture = vi.hoisted(() => ({ releases: {} as Record<string, ContractRelease>, service: "addr1q9dwryatu622vp6nrcs0shvrtzk7nfr55n69438pt6tzmgfzyg3zyg3zyg3zyg3zyg3zyg3zyg3zyg3zyg3zyg3zyg3qm3vv43" }));
vi.mock("@aggro/types", async importOriginal => ({ ...await importOriginal<typeof import("@aggro/types")>(), SERVICE_ADDRESS: privateFixture.service }));
vi.mock("./approved-release.ts", () => ({ approvedReleases: privateFixture.releases }));
import { compileRelease } from "./release-cli.ts";
import { buildUnsignedRegistryTx, registryThreadDatum, REGISTRY_THREAD_NAME, type RegistryBuildAction } from "./registry-build.ts";
import { registryDatum } from "./plutus-data.ts";
import { addressFromPaymentStake, paymentKeyHashHex } from "./scripts.ts";
import { makePublicChainClient, type PublicAPI } from "./public-provider.ts";
const seed = "11".repeat(32), policy = "aa".repeat(28), metadata = "99".repeat(32);
const protocol = { minFeeA: 44, minFeeB: 155381, maxTxSize: 16384, maxValSize: 5000, keyDeposit: "2000000", poolDeposit: "500000000", drepDeposit: "500000000", govActionDeposit: "100000000000", priceMem: 0.0577, priceStep: 0.0000721, maxTxExMem: "14000000", maxTxExSteps: "10000000000", coinsPerUtxoByte: "4310", collateralPercentage: 150, maxCollateralInputs: 3, minFeeRefScriptCostPerByte: 15, costModels: { PlutusV1: { "0": 1 }, PlutusV2: { "0": 1 }, PlutusV3: { "0": 1 } } };
beforeAll(() => { privateFixture.releases.mainnet = compileRelease("mainnet", "01".repeat(32) + "#0", "private-registry-signature-fixture"); }, 60000);
afterEach(() => vi.useRealTimers());
function fixture(action: RegistryBuildAction["action"]) {
 const release = privateFixture.releases.mainnet!;
 const wallet = addressFromPaymentStake(KeyHash.toHex(KeyHash.fromPrivateKey(PrivateKey.fromHex(seed))), "22".repeat(28), "mainnet");
 const funding: PublicUTxO = { txHash: "01".repeat(32), index: 0, address: wallet, lovelace: "500000000", assets: [] }, collateral: PublicUTxO = { txHash: "02".repeat(32), index: 0, address: wallet, lovelace: "10000000", assets: [] };
 const root: PublicUTxO = { txHash: "03".repeat(32), index: 0, address: release.scripts.registry.address, lovelace: "3000000", assets: [{ unit: release.scripts.registry.hash + REGISTRY_THREAD_NAME, quantity: "1" }], datumType: "inline", datum: Data.toCBORHex(registryThreadDatum("bb".repeat(28))) };
 const record: PublicUTxO = { txHash: "04".repeat(32), index: 0, address: release.scripts.registry.address, lovelace: "4000000", assets: [{ unit: release.scripts.registry.hash + policy, quantity: "1" }], datumType: "inline", datum: Data.toCBORHex(registryDatum({ policyId: policy, ownerVkh: paymentKeyHashHex(wallet), ownerStake: "22".repeat(28), royaltyBps: 500n, metadataHash: metadata, nextPolicy: "bb".repeat(28) })) };
 const rows = action === "initialize" ? [funding, collateral] : action === "publish" ? [funding, collateral, root] : [funding, collateral, record];
 const api = { chainContext: async () => ({ network: "mainnet", slot: Time.unixTimeToSlot(BigInt(Date.now()),mainnet.slotConfig).toString(), blockSlot: Time.unixTimeToSlot(BigInt(Date.now()),mainnet.slotConfig).toString(), unixTimeMs: Date.now().toString() }),
  protocol: vi.fn(async () => protocol),
  utxos: vi.fn(async (input: { body: { address?: string; addresses?: string[]; refs?: Array<{ txHash: string; index: number }>; unit?: string } }) => rows.filter(row => input.body.addresses ? input.body.addresses.includes(row.address) : input.body.address ? row.address === input.body.address : input.body.unit ? row.assets.some(asset => asset.unit === input.body.unit) : input.body.refs?.some(ref => ref.txHash === row.txHash && ref.index === row.index))),
  evaluate: vi.fn(async (input: { body: { cbor: string } }) => { const tx = Transaction.fromCBORHex(input.body.cbor); const active = tx.body.inputs.findIndex(ref => rows.some(row => row.address === release.scripts.registry.address && row.txHash === TransactionHash.toHex(ref.transactionId))); const result = active >= 0 ? [{ tag: "spend", index: active, memory: "1000", cpu: "5000" }] : []; if (tx.body.mint) result.push({ tag: "mint", index: 0, memory: "1000", cpu: "5000" }); return result; }),
 };
 const client = makePublicChainClient(api as unknown as PublicAPI, "mainnet");
 const newOwnerAddress = addressFromPaymentStake("55".repeat(28), "66".repeat(28), "mainnet");
 const operation: RegistryBuildAction = action === "initialize" ? { action } : action === "publish" ? { action, policyId: policy, royaltyBps: 500n, metadataHash: metadata, predecessor: { txHash: root.txHash, index: root.index } } : action === "update" ? { action, policyId: policy, royaltyBps: 750n, metadataHash: "88".repeat(32) } : { action, policyId: policy, newOwnerAddress };
 return { release, wallet, rows, api, client, operation };
}
async function validateAndSubmitInGo(input: ReturnType<typeof fixture>, built: { cbor: string; hash: string }) {
 const directory = mkdtempSync(path.join(tmpdir(), "nft-market-private-registry-"));
 try {
  const file = path.join(directory, "fixture.json");
  writeFileSync(file, JSON.stringify({ release: input.release, registryRequest: { cbor: built.cbor, bodyHash: built.hash, operation: input.operation, wallet: { changeAddress: input.wallet, addresses: [input.wallet] } }, rows: input.rows, protocol, tip: Number(Time.unixTimeToSlot(BigInt(Date.now()), mainnet.slotConfig)), seed: Buffer.from(seed, "hex").toString("base64") }, (_key, value: unknown) => typeof value === "bigint" ? value.toString() : value));
  let result: string; try { result = (await execFileAsync(process.env.GO_TEST_BINARY ?? "go", ["test", "./internal/transactions", "-run", "^TestBrowserProducedTransactionFixture$", "-count=1", "-v"], { cwd: path.resolve(import.meta.dirname, "../../../backend"), env: { ...process.env, NFT_MARKET_PRIVATE_BROWSER_FIXTURE: file }, encoding: "utf8", timeout: 60000 })).stdout; } catch (error) { throw new Error(`Private Go registry validation failed: ${error && typeof error === "object" && "stdout" in error ? String(error.stdout) : String(error)}`); }
  expect(result).toContain("PASS");
 } finally { rmSync(directory, { recursive: true, force: true }); }
}
describe("actual browser operator construction → private Go validation/signature", () => {
 for (const action of ["initialize", "publish", "update", "transfer", "claim"] as const) it(`balances and signs ${action} against actual private Aiken parameters`, async () => {
  vi.useFakeTimers({ toFake: ["Date"] }); vi.setSystemTime(new Date("2026-10-13T12:00:00Z"));
  const f = fixture(action), built = await buildUnsignedRegistryTx({ operation: f.operation, client: f.client, network: "mainnet", wallet: { changeAddress: f.wallet, addresses: [f.wallet] } });
  expect(f.api.evaluate).toHaveBeenCalled(); expect(built.hash).toMatch(/^[a-f0-9]{64}$/); await validateAndSubmitInGo(f, built);
 }, 90000);
});
