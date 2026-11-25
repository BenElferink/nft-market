// @vitest-environment node
import { Address, Assets, CBOR, Data, KeyHash, PlutusV1, ScriptHash, Time, Transaction, TransactionBody, TransactionHash, TransactionWitnessSet, TxOut, mainnet } from "@evolution-sdk/evolution";
import type { ContractRelease, PublicUTxO } from "@aggro/api";
import type { Listing, Offer } from "@aggro/types";
import { afterAll, beforeAll, describe, expect, it, vi } from "vitest";
vi.mock("../../../backend/registry/market-profiles.json", async original => {
  const { default: catalog } = await original<{ default: typeof import("../../../backend/registry/market-profiles.json") }>();
  if (process.env.NFT_MARKET_CNFT_AUCTION_ACTUAL_CATALOG === "1" || catalog.profiles.some(p=>p.id==="cnft-v3-auction")) return {default:catalog};
  return { default: { ...catalog, profiles: [...catalog.profiles, { id: "cnft-v3-auction", venue: "cnftio", network: "mainnet", paymentHash: "46940c5c982734e46592c785fe3a2aa56c15327625f11dfa62ef8fc1", language: "PlutusV1", role: "market", abi: "cnft-v3-auction", actions: { buy: false, unlist: false, migrate: false, acceptOffer: false, cancelOffer: false }, migration: "staged", composition: "single-order", maxOrders: 1, evidence: { ticket: "archived NFT-164", reason: "Explicit test-only auction candidate", vectors: [] } }] } };
});
vi.mock("@aggro/types", async original => {
  const actual=await original<typeof import("@aggro/types")>();
  if(process.env.NFT_MARKET_CNFT_AUCTION_ACTUAL_CATALOG === "1") return actual;
  return {...actual,marketProfileByHash:(hash:string,language:string,network:string)=>{const p=actual.marketProfileByHash(hash,language,network);return p?.id==="cnft-v3-auction"?{...p,actions:{...p.actions,settleAuction:true}}:p;}};
});
import auctionProgram from "../test-fixtures/cnft-auction-program.json";
import programs from "../test-fixtures/cnft-protocol-programs.json";
import protocol from "../test-fixtures/mainnet-protocol-2026-10-14.json";
import { createCnftBrowserHarness } from "../test-fixtures/cnft-browser-harness.ts";
import { createForeignGoHarness } from "../test-fixtures/foreign-browser-harness.ts";
import { CNFT_ACTIVITY_NAME, CNFT_ACTIVITY_POLICY, CNFT_BID_POLICY, CNFT_HASHES, cnftValueData } from "./cnft-protocol.ts";
import { CNFT_AUCTION_HASH, type CnftAuctionAction,type CnftAuctionSource } from "./cnft-auction.ts";
import {cnftAuctionState,cnftAuctionBidState,cnftAuctionOrderManifest,cnftAuctionBidOrderManifest} from "./cnft-auction-order.ts";
import { assertFinalCnftAuctionOperation, buildCnftAuctionOperation, prepareCnftAuctionOperation, type CnftAuctionIntent } from "./cnft-auction-browser.ts";
import { buildUnsignedTx, finishTransaction, type BuildWallet } from "./build-tx.ts";
import { approvedReleases } from "./approved-release.ts";
import { compileRelease } from "./release-cli.ts";
import { makePublicChainClient, decodeUTxO, type PublicAPI } from "./public-provider.ts";
import { addressFromPaymentStake, scriptAddressFromHash } from "./scripts.ts";
import { bytesToHex, hexToBytes } from "./hex.ts";
import { decodeDatumTransaction, serializeDatumTransaction, withDatumWitnesses } from "./datum-witness.ts";
import { blake2b } from "@noble/hashes/blake2.js";

