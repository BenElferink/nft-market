// @vitest-environment node
import { execFile } from "node:child_process";
import { mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { promisify } from "node:util";
import { Address, Assets, Data, KeyHash, PrivateKey, ScriptHash, Time, Transaction, TransactionBody, TransactionHash, TxOut, mainnet } from "@evolution-sdk/evolution";
import { blake2b } from "@noble/hashes/blake2.js";
import type { ContractRelease, PublicUTxO } from "@aggro/api";
import type { Listing, MarketPaymentSelection, Offer, TxIntent } from "@aggro/types";
import { afterAll, beforeAll, describe, expect, it } from "vitest";
import deployment from "../test-fixtures/jpg-deployments.json";
import protocol from "../test-fixtures/mainnet-protocol-2026-10-14.json";
import { approvedReleases } from "./approved-release.ts";
import { buildUnsignedTx, type BuildWallet } from "./build-tx.ts";
import { authenticateDatum, decodeDatumTransaction, serializeDatumTransaction } from "./datum-witness.ts";
import { JPG_FEE_ADDRESS, JPG_V2_HASH, plutusAddress } from "./jpg-market.ts";
import { jpgValueSourceFromUtxo, parseJpgValueAsk } from "./jpg-value-ask.ts";
import { loadJpgPairedListing } from "./jpg-paired-value-browser-flow.ts";
import { parseJpgPairedSource } from "./jpg-paired-value.ts";
import { parseJpgValueOffer, planJpgValueOffer } from "./jpg-value-offer.ts";
import { bytesToHex, hexToBytes } from "./hex.ts";
import { decodeUTxO, makePublicChainClient, type PublicAPI } from "./public-provider.ts";
import { compileRelease } from "./release-cli.ts";
import { addressFromPaymentStake, scriptAddressFromHash } from "./scripts.ts";
const exec = promisify(execFile), seed = "11".repeat(32), actorKey = KeyHash.toHex(KeyHash.fromPrivateKey(PrivateKey.fromHex(seed))), actor = addressFromPaymentStake(actorKey, "77".repeat(28), "mainnet"), makerKey = "22".repeat(28), maker = addressFromPaymentStake(makerKey, "66".repeat(28), "mainnet"), receiver = addressFromPaymentStake("44".repeat(28), null, "mainnet"), alternate = addressFromPaymentStake("99".repeat(28), null, "mainnet");
const authority = KeyHash.toHex(KeyHash.fromPrivateKey(PrivateKey.fromHex("79".repeat(32)))), policy = "aa".repeat(28), payment = policy, wildcardUnit = policy + "11", second = "bb".repeat(28) + "42", unused = "cc".repeat(28) + "55", ref = { txHash: "88".repeat(32), index: 1 }, sourceAddress = scriptAddressFromHash(ScriptHash.fromHex(JPG_V2_HASH), "mainnet");
const c = (...fields: Data.Data[]) => new Data.Constr({ index: 0n, fields });
let release: ContractRelease, directory: string, compiled: Promise<void> | undefined, next = 0;
const originalRelease = approvedReleases.mainnet;
beforeAll(() => { release = compileRelease("mainnet", "01".repeat(32) + "#0", "jpg-value-offer-candidate", authority); approvedReleases.mainnet = release; directory = mkdtempSync(path.join(tmpdir(), "jpg-value-offer-runtime-")); });
afterAll(() => { approvedReleases.mainnet = originalRelease; if (directory)
    rmSync(directory, { recursive: true, force: true }); });
async function run(fixture: object, test: string) {
    const backend = path.resolve(import.meta.dirname, "../../../backend"), binary = path.join(directory, "transactions.test");
    compiled ??= exec(process.env.GO_TEST_BINARY ?? "go", ["test", "-c", "-p=2", "-o", binary, "./internal/transactions"], { cwd: backend, env: { ...process.env, GOMAXPROCS: "2" }, timeout: 90000, maxBuffer: 4 * 1024 * 1024 }).then(() => undefined);
    await compiled;
    const file = path.join(directory, `fixture-${next++}.json`);
    writeFileSync(file, JSON.stringify(fixture));
    try {
        return (await exec(binary, ["-test.run", `^${test}$`, "-test.v", "-test.count=1"], { cwd: backend, env: { ...process.env, NFT_MARKET_PRIVATE_BROWSER_FIXTURE: file, GOMAXPROCS: "2" }, timeout: 90000, maxBuffer: 4 * 1024 * 1024 })).stdout;
    }
    catch (error) {
        const e = error as {
            stdout?: string;
            stderr?: string;
        };
        throw new Error(`Actual JPG offer fixture failed: ${e.stdout ?? String(error)}\n${e.stderr ?? ""}`);
    }
    finally {
        rmSync(file, { force: true });
    }
}
async function environment(options: {
    single?: boolean;
    max?: boolean;
    wildcard?: boolean;
    sameWildcard?: boolean;
    wildcardOnly?: boolean;
    inline?: boolean;
    cancel?: boolean;
    alternate?: boolean;
    noOwnerPayout?: boolean;
    pointers?: boolean;
    wide?: boolean;
    sourceOnly?: boolean;
    aggregate?: boolean;
    unpriced?: boolean;
} = {}) {
    const pointer = (key: string, script = false) => Address.toBech32(new Address.Address({ networkId: 1, paymentCredential: script ? ScriptHash.fromHex(key) : KeyHash.fromHex(key), pointer: { slot: 2498243, txIndex: 27, certIndex: 3 } }));
    const makerAddress = options.pointers ? pointer(makerKey) : maker, sourceLock = options.pointers ? pointer(JPG_V2_HASH, true) : sourceAddress;
    const exact = options.single ? 1n : options.aggregate ? 2n*0xffffffffffffffffn : options.max ? 0xffffffffffffffffn : 10n, walletAddress = options.cancel ? options.noOwnerPayout ? addressFromPaymentStake(makerKey, null, "mainnet") : makerAddress : actor, targetAddress = options.alternate ? alternate : walletAddress;
    const expected = (p: string, name: string | undefined, amount: bigint, wildcard: bigint, ada: bigint) => new Map<Data.Data, Data.Data>([[hexToBytes(p), c(wildcard, new Map(name === undefined ? [] : [[name ? hexToBytes(name) : new Uint8Array(), amount]]))], ...(ada ? [[new Uint8Array(), c(0n, new Map([[new Uint8Array(), ada]]))] as [
                Data.Data,
                Data.Data
            ]] : [])]);
    const firstExpected = expected(policy, options.wildcardOnly ? undefined : "", exact, options.wildcard || options.wildcardOnly ? 3n : 0n, 7000000n), secondExpected = expected(second.slice(0, 56), second.slice(56), 17n, 0n, 1000000n);
    let raw = Data.toCBORHex(c(hexToBytes(makerKey), [c(plutusAddress(options.noOwnerPayout ? receiver : makerAddress), firstExpected), ...(options.single ? [] : [c(plutusAddress(receiver), secondExpected), c(plutusAddress(JPG_FEE_ADDRESS), new Map([[new Uint8Array(), c(0n, new Map([[new Uint8Array(), 1000000n]]))]]))])]));
    if (options.wide)
        raw = "d8799b0000000000000002" + raw.slice(6, -2);
    const hash = bytesToHex(blake2b(hexToBytes(raw), { dkLen: 32 })), source: PublicUTxO = { ...ref, address: sourceLock, lovelace: "100000000", assets: [], datumType: options.inline ? "inline" : "hash", datumHash: hash, datum: raw };
    const rows: PublicUTxO[] = [source, { txHash: "a1".repeat(32), index: 0, address: targetAddress, lovelace: "40000000", assets: [{ unit: payment, quantity: (options.aggregate ? 0xffffffffffffffffn : exact).toString() }, { unit: second, quantity: "21" }, { unit: unused, quantity: "4" }] }, { txHash: "a2".repeat(32), index: 0, address: walletAddress, lovelace: "40000000", assets: [{ unit: options.sameWildcard ? payment : wildcardUnit, quantity: options.aggregate ? "18446744073709551615" : "8" }] }, { txHash: "b1".repeat(32), index: 0, address: walletAddress, lovelace: "60000000", assets: [] }, { txHash: "b2".repeat(32), index: 0, address: walletAddress, lovelace: "60000000", assets: [] }];
    const askRaw=options.unpriced?Data.toCBORHex(c(hexToBytes(actorKey),[])):Data.toCBORHex(c(hexToBytes(actorKey),[c(plutusAddress(actor),new Map([[hexToBytes(unused.slice(0,56)),c(0n,new Map([[hexToBytes(unused.slice(56)),99n]]))]]))]));
    const askHash=bytesToHex(blake2b(hexToBytes(askRaw),{dkLen:32}));
    const askAssets=options.single?[{unit:payment,quantity:"1"}]:[{unit:payment,quantity:(options.sourceOnly?exact:7n).toString()},{unit:second,quantity:options.sourceOnly?"17":"5"},{unit:unused,quantity:"18446744073709551615"},...((options.wildcard||options.wildcardOnly)&&!options.sameWildcard&&options.sourceOnly?[{unit:wildcardUnit,quantity:"3"}]:[])];
    const ask:PublicUTxO={txHash:"a0".repeat(32),index:0,address:sourceLock,lovelace:"4000000",assets:askAssets,datumType:options.inline?"inline":"hash",datumHash:askHash,datum:askRaw};
    rows.push(ask);
    const askView=jpgValueSourceFromUtxo(decodeUTxO(ask),options.inline?undefined:authenticateDatum(askRaw,askHash)),askOrder=parseJpgPairedSource(askView);
    const focus=askAssets[0]!,listing:Listing={id:"jpg-paired-source",venue:"jpg-v2",chain:"cardano",utxo:{txHash:ask.txHash,index:ask.index},marketProfile:"jpg-v2-swap",marketAddress:sourceLock,marketOwnerKey:actorKey,marketOrder:askOrder.manifest,...(options.unpriced?{recoveryOnly:true}:{}),...(options.single?{nativePrice:parseJpgValueAsk(askView).nativePrice,priceAssets:parseJpgValueAsk(askView).priceAssets}:{}),seller:askOrder.manifest.refundAddress,priceLovelace:askOrder.price.toString(),name:"Complete existing source",image:"",asset:{unit:focus.unit,policyId:focus.unit.slice(0,56),assetName:focus.unit.slice(56),quantity:focus.quantity},collectionPolicyId:focus.unit.slice(0,56)};
    const evaluated: string[] = [], api = { protocol: async () => protocol, chainContext: async () => { const slot = Time.unixTimeToSlot(BigInt(Date.now()), mainnet.slotConfig).toString(); return { network: "mainnet", slot, blockSlot: slot, unixTimeMs: Date.now().toString() }; }, script: async () => ({ language: "PlutusV2" as const, cbor: deployment.profiles.find(p => p.id === "jpg-v2-swap")!.cbor }), datum: async ({path}:{path:{hash:string}}) => ({ cbor: path.hash===askHash?askRaw:raw }), utxos: async ({ body }: {
            body: {
                refs?: Array<{
                    txHash: string;
                    index: number;
                }>;
                addresses?: string[];
                address?: string;
                unit?: string;
            };
        }) => rows.filter(r => body.refs ? body.refs.some(ref => ref.txHash === r.txHash && ref.index === r.index) : body.addresses ? body.addresses.includes(r.address) : body.address ? body.address === r.address : r.assets.some(a => a.unit === body.unit)), evaluate: async ({ body }: {
            body: {
                cbor: string;
            };
        }) => { const output = await run({ cbor: body.cbor, rows, protocol }, "TestBrowserScriptEvaluationFixture"), line = output.split("\n").find(l => l.startsWith("SCRIPT_EVALUATION:")); if (!line)
            throw new Error(output); evaluated.push(body.cbor); return JSON.parse(line.slice("SCRIPT_EVALUATION:".length)); } };
    const client = makePublicChainClient(api as unknown as PublicAPI, "mainnet"), witness = options.inline ? undefined : authenticateDatum(raw, hash), sourceView = jpgValueSourceFromUtxo(decodeUTxO(source), witness), order = parseJpgValueOffer(sourceView), selections: MarketPaymentSelection[] = options.cancel ? [] : options.wildcard || options.wildcardOnly ? [{ payoutIndex: 0, policyId: policy, assets: [{ unit: options.sameWildcard ? payment : wildcardUnit, quantity: "3" }] }] : [], action = options.cancel ? "cancel-offer" as const : "accept-offer" as const, settlement = planJpgValueOffer(sourceView, action, walletAddress, await client.getProtocolParameters(), selections);
    const offer: Offer = { id: "jpg-v2-offer:" + ref.txHash + "#" + ref.index, venue: "jpg-v2", chain: "cardano", utxo: ref, marketProfile: "jpg-v2-swap", marketAddress: sourceLock, marketOrder: order.manifest, marketTerms: settlement.terms, kind: order.kind, policyId: order.policyId, ...(order.kind === "asset" ? { assetName: order.assetName } : {}), amountLovelace: order.price.toString(), offeror: order.manifest.refundAddress };
    const intent: TxIntent = { kind: action, venue: "jpg-v2", chain: "cardano", aggroService: false, description: "Review all requested JPG assets and residual ADA", notes: [], payouts: settlement.presentation, build: action === "accept-offer" ? { action, offer, listing, selectedPayments: selections } : { action, offer } };
    const wallet: BuildWallet = { changeAddress: walletAddress, addresses: [walletAddress, ...(options.alternate ? [alternate] : [])] };
    return { options, rows, source, ask, askRaw, askView, listing, raw, witness, client, api, order, selections, settlement, offer, intent, wallet, evaluated, exact };
}
type Environment = Awaited<ReturnType<typeof environment>>;
function fixture(e: Environment, built?: {
    cbor: string;
    hash: string;
}) { return { release, protocol, rows: e.rows, tip: Number(Time.unixTimeToSlot(BigInt(Date.now()), mainnet.slotConfig)), seed: Buffer.from(seed, "hex").toString("base64"), request: { cbor: built?.cbor ?? "", bodyHash: built?.hash ?? "", intent: e.intent, wallet: { changeAddress: e.wallet.changeAddress, addresses: e.wallet.addresses ?? [] } } }; }
async function build(e: Environment) { const prepared = await run(fixture(e), "TestBrowserForeignPreparedFixture"), line = prepared.split("\n").find(l => l.startsWith("PREPARED_INTENT:")); if (!line)
    throw new Error(prepared); e.intent = JSON.parse(line.slice("PREPARED_INTENT:".length)) as TxIntent; return buildUnsignedTx({ intent: e.intent, wallet: e.wallet, network: "mainnet", client: e.client }); }
describe("JPG complete source plus multi-target existing offer",()=>{
 it.each([{sourceOnly:true},{wildcard:true},{max:true,wildcard:true,sameWildcard:true},{aggregate:true,sameWildcard:true},{inline:true,wildcard:true},{unpriced:true,wildcard:true}])("balanced paired C1 programs and independent private final body $sourceOnly $wildcard $max $aggregate $inline",async options=>{
  const e=await environment(options),built=await build(e),tx=decodeDatumTransaction(built.cbor);
  expect(e.evaluated.at(-1)).toBe(built.cbor);
  expect(tx.body.inputs.some(r=>TransactionHash.toHex(r.transactionId)===e.ask.txHash)).toBe(true);
  expect(await run({...fixture(e,built),validateOnly:true},"TestBrowserProducedTransactionFixture")).toContain("PRIVATE_VALIDATION:");
  const b=e.intent.build;if(b?.action!=="accept-offer"||!b.listing?.marketOrder)throw new Error("paired source manifest absent");
  expect(b.listing.marketOrder.source.value.assets).toEqual(e.askView.inputAssets);
  expect(b.listing.marketOrder.sourceAllocations?.at(-1)?.value.lovelace).toBe("4000000");
  expect(b.listing.marketOrder.sourceAllocations?.at(-1)?.value.assets).toContainEqual({unit:unused,quantity:"18446744073709551615"});
  if(options.sourceOnly)expect(b.listing.marketOrder.walletFunding).toBeUndefined();else expect(b.listing.marketOrder.walletFunding?.length).toBe(1);
  if(options.aggregate)expect(BigInt(b.listing.marketOrder.walletFunding![0]!.value.assets![0]!.quantity)).toBeGreaterThan(0xffffffffffffffffn);
  expect(e.intent.payouts.find(p=>p.label==="Seller")?.lovelace).toBe("91000000");
  expect(tx.body.mint).toBeUndefined();
 },180000);
 it("preserves legacy single-target identity through paired and ordinary-wallet generalized flows",async()=>{
  const e=await environment({single:true}),built=await build(e);
  expect(e.offer.kind).toBe("asset");expect(e.offer.amountLovelace).toBe("100000000");
  expect(e.listing.asset.quantity).toBe("1");expect(e.listing.nativePrice?.quantity).toBe("99");
  expect(e.intent.payouts.find(p=>p.label==="Seller")?.lovelace).toBe("93000000");
  expect(await run({...fixture(e,built),validateOnly:true},"TestBrowserProducedTransactionFixture")).toContain("PRIVATE_VALIDATION:");
  const walletOnly=await environment({single:true});if(walletOnly.intent.build?.action!=="accept-offer")throw new Error("offer absent");delete walletOnly.intent.build.listing;
  const ordinary=await build(walletOnly);expect(await run({...fixture(walletOnly,ordinary),validateOnly:true},"TestBrowserProducedTransactionFixture")).toContain("PRIVATE_VALIDATION:");
 },180000);
 it("refreshes complete original Value for thin source projections and rejects stale focused quantities",async()=>{const e=await environment();const thin={...e.listing,marketOrder:undefined};const fresh=await loadJpgPairedListing(e.client,thin);expect(fresh.marketOrder?.source.value.assets).toEqual(e.askView.inputAssets);expect(fresh.asset.quantity).toBe("7");e.ask.assets[0]!.quantity="6";await expect(loadJpgPairedListing(e.client,thin)).rejects.toThrow(/owner, complete source or recovery terms changed/);});
 it("rejects native supplement shortfall before signing",async()=>{const e=await environment({wildcard:true});for(const row of e.rows)if(row.address===actor)row.assets=[];await expect(build(e)).rejects.toThrow(/lacks the explicit JPG supplemental/);},180000);
 it("private rejects a conserved source-refund diversion and changed selection/manifest",async()=>{
  const e=await environment({wildcard:true}),built=await build(e),tx=decodeDatumTransaction(built.cbor),refund=tx.body.outputs.findIndex(o=>Assets.getByUnit(o.assets,unused)===0xffffffffffffffffn),change=tx.body.outputs.findIndex((o,i)=>i!==refund&&Address.toBech32(o.address)===actor&&Assets.getByUnit(o.assets,unused)>0n);
  if(refund<0||change<0)throw new Error("fixture refund/change absent");
  const outputs=tx.body.outputs.map((o,i)=>i===refund?new TxOut.TransactionOutput({...o,assets:Assets.merge(o.assets,Assets.fromHexStrings(unused.slice(0,56),unused.slice(56),-1n))}):i===change?new TxOut.TransactionOutput({...o,assets:Assets.merge(o.assets,Assets.fromHexStrings(unused.slice(0,56),unused.slice(56),1n))}):o),body=new TransactionBody.TransactionBody({...tx.body,outputs}),altered=new Transaction.Transaction({...tx,body});
  await expect(run({...fixture(e,{cbor:serializeDatumTransaction(altered),hash:TransactionHash.toHex(TransactionBody.toHash(body))}),validateOnly:true},"TestBrowserProducedTransactionFixture")).rejects.toThrow();
  const b=e.intent.build;if(b?.action!=="accept-offer"||!b.listing?.marketOrder)throw new Error("source absent");b.listing.marketOrder.walletFunding![0]!.value.assets![0]!.quantity="1";
  await expect(run({...fixture(e,built),validateOnly:true},"TestBrowserProducedTransactionFixture")).rejects.toThrow();
 },180000);
});
