// @vitest-environment node
import { execFile } from "node:child_process";
import { mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { promisify } from "node:util";
import { Address, Assets, Data, KeyHash, PrivateKey, ScriptHash, Time, Transaction, TransactionBody, TransactionHash, TxOut, mainnet } from "@evolution-sdk/evolution";
import { blake2b } from "@noble/hashes/blake2.js";
import type { ContractRelease, PublicUTxO } from "@aggro/api";
import type { MarketPaymentSelection, Offer, TxIntent } from "@aggro/types";
import { afterAll, beforeAll, describe, expect, it } from "vitest";
import deployment from "../test-fixtures/jpg-deployments.json";
import protocol from "../test-fixtures/mainnet-protocol-2026-10-14.json";
import { approvedReleases } from "./approved-release.ts";
import { buildUnsignedTx, type BuildWallet } from "./build-tx.ts";
import { authenticateDatum, decodeDatumTransaction, serializeDatumTransaction, withDatumWitnesses } from "./datum-witness.ts";
import { JPG_FEE_ADDRESS, JPG_V2_HASH, plutusAddress } from "./jpg-market.ts";
import { jpgValueSourceFromUtxo } from "./jpg-value-ask.ts";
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
} = {}) {
    const pointer = (key: string, script = false) => Address.toBech32(new Address.Address({ networkId: 1, paymentCredential: script ? ScriptHash.fromHex(key) : KeyHash.fromHex(key), pointer: { slot: 2498243, txIndex: 27, certIndex: 3 } }));
    const makerAddress = options.pointers ? pointer(makerKey) : maker, sourceLock = options.pointers ? pointer(JPG_V2_HASH, true) : sourceAddress;
    const exact = options.max ? 0xffffffffffffffffn : 9007199254740993n, walletAddress = options.cancel ? options.noOwnerPayout ? addressFromPaymentStake(makerKey, null, "mainnet") : makerAddress : actor, targetAddress = options.alternate ? alternate : walletAddress;
    const expected = (p: string, name: string | undefined, amount: bigint, wildcard: bigint, ada: bigint) => new Map<Data.Data, Data.Data>([[hexToBytes(p), c(wildcard, new Map(name === undefined ? [] : [[name ? hexToBytes(name) : new Uint8Array(), amount]]))], ...(ada ? [[new Uint8Array(), c(0n, new Map([[new Uint8Array(), ada]]))] as [
                Data.Data,
                Data.Data
            ]] : [])]);
    const firstExpected = expected(policy, options.wildcardOnly ? undefined : "", exact, options.wildcard || options.wildcardOnly ? 3n : 0n, 7000000n), secondExpected = expected(second.slice(0, 56), second.slice(56), 17n, 0n, 1000000n);
    let raw = Data.toCBORHex(c(hexToBytes(makerKey), [c(plutusAddress(options.noOwnerPayout ? receiver : makerAddress), firstExpected), c(plutusAddress(receiver), secondExpected), c(plutusAddress(JPG_FEE_ADDRESS), new Map([[new Uint8Array(), c(0n, new Map([[new Uint8Array(), 1000000n]]))]]))]));
    if (options.wide)
        raw = "d8799b0000000000000002" + raw.slice(6, -2);
    const hash = bytesToHex(blake2b(hexToBytes(raw), { dkLen: 32 })), source: PublicUTxO = { ...ref, address: sourceLock, lovelace: "100000000", assets: [], datumType: options.inline ? "inline" : "hash", datumHash: hash, datum: raw };
    const rows: PublicUTxO[] = [source, { txHash: "a1".repeat(32), index: 0, address: targetAddress, lovelace: "40000000", assets: [{ unit: payment, quantity: exact.toString() }, { unit: second, quantity: "21" }, { unit: unused, quantity: "4" }] }, { txHash: "a2".repeat(32), index: 0, address: walletAddress, lovelace: "40000000", assets: [{ unit: options.sameWildcard ? payment : wildcardUnit, quantity: "8" }] }, { txHash: "b1".repeat(32), index: 0, address: walletAddress, lovelace: "60000000", assets: [] }, { txHash: "b2".repeat(32), index: 0, address: walletAddress, lovelace: "60000000", assets: [] }];
    const evaluated: string[] = [], api = { protocol: async () => protocol, chainContext: async () => { const slot = Time.unixTimeToSlot(BigInt(Date.now()), mainnet.slotConfig).toString(); return { network: "mainnet", slot, blockSlot: slot, unixTimeMs: Date.now().toString() }; }, script: async () => ({ language: "PlutusV2" as const, cbor: deployment.profiles.find(p => p.id === "jpg-v2-swap")!.cbor }), datum: async () => ({ cbor: raw }), utxos: async ({ body }: {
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
    const intent: TxIntent = { kind: action, venue: "jpg-v2", chain: "cardano", aggroService: false, description: "Review all requested JPG assets and residual ADA", notes: [], payouts: settlement.presentation, build: action === "accept-offer" ? { action, offer, selectedPayments: selections } : { action, offer } };
    const wallet: BuildWallet = { changeAddress: walletAddress, addresses: [walletAddress, ...(options.alternate ? [alternate] : [])] };
    return { options, rows, source, raw, witness, client, order, selections, settlement, offer, intent, wallet, evaluated, exact };
}
type Environment = Awaited<ReturnType<typeof environment>>;
function fixture(e: Environment, built?: {
    cbor: string;
    hash: string;
}) { return { release, protocol, rows: e.rows, tip: Number(Time.unixTimeToSlot(BigInt(Date.now()), mainnet.slotConfig)), seed: Buffer.from(seed, "hex").toString("base64"), request: { cbor: built?.cbor ?? "", bodyHash: built?.hash ?? "", intent: e.intent, wallet: { changeAddress: e.wallet.changeAddress, addresses: e.wallet.addresses ?? [] } } }; }
async function build(e: Environment) { const prepared = await run(fixture(e), "TestBrowserForeignPreparedFixture"), line = prepared.split("\n").find(l => l.startsWith("PREPARED_INTENT:")); if (!line)
    throw new Error(prepared); e.intent = JSON.parse(line.slice("PREPARED_INTENT:".length)) as TxIntent; return buildUnsignedTx({ intent: e.intent, wallet: e.wallet, network: "mainnet", client: e.client }); }
describe("JPG ADA-only multi-target existing offers", () => {
    it.each([{ inline: true }, { wildcard: true }, { wildcard: true, max: true, sameWildcard: true }, { wildcardOnly: true, noOwnerPayout: true }, { alternate: true }, { pointers: true, wildcard: true }, { wide: true }])("normal browser/pinned program/independent private accept $inline $wildcard $max $wildcardOnly $alternate", async (options) => {
        const e = await environment(options), built = await build(e), tx = decodeDatumTransaction(built.cbor);
        expect(e.evaluated.at(-1)).toBe(built.cbor);
        expect(e.intent.build?.action === "accept-offer" && e.intent.build.offer.marketOrder?.offered).toEqual([]);
        expect(e.intent.payouts.find(p => p.label === "Seller")?.lovelace).toBe("91000000");
        expect(tx.body.outputs.filter(p => Address.toBech32(p.address) === e.order.manifest.obligations[0]!.address).reduce((q, p) => q + Assets.getByUnit(p.assets, payment), 0n)).toBe(options.wildcardOnly ? 0n : e.exact + (options.sameWildcard ? 3n : 0n));
        expect(tx.body.outputs.filter(p => Address.toBech32(p.address) === actor).reduce((q, p) => q + Assets.getByUnit(p.assets, unused), 0n)).toBe(4n);
        expect(tx.body.mint).toBeUndefined();
        expect(tx.body.requiredSigners!.map(k => KeyHash.toHex(k))).not.toContain(authority);
        expect(await run({ ...fixture(e, built), validateOnly: true }, "TestBrowserProducedTransactionFixture")).toContain("PRIVATE_VALIDATION:");
    }, 180000);
    it.each([{ cancel: true }, { cancel: true, inline: true, noOwnerPayout: true }])("normal owner cancellation preserves all ADA $inline $noOwnerPayout", async (options) => {
        const e = await environment(options), built = await build(e), tx = decodeDatumTransaction(built.cbor);
        expect(Assets.lovelaceOf(tx.body.outputs[0]!.assets)).toBe(100000000n);
        expect(Address.toBech32(tx.body.outputs[0]!.address)).toBe(e.wallet.changeAddress);
        expect(await run({ ...fixture(e, built), validateOnly: true }, "TestBrowserProducedTransactionFixture")).toContain("PRIVATE_VALIDATION:");
    }, 180000);
    it("rejects conserving target/residual redirects, missing review, stale source and payment selections", async () => {
        const e = await environment({ wildcard: true }), built = await build(e), tx = decodeDatumTransaction(built.cbor), parameters = await e.client.getProtocolParameters();
        const redirect = (index: number, address: string) => { const body = new TransactionBody.TransactionBody({ ...tx.body, outputs: tx.body.outputs.map((p, i) => i === index ? new TxOut.TransactionOutput({ ...p, address: Address.fromBech32(address) }) : p) }); return { cbor: serializeDatumTransaction(withDatumWitnesses(new Transaction.Transaction({ ...tx, body }), [e.witness!], parameters)), hash: TransactionHash.toHex(TransactionBody.toHash(body)) }; };
        for (const index of [0, e.settlement.outputs.length - 1]) {
            const altered = redirect(index, index === 0 ? actor : maker);
            if (index !== 0)
                expect(await run({ cbor: altered.cbor, rows: e.rows, protocol }, "TestBrowserScriptEvaluationFixture")).toContain("SCRIPT_EVALUATION:");
            await expect(run({ ...fixture(e, altered), validateOnly: true }, "TestBrowserProducedTransactionFixture")).rejects.toThrow();
        }
        const residualIndex = e.settlement.outputs.length - 1, changeIndex = tx.body.outputs.length - 1;
        const body = new TransactionBody.TransactionBody({ ...tx.body, outputs: tx.body.outputs.map((p, i) => i === residualIndex || i === changeIndex ? new TxOut.TransactionOutput({ ...p, assets: Assets.merge(p.assets, Assets.fromLovelace(i === residualIndex ? -1n : 1n)) }) : p) });
        await expect(run({ ...fixture(e, { cbor: serializeDatumTransaction(withDatumWitnesses(new Transaction.Transaction({ ...tx, body }), [e.witness!], parameters)), hash: TransactionHash.toHex(TransactionBody.toHash(body)) }), validateOnly: true }, "TestBrowserProducedTransactionFixture")).rejects.toThrow();
        const authorityBody = new TransactionBody.TransactionBody({ ...tx.body, requiredSigners: [...tx.body.requiredSigners!, KeyHash.fromHex(authority)] });
        await expect(run({ ...fixture(e, { cbor: serializeDatumTransaction(withDatumWitnesses(new Transaction.Transaction({ ...tx, body: authorityBody }), [e.witness!], parameters)), hash: TransactionHash.toHex(TransactionBody.toHash(authorityBody)) }), validateOnly: true }, "TestBrowserProducedTransactionFixture")).rejects.toThrow();
        const original = e.intent;
        e.intent = { ...e.intent, payouts: e.intent.payouts.filter(p => p.label !== "Requested assets delivered") };
        await expect(run({ ...fixture(e, built), validateOnly: true }, "TestBrowserProducedTransactionFixture")).rejects.toThrow();
        e.intent = original;
        if (e.intent.build?.action !== "accept-offer")
            throw new Error("wrong fixture action");
        const changed = structuredClone(e.intent);
        if (changed.build?.action !== "accept-offer")
            throw new Error("wrong cloned action");
        changed.build.offer.amountLovelace = "90000000";
        e.intent = changed;
        await expect(run({ ...fixture(e, built), validateOnly: true }, "TestBrowserProducedTransactionFixture")).rejects.toThrow();
        e.intent = original;
        if (e.intent.build?.action !== "accept-offer")
            throw new Error("wrong restored action");
        e.intent.build.selectedPayments = [];
        await expect(buildUnsignedTx({ intent: e.intent, wallet: e.wallet, network: "mainnet", client: e.client })).rejects.toThrow(/explicit/);
        e.intent.build.selectedPayments = e.selections;
        e.rows[0] = { ...e.source, datumHash: "00".repeat(32) };
        await expect(run({ ...fixture(e, built), validateOnly: true }, "TestBrowserProducedTransactionFixture")).rejects.toThrow();
    }, 180000);
});