const owner = "11".repeat(28), actorKey = "22".repeat(28), previous = "33".repeat(28), fee = "44".repeat(28), boost = "55".repeat(28), nft = "aa".repeat(28) + "41", multi = "ab".repeat(28), incidental = "66".repeat(28) + "61";
const actor = addressFromPaymentStake(actorKey, null, "mainnet"), seller = addressFromPaymentStake(owner, null, "mainnet"), c = (index: number, fields: Data.Data[] = []) => new Data.Constr({ index: BigInt(index), fields }), b = hexToBytes;
const advertised = { lovelace: 0n, assets: [{ unit: nft, quantity: "1" }, { unit: multi, quantity: "7" }] };
let release: ContractRelease, harness: ReturnType<typeof createCnftBrowserHarness>, privateHarness: ReturnType<typeof createForeignGoHarness>; const previousRelease = approvedReleases.mainnet;
beforeAll(() => { release = compileRelease("mainnet", "01".repeat(32) + "#0", "cnft-auction-local-candidate", "79".repeat(28)); approvedReleases.mainnet = release; harness = createCnftBrowserHarness(); privateHarness = createForeignGoHarness({}); }, 60000);
afterAll(() => { harness?.cleanup(); privateHarness?.cleanup(); approvedReleases.mainnet = previousRelease; });
function source(hash: string, datum: Data.Data, lovelace: bigint, assets: PublicUTxO["assets"], index = 0): PublicUTxO {
  const raw = Data.toCBORHex(datum, CBOR.CANONICAL_OPTIONS); return { txHash: "cc".repeat(32), index, address: scriptAddressFromHash(ScriptHash.fromHex(hash), "mainnet"), lovelace: lovelace.toString(), assets, datumType: "hash", datum: raw, datumHash: bytesToHex(blake2b(b(raw), { dkLen: 32 })) };
}
function orderSource(row:PublicUTxO):CnftAuctionSource{return{sourceRef:{txHash:row.txHash,index:row.index},sourceAddress:row.address,datumType:"hash",datumCbor:row.datum!,datumHash:row.datumHash!,inputLovelace:BigInt(row.lovelace),inputAssets:row.assets,network:"mainnet"};}
async function environment(action: CnftAuctionAction, high = true, bidCount = 2, boostOverlap = false) {
  const advertisedValue = boostOverlap ? { ...advertised, assets: [...advertised.assets,{unit:boost+"434e4654",quantity:"2"}].sort((a,b)=>a.unit.localeCompare(b.unit)) } : advertised;
  const now = 1_792_699_200_000n, percentages = new Map<Data.Data, Data.Data>([[b(previous), 25n], [b(fee), 25n], [b(owner), 950n]]);
  const datum = c(0, [b(owner), now - 100000n, now - 10000n, 50000000n, percentages, high ? c(0, [c(0, [b(previous), 100000000n, now - 300000n])]) : c(1), b(CNFT_HASHES["cnft-v3-escrow"]), cnftValueData(advertisedValue), b(CNFT_BID_POLICY), b(CNFT_ACTIVITY_NAME), b(CNFT_ACTIVITY_POLICY), c(0, [b(owner)]), b("434e4654"), b(boost), b(fee)]);
  const auction = source(CNFT_AUCTION_HASH, datum, high ? 103000000n : 3000000n, [...advertisedValue.assets, ...boostOverlap ? [] : [{ unit: boost + "434e4654", quantity: "2" }], { unit: incidental, quantity: "3" }]);
  const bidSource = (key: string, amount: bigint, index: number) => source(CNFT_HASHES["cnft-v3-escrow"], c(0, [b(key), c(0, [amount, cnftValueData(advertisedValue), now - 400000n, now - 200000n + BigInt(index)]), b(CNFT_AUCTION_HASH), b(CNFT_BID_POLICY)]), amount + 3000000n, [{ unit: CNFT_BID_POLICY + CNFT_HASHES["cnft-v3-escrow"], quantity: "1" }, { unit: incidental, quantity: "4" }], index);
  const bids = action === "collect-bids" ? [bidSource(actorKey, 110000000n, 1), bidSource(fee, 120000000n, 2)].slice(0,bidCount) : [];
  const active = action === "emergency-close" ? seller : actor, rows: PublicUTxO[] = [auction, ...bids, ...["e1", "e2", "e3"].map(tx => ({ txHash: tx.repeat(32), index: 0, address: active, lovelace: "80000000", assets: boostOverlap && tx === "e1" ? [{unit:boost+"434e4654",quantity:"2"}] : [] }))];
  const listing: Listing = { id: "cnft-v3-auction:" + auction.txHash + "#0", chain: "cardano", venue: "cnftio", marketProfile: "cnft-v3-auction", marketAddress: auction.address, marketOwnerKey: owner, utxo: { txHash: auction.txHash, index: 0 }, asset: { unit: nft, policyId: nft.slice(0, 56), assetName: nft.slice(56), quantity: "1" }, collectionPolicyId: nft.slice(0, 56), seller, priceLovelace: high ? "100000000" : "50000000", name: "Existing source-bound auction", image: "" };
  const offers: Offer[] = bids.map((row, i) => ({ id: "cnft-bid:" + row.txHash + "#" + row.index, chain: "cardano", venue: "cnftio", marketProfile: "cnft-v3-escrow", marketAddress: row.address, utxo: { txHash: row.txHash, index: row.index }, kind: "asset", policyId: nft.slice(0, 56), assetName: nft.slice(56), amountLovelace: i === 0 ? "110000000" : "120000000", offeror: addressFromPaymentStake(i === 0 ? actorKey : fee, null, "mainnet") }));
  listing.auction=cnftAuctionState(orderSource(auction));listing.marketOrder=cnftAuctionOrderManifest(orderSource(auction));for(const bid of offers){const row=bids.find(r=>r.index===bid.utxo.index)!;bid.auctionBid=cnftAuctionBidState(orderSource(row));bid.marketOrder=cnftAuctionBidOrderManifest(orderSource(row));}
  let intent: CnftAuctionIntent = { kind: "settle-auction", chain: "cardano", venue: "cnftio", aggroService: false, description: "Progress an existing CNFT auction", notes: [], payouts: [], build: { action: "settle-auction", auction: listing, auctionAction: action, bids: offers } };
  const slot = Time.unixTimeToSlot(now, mainnet.slotConfig), wallet: BuildWallet = { changeAddress: active, addresses: [active], operationServiceRequired: false, expectedServiceLovelace: 0n }, evaluations: string[] = [];
  const api = { protocol: async () => protocol, chainContext: async () => ({ network: "mainnet", unixTimeMs: now.toString(), slot: slot.toString(), blockSlot: slot.toString() }), utxos: async ({ body }: { body: { refs?: Array<{ txHash: string; index: number }>; addresses?: string[]; address?: string; unit?: string } }) => rows.filter(r => body.refs ? body.refs.some(ref => ref.txHash === r.txHash && ref.index === r.index) : body.addresses ? body.addresses.includes(r.address) : body.address ? body.address === r.address : true), datum: async ({ path }: { path: { hash: string } }) => { const found = rows.find(r => r.datumHash === path.hash); if (!found?.datum) throw new Error("Source datum unavailable"); return { cbor: found.datum }; }, script: async ({ path }: { path: { hash: string } }) => { const p = path.hash === CNFT_AUCTION_HASH ? auctionProgram : Object.values(programs.programs).find(p => p.hash === path.hash); if (!p) throw new Error("Unknown exact program"); return { language: "PlutusV1", cbor: p.cbor }; }, evaluate: async ({ body }: { body: { cbor: string } }) => { evaluations.push(body.cbor); return harness.evaluate({ cbor: body.cbor, rows }); } };
  const client = makePublicChainClient(api as unknown as PublicAPI, "mainnet");
  const fixture = (built?: { cbor: string; hash: string }) => ({ release, protocol, tip: Number(slot), rows, actualCatalog:process.env.NFT_MARKET_CNFT_AUCTION_ACTUAL_CATALOG === "1", request: { cbor: built?.cbor ?? "", bodyHash: built?.hash ?? "", intent, wallet: { changeAddress: active, addresses: [active] } } });
  const prepared = await privateHarness.run({ ...fixture(), prepare: true }, "TestBrowserCNFTAuctionFixture"), line = prepared.split("\n").find(l => l.startsWith("CNFT_AUCTION_PREPARED:")); if (!line) throw new Error(prepared); intent = JSON.parse(line.slice("CNFT_AUCTION_PREPARED:".length)) as CnftAuctionIntent;
  return { intent, fixture, client, wallet, rows, evaluations, available: rows.filter(r => r.address === active).map(decodeUTxO), active };
}
describe("CNFT exact published coupled Auction/Escrow operations", () => {
  it.each([{ action: "collect-bids" as const, high: true }, { action: "collect-bids" as const, high: false }, { action: "close" as const, high: true }, { action: "close" as const, high: false }, { action: "emergency-close" as const, high: true }])("privately prepares, balances and validates $action high=$high", async ({ action, high }) => {
    const e = await environment(action, high,high?1:2), built = await buildUnsignedTx({...e,network:"mainnet"}), tx = decodeDatumTransaction(built.cbor);
    expect(e.evaluations.at(-1)).toBe(built.cbor); expect(tx.body.requiredSigners?.map(k => KeyHash.toHex(k))).toEqual([Address.fromBech32(e.active).paymentCredential.hash].map(bytesToHex)); expect(tx.witnessSet.nativeScripts?.length ?? 0).toBe(0);
    expect(await privateHarness.run(e.fixture(built), "TestBrowserCNFTAuctionFixture")).toContain("CNFT_AUCTION_VALIDATION:");
    if (action === "collect-bids") { expect(tx.body.outputs[0]!.address.paymentCredential._tag).toBe("ScriptHash"); expect(Assets.getByUnit(tx.body.outputs[0]!.assets, nft)).toBe(1n); } else expect(tx.body.outputs.some(o => Assets.getByUnit(o.assets, nft) === 1n && o.address.paymentCredential._tag === "KeyHash")).toBe(true);
  }, 180000);
  it("privately binds advertised Boost delivery to separate native actor funding",async()=>{
    const e=await environment("close",true,0,true),built=await buildUnsignedTx({...e,network:"mainnet"});expect(e.intent.build.auction.marketOrder?.offered).toContainEqual({unit:boost+"434e4654",quantity:"2"});expect(e.intent.build.auction.marketOrder?.walletFunding).toEqual([{address:e.active,value:{lovelace:"0",assets:[{unit:boost+"434e4654",quantity:"2"}]}}]);expect(await privateHarness.run(e.fixture(built),"TestBrowserCNFTAuctionFixture")).toContain("CNFT_AUCTION_VALIDATION:");
    const changed=structuredClone(e.intent);delete changed.build.auction.marketOrder!.walletFunding;
    await expect(prepareCnftAuctionOperation(e.client,e.wallet,changed)).rejects.toThrow(/allocation review/);
    const f=e.fixture(built);await expect(privateHarness.run({...f,request:{...f.request,intent:changed}},"TestBrowserCNFTAuctionFixture")).rejects.toThrow(/allocation review/);
  },180000);
  it("rejects changed continuation/refund/mint/actor/review and source Value before signing", async () => {
    const e = await environment("collect-bids",true,1), operation = await prepareCnftAuctionOperation(e.client, e.wallet, e.intent), built = await buildCnftAuctionOperation({ ...e, network: "mainnet", finish: finishTransaction }), tx = decodeDatumTransaction(built.cbor), parameters = await e.client.getProtocolParameters();
    const bodies = [new TransactionBody.TransactionBody({ ...tx.body, outputs: tx.body.outputs.map((o, i) => i === 0 ? new TxOut.TransactionOutput({ ...o, assets: Assets.merge(o.assets, Assets.fromLovelace(-1n)) }) : o) }), new TransactionBody.TransactionBody({ ...tx.body, mint: undefined }), new TransactionBody.TransactionBody({ ...tx.body, requiredSigners: [KeyHash.fromHex(owner)] }), new TransactionBody.TransactionBody({ ...tx.body, outputs: tx.body.outputs.map((o, i) => i === 1 ? new TxOut.TransactionOutput({ ...o, address: Address.fromBech32(actor) }) : o) })];
    for (const body of bodies) { const changed = withDatumWitnesses(new Transaction.Transaction({ ...tx, body }), operation.datums, parameters), cbor = serializeDatumTransaction(changed); await expect(assertFinalCnftAuctionOperation(e.client, changed, e.wallet, operation)).rejects.toThrow(); await expect(privateHarness.run(e.fixture({ cbor, hash: TransactionHash.toHex(TransactionBody.toHash(body)) }), "TestBrowserCNFTAuctionFixture")).rejects.toThrow(); }
    for(const mutate of [
      (v:CnftAuctionIntent)=>{v.build.auction.auction!.highest!.amountLovelace="1";},
      (v:CnftAuctionIntent)=>{v.build.auction.marketOrder!.source.value.lovelace="1";},
      (v:CnftAuctionIntent)=>{v.build.auction.marketOrder!.sourceAllocations![0]!.value.lovelace="1";},
      (v:CnftAuctionIntent)=>{v.build.bids![0]!.auctionBid!.wantedValue.assets![0]!.quantity="2";},
    ]){const changed=structuredClone(e.intent);mutate(changed);await expect(prepareCnftAuctionOperation(e.client,e.wallet,changed)).rejects.toThrow(/review changed/);const f=e.fixture(built);await expect(privateHarness.run({...f,request:{...f.request,intent:changed}},"TestBrowserCNFTAuctionFixture")).rejects.toThrow(/review changed/);}
    const unrelated = new PlutusV1.PlutusV1({bytes:hexToBytes(programs.programs.direct.cbor)}), changedWitness = new Transaction.Transaction({...tx,witnessSet:new TransactionWitnessSet.TransactionWitnessSet({...tx.witnessSet,plutusV1Scripts:[...tx.witnessSet.plutusV1Scripts??[],unrelated]})});
    await expect(assertFinalCnftAuctionOperation(e.client, changedWitness, e.wallet, operation)).rejects.toThrow(/program/);
    await expect(privateHarness.run(e.fixture({cbor:serializeDatumTransaction(changedWitness),hash:built.hash}), "TestBrowserCNFTAuctionFixture")).rejects.toThrow();
    await expect(privateHarness.run({...e.fixture(built),noAdmission:true}, "TestBrowserCNFTAuctionFixture")).rejects.toThrow(/catalog/);
    const source=e.rows[0]!;source.lovelace=(BigInt(source.lovelace)-1n).toString();
    await expect(assertFinalCnftAuctionOperation(e.client, tx, e.wallet, operation)).rejects.toThrow(/Value/);
    await expect(privateHarness.run(e.fixture(built), "TestBrowserCNFTAuctionFixture")).rejects.toThrow();
    source.lovelace=(BigInt(source.lovelace)+1n).toString();
    e.intent.build.auction.asset={unit:incidental,policyId:incidental.slice(0,56),assetName:incidental.slice(56),quantity:"3"};e.intent.build.auction.collectionPolicyId=incidental.slice(0,56);
    await expect(prepareCnftAuctionOperation(e.client,e.wallet,e.intent)).rejects.toThrow(/advertised asset/);
    await expect(privateHarness.run({...e.fixture(),prepare:true}, "TestBrowserCNFTAuctionFixture")).rejects.toThrow(/advertised Value/);
    e.intent.build.auction.asset={unit:nft,policyId:nft.slice(0,56),assetName:nft.slice(56),quantity:"1"};e.intent.build.auction.collectionPolicyId=nft.slice(0,56);
    e.intent.payouts[0] = { ...e.intent.payouts[0]!, lovelace: "1" }; await expect(buildCnftAuctionOperation({ ...e, network: "mainnet", finish: finishTransaction })).rejects.toThrow(/confirmation/);
  }, 180000);
});
