// @vitest-environment node
import { execFile } from "node:child_process";
import { mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { promisify } from "node:util";
import { Address, Assets, Data, KeyHash, PrivateKey, ScriptHash, Time, Transaction, TransactionBody, TransactionHash, TxOut, mainnet } from "@evolution-sdk/evolution";
import { blake2b } from "@noble/hashes/blake2.js";
import type { ContractRelease, PublicUTxO } from "@aggro/api";
import type { Listing, TxIntent } from "@aggro/types";
import { afterAll, beforeAll, describe, expect, it } from "vitest";
import deployment from "../test-fixtures/jpg-deployments.json";
import protocol from "../test-fixtures/mainnet-protocol-2026-10-14.json";
import { approvedReleases } from "./approved-release.ts";
import { buildUnsignedTx, finishTransaction, type BuildWallet } from "./build-tx.ts";
import { authenticateDatum, decodeDatumTransaction, serializeDatumTransaction, withDatumWitnesses } from "./datum-witness.ts";
import { JPG_V2_HASH, plutusAddress } from "./jpg-market.ts";
import { buildJpgGeneralOperation, assertFinalJpgGeneralOperation, type JpgGeneralOperation } from "./jpg-general-browser-flow.ts";
import { jpgValueSourceFromUtxo } from "./jpg-value-ask.ts";
import { jpgGeneralPresentation, planJpgGeneralValue } from "./jpg-general-value.ts";
import { bytesToHex, hexToBytes } from "./hex.ts";
import { decodeUTxO, makePublicChainClient, type PublicAPI } from "./public-provider.ts";
import { compileRelease } from "./release-cli.ts";
import { addressFromPaymentStake, scriptAddressFromHash } from "./scripts.ts";
import { databaseBackedIntegrationEnabled } from "./integration-prerequisites.ts";
const exec = promisify(execFile), seed = "11".repeat(32), buyerKey = KeyHash.toHex(KeyHash.fromPrivateKey(PrivateKey.fromHex(seed))), buyer = addressFromPaymentStake(buyerKey, "77".repeat(28), "mainnet"), owner = "22".repeat(28), seller = addressFromPaymentStake(owner, "66".repeat(28), "mainnet"), recipient = addressFromPaymentStake("44".repeat(28), null, "mainnet");
const authority = KeyHash.toHex(KeyHash.fromPrivateKey(PrivateKey.fromHex("79".repeat(32)))), policy = "aa".repeat(28), nft = "33".repeat(28) + "44", other = "cc".repeat(28) + "55", sourceRef = { txHash: "88".repeat(32), index: 1 }, sourceAddress = scriptAddressFromHash(ScriptHash.fromHex(JPG_V2_HASH), "mainnet"), hasDB = databaseBackedIntegrationEnabled();
const c = (...fields: Data.Data[]) => new Data.Constr({ index: 0n, fields });
let release: ContractRelease, directory: string, compile: Promise<void> | undefined, next = 0;
const originalRelease = approvedReleases.mainnet;
beforeAll(() => { release = compileRelease("mainnet", "01".repeat(32) + "#0", "jpg-value-native-candidate", authority); approvedReleases.mainnet = release; directory = mkdtempSync(path.join(tmpdir(), "jpg-value-runtime-")); });
afterAll(() => {
    approvedReleases.mainnet = originalRelease;
    if (directory)
        rmSync(directory, { recursive: true, force: true });
});
async function run(fixture: object, test: string) {
    const backend = path.resolve(import.meta.dirname, "../../../backend"), binary = path.join(directory, "transactions.test");
    compile ??= exec(process.env.GO_TEST_BINARY ?? "go", ["test", "-c", "-p=2", "-o", binary, "./internal/transactions"], { cwd: backend, env: { ...process.env, GOMAXPROCS: "2" }, timeout: 90000, maxBuffer: 4 * 1024 * 1024 }).then(() => undefined);
    await compile;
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
        throw new Error(`Actual JPG candidate fixture failed: ${e.stdout ?? String(error)}\n${e.stderr ?? ""}`);
    }
    finally {
        rmSync(file, { force: true });
    }
}
async function environment(options: {
    name?: string;
    mixed?: boolean;
    inline?: boolean;
    wide?: boolean;
    twoUnits?: boolean;
    exactQuantity?: bigint;
    oneRecipient?: boolean;
    wildcard?: boolean;
    pureADA?: boolean;
    sameUnit?: boolean;
} = {}) {
    const name = options.name ?? "bb", payment = policy + name, q = options.exactQuantity ?? 9007199254740993n;
    const first = q > 1n ? q / 2n : 1n, second = q - first + (options.oneRecipient ? 0n : 16n);
    const value = (amount: bigint, ada = 0n, wildcard = 0n) => new Map<Data.Data, Data.Data>([[hexToBytes(policy), c(wildcard, new Map([[name ? hexToBytes(name) : new Uint8Array(), amount]]))], ...(ada > 0n ? [[new Uint8Array(), c(0n, new Map([[new Uint8Array(), ada]]))] as [
                Data.Data,
                Data.Data
            ]] : [])]);
    const ownerValue = options.pureADA ? new Map<Data.Data,Data.Data>([[new Uint8Array(), c(0n, new Map([[new Uint8Array(), 7000000n]]))]]) : value(q, options.mixed ? 7000000n : 0n, options.wildcard ? 3n : 0n);
    if (options.twoUnits)
        ownerValue.set(hexToBytes("dd".repeat(28)), c(0n, new Map([[new Uint8Array(), 19n]])));
    let raw = Data.toCBORHex(c(hexToBytes(owner), [c(plutusAddress(seller), ownerValue), ...(options.oneRecipient ? [] : [c(plutusAddress(recipient), options.pureADA ? new Map([[new Uint8Array(), c(0n, new Map([[new Uint8Array(), 1000000n]]))]]) : value(7n))])]));
    if (options.wide)
        raw = "d8799b0000000000000002" + raw.slice(6, -2);
    const hash = bytesToHex(blake2b(hexToBytes(raw), { dkLen: 32 })), source: PublicUTxO = { ...sourceRef, address: sourceAddress, lovelace: "2000000", assets: options.sameUnit ? [{ unit: payment, quantity: "5" }] : [{ unit: nft, quantity: "1" }, { unit: nft.slice(0,56) + "45", quantity: "1" }, { unit: "ee".repeat(28), quantity: "18446744073709551615" }], datumType: options.inline ? "inline" : "hash", datumHash: hash, datum: raw };
    const rows: PublicUTxO[] = [source, { txHash: "a1".repeat(32), index: 0, address: buyer, lovelace: "70000000", assets: [{ unit: payment, quantity: first.toString() }, { unit: other, quantity: "4" }, ...(options.twoUnits ? [{ unit: "dd".repeat(28), quantity: "21" }] : [])] }, { txHash: "a2".repeat(32), index: 0, address: buyer, lovelace: "70000000", assets: second > 0n ? [{ unit: payment, quantity: second.toString() }] : [] }, { txHash: "b1".repeat(32), index: 0, address: buyer, lovelace: "60000000", assets: [] }, { txHash: "b2".repeat(32), index: 0, address: buyer, lovelace: "60000000", assets: [] }];
    const evaluated: string[] = [];
    const api = { protocol: async () => protocol, chainContext: async () => { const slot = Time.unixTimeToSlot(BigInt(Date.now()), mainnet.slotConfig).toString(); return { network: "mainnet", slot, blockSlot: slot, unixTimeMs: Date.now().toString() }; }, script: async () => ({ language: "PlutusV2" as const, cbor: deployment.profiles.find(p => p.id === "jpg-v2-swap")!.cbor }), datum: async () => ({ cbor: raw }), utxos: async ({ body }: {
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
        }) => {
            const output = await run({ cbor: body.cbor, rows, protocol }, "TestBrowserScriptEvaluationFixture"), line = output.split("\n").find(l => l.startsWith("SCRIPT_EVALUATION:"));
            if (!line)
                throw new Error(output);
            evaluated.push(body.cbor);
            return JSON.parse(line.slice("SCRIPT_EVALUATION:".length));
        } };
    const client = makePublicChainClient(api as unknown as PublicAPI, "mainnet"), utxo = decodeUTxO(source), witness = options.inline ? undefined : authenticateDatum(raw, hash), selections = options.wildcard ? [{ payoutIndex: 0, policyId: policy, assets: [{ unit: payment, quantity: "3" }] }] : [], settlement = planJpgGeneralValue(jpgValueSourceFromUtxo(utxo, witness), buyer, await client.getProtocolParameters(), selections);
    const focused = settlement.manifest.offered[0]!;
    const listing: Listing = { id: "jpg-value-source", chain: "cardano", venue: "jpg-v2", marketProfile: "jpg-v2-swap", marketAddress: sourceAddress, marketOwnerKey: owner, utxo: sourceRef, asset: { unit: focused.unit, policyId: focused.unit.slice(0, 56), assetName: focused.unit.slice(56), quantity: focused.quantity }, collectionPolicyId: focused.unit.slice(0, 56), seller, priceLovelace: settlement.price.toString(), priceAssets: settlement.priceAssets, marketOrder: settlement.manifest, marketTerms: settlement.terms, name: "Complete JPG Value order", image: "" };
    const service = 5000000n, intent: TxIntent = { kind: "buy", chain: "cardano", venue: "jpg-v2", aggroService: true, description: "Review complete JPG source basket", notes: [], payouts: [...jpgGeneralPresentation(settlement), { address: release.serviceAddress, lovelace: service.toString(), label: "Aggro service fee", side: "debit" }], build: { action: "buy", listings: [listing], selectedPayments: selections } };
    const wallet: BuildWallet = { changeAddress: buyer, addresses: [buyer], operationWalletSpends: new Map(), operationServiceRequired: true, expectedServiceAddress: release.serviceAddress, expectedServiceLovelace: service, feeQuote: { id: "jpg-value-local-quote", programId: "jpg-value-program", network: "mainnet", releaseId: release.id, changeAddress: buyer, action: "buy", assetCount: 1, confirmedCount: 0, tier: 0, serviceLovelace: service.toString(), identityVerified: false, feeAuthorizationKeyHash: authority, expiresAt: new Date(Date.now() + 300000).toISOString(), expiresAtSlot: (Time.unixTimeToSlot(BigInt(Date.now()), mainnet.slotConfig) + 300n).toString() } };
    return { client, rows, source, raw, witness, utxo, settlement, listing, intent, wallet, evaluated, payment, selections, available: rows.filter(r => r.address === buyer).map(decodeUTxO) };
}
type Environment = Awaited<ReturnType<typeof environment>>;
function fixture(e: Environment, built?: {
    cbor: string;
    hash: string;
}) { return { release, protocol, rows: e.rows, tip: Number(Time.unixTimeToSlot(BigInt(Date.now()), mainnet.slotConfig)), request: { cbor: built?.cbor ?? "", bodyHash: built?.hash ?? "", intent: e.intent, wallet: { changeAddress: e.wallet.changeAddress, addresses: e.wallet.addresses ?? [] } }, seed: Buffer.from(seed, "hex").toString("base64") }; }
async function prepare(e: Environment) {
    const output = await run(fixture(e), "TestBrowserForeignPreparedFixture"), line = output.split("\n").find(l => l.startsWith("PREPARED_INTENT:"));
    if (!line)
        throw new Error(output);
    e.intent = JSON.parse(line.slice("PREPARED_INTENT:".length)) as TxIntent;
    return e;
}
async function build(e: Environment) {
    const intent: TxIntent & {
        feeQuote?: BuildWallet["feeQuote"];
    } = { ...e.intent, feeQuote: e.wallet.feeQuote };
    return buildUnsignedTx({ intent, wallet: e.wallet, network: "mainnet", client: e.client });
}
describe("complete JPG Value browser/private flow", () => {
  const cases = [{ wildcard: true, name: "", mixed: true, exactQuantity: 2n }, { wildcard: true, name: "", exactQuantity: 0xffffffffffffffffn }, { pureADA: true, inline: true }, { sameUnit: true, name: "", exactQuantity: 7n }];
  it.each(cases)("balances the complete source and explicit consideration $wildcard $pureADA $sameUnit", async options => {
    const e = await prepare(await environment(options)), built = await build(e), tx = decodeDatumTransaction(built.cbor);
    expect(e.evaluated.at(-1)).toBe(built.cbor);
    for (const a of e.settlement.manifest.offered) expect(tx.body.outputs.some(o => Address.toBech32(o.address) === buyer && Assets.getByUnit(o.assets,a.unit) >= BigInt(a.quantity))).toBe(true);
    expect(e.intent.build?.action === "buy" && e.intent.build.listings[0]!.marketOrder?.sourceAllocations).toHaveLength(2);
    expect(tx.body.mint).toBeUndefined();
    expect(new Set(tx.body.requiredSigners!.map(k => KeyHash.toHex(k)))).toEqual(new Set([buyerKey,authority]));
  },180000);
  it.skipIf(!hasDB).each(cases)("normal private quote, fee authority and one SQL candidate $wildcard $pureADA $sameUnit", async options => {
    const e = await prepare(await environment(options)), built = await build(e);
    expect(await run(fixture(e,built),"TestBrowserJPGValueAuthorizationFixture")).toContain("JPG_VALUE_AUTHORIZATION:");
  },180000);
  it("rejects missing explicit wildcard selection and changed receive/payment manifests", async () => {
    const e = await prepare(await environment({ wildcard:true,name:"",exactQuantity:2n }));
    const built = await build(e), tx = decodeDatumTransaction(built.cbor), parameters = await e.client.getProtocolParameters(), quote=e.wallet.feeQuote!;
    const operation: JpgGeneralOperation = { source:e.utxo,selections:e.selections,settlement:e.settlement,witness:e.witness,outputs:[...e.settlement.outputs,e.settlement.nftOutput!],serviceAddress:release.serviceAddress,service:5000000n,session:JSON.stringify({changeAddress:e.wallet.changeAddress,addresses:e.wallet.addresses??[],quote,serviceAddress:e.wallet.expectedServiceAddress,service:e.wallet.expectedServiceLovelace?.toString(),required:e.wallet.operationServiceRequired}),validity:{from:Time.slotToUnixTime(tx.body.validityIntervalStart!,mainnet.slotConfig),until:Time.slotToUnixTime(tx.body.ttl!,mainnet.slotConfig)} };
    for (const index of [0,e.settlement.outputs.length-1,e.settlement.outputs.length]) {
      const body=new TransactionBody.TransactionBody({...tx.body,outputs:tx.body.outputs.map((o,i)=>i===index ? new TxOut.TransactionOutput({...o,assets:Assets.merge(o.assets,Assets.fromLovelace(-1n))}):o)});
      await expect(assertFinalJpgGeneralOperation(e.client,withDatumWitnesses(new Transaction.Transaction({...tx,body}),[e.witness!],parameters),e.wallet,operation)).rejects.toThrow();
    }
    if(e.intent.build?.action!=="buy") throw new Error("wrong fixture action");
    e.intent.build.selectedPayments=[];
    await expect(build(e)).rejects.toThrow(/explicit/);
    e.intent.build.selectedPayments=e.selections;
    e.intent.build.listings[0]!.marketOrder!.offered[0]!.quantity="2";
    await expect(build(e)).rejects.toThrow(/manifest/);
  },180000);
});
