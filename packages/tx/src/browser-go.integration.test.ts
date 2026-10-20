// @vitest-environment node
import { execFile } from "node:child_process";
import { promisify } from "node:util";
const execFileAsync = promisify(execFile);
import { mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { Data, KeyHash, PrivateKey, Time, Transaction, TransactionHash, mainnet } from "@evolution-sdk/evolution";
import type { PublicUTxO } from "@aggro/api";
import type { Listing, Offer, TxIntent } from "@aggro/types";
import { afterEach, describe, expect, it, vi } from "vitest";
import releases from "../test-fixtures/releases.json";
import { applyFeeQuote, type FeeQuote } from "./fees.ts";
import { buildUnsignedTx } from "./build-tx.ts";
import { listIntent, buyIntent, unlistIntent, updatePriceIntent, offerIntent, cancelOfferIntent, acceptOfferIntent, rejectOfferIntent } from "./intents.ts";
import { addressFromPaymentStake, paymentKeyHashHex } from "./scripts.ts";
import { askDatum, bidDatum, registryDatum } from "./plutus-data.ts";
import { makePublicChainClient, type PublicAPI } from "./public-provider.ts";
import { databaseBackedIntegrationEnabled } from "./integration-prerequisites.ts";
const hasTestDatabase = databaseBackedIntegrationEnabled();
const seed = "11".repeat(32), policy = "ab".repeat(28), name = "41", unit = policy + name;
const protocol = { minFeeA: 44, minFeeB: 155381, maxTxSize: 16384, maxValSize: 5000, keyDeposit: "2000000", poolDeposit: "500000000", drepDeposit: "500000000", govActionDeposit: "100000000000", priceMem: 0.0577, priceStep: 0.0000721, maxTxExMem: "14000000", maxTxExSteps: "10000000000", coinsPerUtxoByte: "4310", collateralPercentage: 150, maxCollateralInputs: 3, minFeeRefScriptCostPerByte: 15, costModels: { PlutusV1: { "0": 1 }, PlutusV2: { "0": 1 }, PlutusV3: { "0": 1 } } };
afterEach(() => vi.useRealTimers());
async function runGoFixture(input: { cbor: string; hash: string; intent: TxIntent; wallet: string; rows: PublicUTxO[]; loyalty?: boolean }) {
 const directory = mkdtempSync(path.join(tmpdir(), "nft-market-private-browser-"));
 try {
  const file = path.join(directory, "fixture.json"); writeFileSync(file, JSON.stringify({ loyalty: input.loyalty, release: releases.mainnet, request: { cbor: input.cbor, bodyHash: input.hash, intent: input.intent, wallet: { changeAddress: input.wallet, addresses: [input.wallet] } }, rows: input.rows, protocol, tip: Number(Time.unixTimeToSlot(BigInt(Date.now()), mainnet.slotConfig)), seed: Buffer.from(seed, "hex").toString("base64") }));
  let result: string; try { result = (await execFileAsync(process.env.GO_TEST_BINARY ?? "go", ["test", "./internal/transactions", "-run", "^TestBrowserProducedTransactionFixture$", "-count=1", "-v"], { cwd: path.resolve(import.meta.dirname, "../../../backend"), env: { ...process.env, NFT_MARKET_PRIVATE_BROWSER_FIXTURE: file }, encoding: "utf8", timeout: 60000 })).stdout; } catch (error) { throw new Error(`Private Go validation failed: ${error && typeof error === "object" && "stdout" in error ? String(error.stdout) : String(error)}`); }
  expect(result).toContain("PASS");
 } finally { rmSync(directory, { recursive: true, force: true }); }
}
describe("actual public browser builder → private Go validator", () => {
  it("builds a real balanced listing, validates matching confirmation and submits authentic mocked wallet witnesses", async () => {
    vi.useFakeTimers({ toFake: ["Date"] }); vi.setSystemTime(new Date("2026-10-13T12:00:00Z"));
    const key = PrivateKey.fromHex(seed); const wallet = addressFromPaymentStake(KeyHash.toHex(KeyHash.fromPrivateKey(key)), "22".repeat(28), "mainnet");
    const row: PublicUTxO = { txHash: "aa".repeat(32), index: 0, address: wallet, lovelace: "100000000", assets: [{ unit, quantity: "1" }] };
    const registry: PublicUTxO = { txHash:"dd".repeat(32),index:0,address:releases.mainnet.scripts.registry.address,lovelace:"3000000",assets:[{unit:releases.mainnet.scripts.registry.hash+policy,quantity:"1"}],datumType:"inline",datum:Data.toCBORHex(registryDatum({policyId:policy,ownerVkh:paymentKeyHashHex(wallet),ownerStake:"22".repeat(28),royaltyBps:0n,metadataHash:"99".repeat(32)})) };
    const api = { chainContext: async () => ({ network: "mainnet", slot: Time.unixTimeToSlot(BigInt(Date.now()),mainnet.slotConfig).toString(), blockSlot: Time.unixTimeToSlot(BigInt(Date.now()),mainnet.slotConfig).toString(), unixTimeMs: Date.now().toString() }), protocol: vi.fn(async () => protocol), utxos: vi.fn(async (input: {body:{unit?:string;addresses?:string[]}}) => input.body.unit ? [registry] : [row]), evaluate: vi.fn(async () => []), transactionStatus: vi.fn(async () => ({ confirmed: false })) };
    const client = makePublicChainClient(api as unknown as PublicAPI, "mainnet");
    const intent = listIntent([{ unit, quantity: "1", priceLovelace: "50000000", name: "A" }]);
    const built = await buildUnsignedTx({ intent, wallet: { changeAddress: wallet, addresses: [wallet] }, client, network: "mainnet" });
    expect(built.hash).toMatch(/^[a-f0-9]{64}$/); expect(api.utxos).toHaveBeenCalledWith({ body: { addresses: [wallet] } });
    await runGoFixture({ cbor: built.cbor, hash: built.hash, intent, wallet, rows: [row,registry] });
  }, 90000);
 it("builds a script spend with royalties, evaluation and collateral then validates it independently in Go", async () => {
  vi.useFakeTimers({ toFake: ["Date"] }); vi.setSystemTime(new Date("2026-10-13T12:00:00Z"));
  const key = PrivateKey.fromHex(seed), wallet = addressFromPaymentStake(KeyHash.toHex(KeyHash.fromPrivateKey(key)), "22".repeat(28), "mainnet"), seller = addressFromPaymentStake("33".repeat(28), "44".repeat(28), "mainnet"), owner = addressFromPaymentStake("55".repeat(28), "66".repeat(28), "mainnet");
  const ask: PublicUTxO = { txHash: "cc".repeat(32), index: 0, address: releases.mainnet.scripts.ask.address, lovelace: "2000000", assets: [{ unit, quantity: "1" }], datumType: "inline", datum: Data.toCBORHex(askDatum({ maxRoyaltyBps: 2500n, sellerVkh: "33".repeat(28), stakeHex: "44".repeat(28), policyId: policy, assetName: name, price: 100000000n })) };
  const registry: PublicUTxO = { txHash: "dd".repeat(32), index: 0, address: releases.mainnet.scripts.registry.address, lovelace: "3000000", assets: [{ unit: releases.mainnet.scripts.registry.hash + policy, quantity: "1" }], datumType: "inline", datum: Data.toCBORHex(registryDatum({ policyId: policy, ownerVkh: "55".repeat(28), ownerStake: "66".repeat(28), royaltyBps: 500n, metadataHash: "99".repeat(32), nextPolicy: null })) };
  const funding: PublicUTxO = { txHash: "aa".repeat(32), index: 0, address: wallet, lovelace: "500000000", assets: [] }, collateral: PublicUTxO = { txHash: "bb".repeat(32), index: 0, address: wallet, lovelace: "10000000", assets: [] };
  const rows = [funding, collateral, ask, registry];
  const api = { chainContext: async () => ({ network: "mainnet", slot: Time.unixTimeToSlot(BigInt(Date.now()),mainnet.slotConfig).toString(), blockSlot: Time.unixTimeToSlot(BigInt(Date.now()),mainnet.slotConfig).toString(), unixTimeMs: Date.now().toString() }), protocol: vi.fn(async () => protocol), utxos: vi.fn(async (input: { body: { address?: string; addresses?: string[]; unit?: string; refs?: Array<{ txHash: string; index: number }> } }) => rows.filter(row => input.body.addresses ? input.body.addresses.includes(row.address) : input.body.address ? row.address === input.body.address : input.body.unit ? row.assets.some(asset => asset.unit === input.body.unit) : input.body.refs?.some(ref => ref.txHash === row.txHash && ref.index === row.index))), evaluate: vi.fn(async (input: { body: { cbor: string } }) => { const tx = Transaction.fromCBORHex(input.body.cbor); return [{ tag: "spend", index: tx.body.inputs.findIndex(ref => TransactionHash.toHex(ref.transactionId) === ask.txHash), memory: "1000", cpu: "5000" }]; }) };
  const client = makePublicChainClient(api as unknown as PublicAPI, "mainnet"), listing = { id: "ask", chain: "cardano" as const, venue: "aggro" as const, utxo: { txHash: ask.txHash, index: 0 }, asset: { policyId: policy, assetName: name, unit, quantity: "1" }, name: "A", image: "", seller, priceLovelace: "100000000", collectionPolicyId: policy }, intent = buyIntent([listing], { bps: 500n, address: owner });
  const built = await buildUnsignedTx({ intent, wallet: { changeAddress: wallet, addresses: [wallet] }, client, network: "mainnet" });
  expect(api.evaluate).toHaveBeenCalled(); const tx = Transaction.fromCBORHex(built.cbor); expect(tx.body.collateralInputs?.length).toBeGreaterThan(0); await runGoFixture({ cbor: built.cbor, hash: built.hash, intent, wallet, rows });
 }, 90000);

 const variants = [
  ...(["unlist", "update-price", "offer", "cancel-offer", "accept-offer", "reject-offer"] as const).map(action => ({ action, listed: false, collection: false })),
  { action: "offer" as const, listed: false, collection: true },
  { action: "cancel-offer" as const, listed: false, collection: true },
  { action: "accept-offer" as const, listed: false, collection: true },
  { action: "accept-offer" as const, listed: true, collection: false },
  { action: "reject-offer" as const, listed: true, collection: false },
 ];
 for (const { action, listed, collection } of variants) it(`builds ${action}${collection ? " collection bid" : ""}${listed ? " listed NFT" : ""} and independently validates its balanced body and authentic witnesses in Go`, async () => {
  vi.useFakeTimers({ toFake: ["Date"] }); vi.setSystemTime(new Date("2026-10-13T12:00:00Z"));
  const wallet = addressFromPaymentStake(KeyHash.toHex(KeyHash.fromPrivateKey(PrivateKey.fromHex(seed))), "22".repeat(28), "mainnet");
  const other = addressFromPaymentStake("33".repeat(28), "44".repeat(28), "mainnet");
  const ownAsk = action === "unlist" || action === "update-price" || listed;
  const ask: PublicUTxO = { txHash: "cc".repeat(32), index: 0, address: releases.mainnet.scripts.ask.address, lovelace: "2000000", assets: [{ unit, quantity: "1" }], datumType: "inline", datum: Data.toCBORHex(askDatum({ maxRoyaltyBps: 2500n, sellerVkh: ownAsk ? paymentKeyHashHex(wallet) : "33".repeat(28), stakeHex: ownAsk ? "22".repeat(28) : "44".repeat(28), policyId: policy, assetName: name, price: 100000000n })) };
  const ownBid = action === "cancel-offer";
  const bid: PublicUTxO = { txHash: "ee".repeat(32), index: 0, address: releases.mainnet.scripts.bid.address, lovelace: "100000000", assets: [], datumType: "inline", datum: Data.toCBORHex(bidDatum({ offerorVkh: ownBid ? paymentKeyHashHex(wallet) : "33".repeat(28), stakeHex: ownBid ? "22".repeat(28) : "44".repeat(28), ...(collection ? { kind: "collection" as const, policyId: policy } : { kind: "asset" as const, policyId: policy, assetName: name }), amount: 100000000n })) };
  const registry: PublicUTxO = { txHash: "dd".repeat(32), index: 0, address: releases.mainnet.scripts.registry.address, lovelace: "3000000", assets: [{ unit: releases.mainnet.scripts.registry.hash + policy, quantity: "1" }], datumType: "inline", datum: Data.toCBORHex(registryDatum({ policyId: policy, ownerVkh: "55".repeat(28), ownerStake: "66".repeat(28), royaltyBps: 0n, metadataHash: "99".repeat(32), nextPolicy: null })) };
  const funding: PublicUTxO = { txHash: "aa".repeat(32), index: 0, address: wallet, lovelace: "500000000", assets: [] }, collateral: PublicUTxO = { txHash: "bb".repeat(32), index: 0, address: wallet, lovelace: "10000000", assets: [] }, held: PublicUTxO = { txHash: "ff".repeat(32), index: 0, address: wallet, lovelace: "3000000", assets: [{ unit, quantity: "1" }] };
  const rows = [funding, collateral, registry, ...(listed ? [ask, bid] : ownAsk || action === "offer" ? [ask] : action === "accept-offer" || action === "reject-offer" ? [held, bid] : [bid])];
  const listing: Listing = { id: "ask", chain: "cardano", venue: "aggro", utxo: { txHash: ask.txHash, index: 0 }, asset: { policyId: policy, assetName: name, unit, quantity: "1" }, name: "A", image: "", seller: ownAsk ? wallet : other, priceLovelace: "100000000", collectionPolicyId: policy };
  const offer: Offer = { id: "bid", chain: "cardano", venue: "aggro", utxo: { txHash: bid.txHash, index: 0 }, kind: collection ? "collection" : "asset", policyId: policy, ...(collection ? {} : { assetName: name }), amountLovelace: "100000000", offeror: ownBid ? wallet : other };
  const intent = action === "unlist" ? unlistIntent([listing]) : action === "update-price" ? updatePriceIntent(listing, "120000000") : action === "offer" ? offerIntent("100000000", collection ? { kind: "collection", policyId: policy } : { kind: "asset", policyId: policy, assetName: name }, { offeror: wallet, ownerAddress: other, sellerAddress: other, quantity: "1" }) : action === "cancel-offer" ? cancelOfferIntent(offer) : action === "accept-offer" ? acceptOfferIntent(offer, { sellerAddress: wallet, assetUnit: unit, ...(listed ? { listing } : {}) }) : rejectOfferIntent(offer, listed ? { listing } : undefined);
  const api = { chainContext: async () => ({ network: "mainnet", slot: Time.unixTimeToSlot(BigInt(Date.now()),mainnet.slotConfig).toString(), blockSlot: Time.unixTimeToSlot(BigInt(Date.now()),mainnet.slotConfig).toString(), unixTimeMs: Date.now().toString() }), protocol: vi.fn(async () => protocol), utxos: vi.fn(async (input: { body: { address?: string; addresses?: string[]; unit?: string; refs?: Array<{ txHash: string; index: number }> } }) => rows.filter(row => input.body.addresses ? input.body.addresses.includes(row.address) : input.body.address ? row.address === input.body.address : input.body.unit ? row.assets.some(asset => asset.unit === input.body.unit) : input.body.refs?.some(ref => ref.txHash === row.txHash && ref.index === row.index))), evaluate: vi.fn(async (input: { body: { cbor: string } }) => Transaction.fromCBORHex(input.body.cbor).body.inputs.flatMap((ref, index) => rows.some(row => row.txHash === TransactionHash.toHex(ref.transactionId) && row.index === Number(ref.index) && [releases.mainnet.scripts.ask.address, releases.mainnet.scripts.bid.address].includes(row.address)) ? [{ tag: "spend", index, memory: "1000", cpu: "5000" }] : [])) };
  const client = makePublicChainClient(api as unknown as PublicAPI, "mainnet");
  const built = await buildUnsignedTx({ intent, wallet: { changeAddress: wallet, addresses: [wallet] }, client, network: "mainnet" });
  expect(built.hash).toMatch(/^[a-f0-9]{64}$/); await runGoFixture({ cbor: built.cbor, hash: built.hash, intent, wallet, rows });
 }, 90000);

});


for (const action of ["list", "offer"] as const) it.skipIf(!hasTestDatabase)(`builds quoted ${action} with production Go loyalty and persists its candidate before dispatch`, async () => {
  vi.useFakeTimers({ toFake: ["Date"] }); vi.setSystemTime(new Date("2026-10-13T12:00:00Z"));
  const wallet = addressFromPaymentStake(KeyHash.toHex(KeyHash.fromPrivateKey(PrivateKey.fromHex(seed))), "22".repeat(28), "mainnet");
  const other = addressFromPaymentStake("33".repeat(28), "44".repeat(28), "mainnet");
  const funding: PublicUTxO = { txHash: "aa".repeat(32), index: 0, address: wallet, lovelace: "500000000", assets: action === "list" ? [{unit, quantity:"1"}] : [] };
  const held: PublicUTxO = { txHash: "cc".repeat(32), index: 0, address: other, lovelace: "2000000", assets: [{unit,quantity:"1"}] };
  const registry: PublicUTxO = { txHash:"dd".repeat(32),index:0,address:releases.mainnet.scripts.registry.address,lovelace:"3000000",assets:[{unit:releases.mainnet.scripts.registry.hash+policy,quantity:"1"}],datumType:"inline",datum:Data.toCBORHex(registryDatum({policyId:policy,ownerVkh:paymentKeyHashHex(other),ownerStake:"44".repeat(28),royaltyBps:0n,metadataHash:"99".repeat(32)})) };
  const rows = [funding, registry, ...(action === "offer" ? [held] : [])];
  const api = { chainContext:async()=>({network:"mainnet",slot:Time.unixTimeToSlot(BigInt(Date.now()),mainnet.slotConfig).toString(),blockSlot:Time.unixTimeToSlot(BigInt(Date.now()),mainnet.slotConfig).toString(),unixTimeMs:Date.now().toString()}),protocol:async()=>protocol,utxos:async(input:{body:{addresses?:string[];unit?:string;refs?:Array<{txHash:string;index:number}>}})=>rows.filter(row=>input.body.addresses ? input.body.addresses.includes(row.address) : input.body.unit ? row.assets.some(asset=>asset.unit===input.body.unit) : input.body.refs?.some(ref=>ref.txHash===row.txHash&&ref.index===row.index)),evaluate:async()=>[] };
  const base = action === "list" ? listIntent([{unit,quantity:"1",priceLovelace:"50000000",name:"A"}]) : offerIntent("100000000",{kind:"asset",policyId:policy,assetName:name},{offeror:wallet,ownerAddress:other,sellerAddress:other,quantity:"1"});
  const quote: FeeQuote = {id:"client-display-metadata",programId:"browser-program",network:"mainnet",releaseId:releases.mainnet.id,changeAddress:wallet,action,assetCount:1,confirmedCount:0,tier:0,serviceLovelace:"5000000",expiresAt:new Date(Date.now()+300_000).toISOString(),expiresAtSlot:(Time.unixTimeToSlot(BigInt(Date.now()),mainnet.slotConfig)+300n).toString(),identityVerified:false};
  const intent = applyFeeQuote(base,quote);
  const built = await buildUnsignedTx({intent,wallet:{changeAddress:wallet,addresses:[wallet]},client:makePublicChainClient(api as unknown as PublicAPI,"mainnet"),network:"mainnet"});
  const tx = Transaction.fromCBORHex(built.cbor);
  expect(tx.body.requiredSigners?.map(key => KeyHash.toHex(key))).toContain(paymentKeyHashHex(wallet));
  await runGoFixture({...built,intent,wallet,rows,loyalty:true});
},90_000);
