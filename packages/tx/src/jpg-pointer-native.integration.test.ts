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
import { buildUnsignedTx, type BuildWallet } from "./build-tx.ts";
import { authenticateDatum, decodeDatumTransaction, serializeDatumTransaction, withDatumWitnesses } from "./datum-witness.ts";
import { JPG_V2_HASH, plutusAddress } from "./jpg-market.ts";
import { jpgValueAskPresentation, jpgValueSourceFromUtxo, planJpgValueAsk } from "./jpg-value-ask.ts";
import { bytesToHex, hexToBytes } from "./hex.ts";
import { decodeUTxO, makePublicChainClient, type PublicAPI } from "./public-provider.ts";
import { compileRelease } from "./release-cli.ts";
import { addressFromPaymentStake, scriptAddressFromHash } from "./scripts.ts";
import { databaseBackedIntegrationEnabled } from "./integration-prerequisites.ts";
import { transactionBodyBytes } from "./cbor-slices.ts";
const exec = promisify(execFile), seed = "11".repeat(32), buyerKey = KeyHash.toHex(KeyHash.fromPrivateKey(PrivateKey.fromHex(seed))), baseBuyer = addressFromPaymentStake(buyerKey, "77".repeat(28), "mainnet"), owner = "22".repeat(28), baseSeller = addressFromPaymentStake(owner, "66".repeat(28), "mainnet"), baseRecipient = addressFromPaymentStake("44".repeat(28), null, "mainnet");
const authority = KeyHash.toHex(KeyHash.fromPrivateKey(PrivateKey.fromHex("79".repeat(32)))), policy = "aa".repeat(28), nft = "33".repeat(28) + "44", other = "cc".repeat(28) + "55", sourceRef = { txHash: "88".repeat(32), index: 1 }, baseSourceAddress = scriptAddressFromHash(ScriptHash.fromHex(JPG_V2_HASH), "mainnet"), hasDB = databaseBackedIntegrationEnabled();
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
    pointers?: boolean;
    pointerSource?: boolean;
    pointerBuyer?: boolean;
    paddedInputs?: boolean;
    mixed?: boolean;
    inline?: boolean;
    wide?: boolean;
    twoUnits?: boolean;
    exactQuantity?: bigint;
    oneRecipient?: boolean;
} = {}) {
    const pointer = (key: string, script = false, padded = false) => Address.toBech32(padded ? Address.fromHex((script ? "51" : "41") + key + "808198bd43808000808000") : new Address.Address({ networkId: 1, paymentCredential: script ? ScriptHash.fromHex(key) : KeyHash.fromHex(key), pointer: { slot: 2498243, txIndex: 0, certIndex: 0 } }));
    const buyer = options.pointerBuyer ? pointer(buyerKey, false, options.paddedInputs) : baseBuyer;
    const seller = options.pointers ? pointer(owner) : baseSeller;
    const recipient = options.pointers ? pointer("44".repeat(28)) : baseRecipient;
    const sourceAddress = options.pointerSource ? pointer(JPG_V2_HASH, true, options.paddedInputs) : baseSourceAddress;

    const name = options.name ?? "bb", payment = policy + name, q = options.exactQuantity ?? 9007199254740993n;
    const first = q > 1n ? q / 2n : 1n, second = q - first + (options.oneRecipient ? 0n : 16n);
    const value = (amount: bigint, ada = 0n) => new Map<Data.Data, Data.Data>([[hexToBytes(policy), c(0n, new Map([[name ? hexToBytes(name) : new Uint8Array(), amount]]))], ...(ada > 0n ? [[new Uint8Array(), c(0n, new Map([[new Uint8Array(), ada]]))] as [
                Data.Data,
                Data.Data
            ]] : [])]);
    const ownerValue = value(q, options.mixed ? 7000000n : 0n);
    if (options.twoUnits)
        ownerValue.set(hexToBytes("dd".repeat(28)), c(0n, new Map([[new Uint8Array(), 19n]])));
    let raw = Data.toCBORHex(c(hexToBytes(owner), [c(plutusAddress(seller), ownerValue), ...(options.oneRecipient ? [] : [c(plutusAddress(recipient), value(7n))])]));
    if (options.wide)
        raw = "d8799b0000000000000002" + raw.slice(6, -2);
    const hash = bytesToHex(blake2b(hexToBytes(raw), { dkLen: 32 })), source: PublicUTxO = { ...sourceRef, address: sourceAddress, lovelace: "2000000", assets: [{ unit: nft, quantity: "1" }], datumType: options.inline ? "inline" : "hash", datumHash: hash, datum: raw };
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
    const client = makePublicChainClient(api as unknown as PublicAPI, "mainnet"), utxo = decodeUTxO(source), witness = options.inline ? undefined : authenticateDatum(raw, hash), settlement = planJpgValueAsk(jpgValueSourceFromUtxo(utxo, witness), buyer, await client.getProtocolParameters());
    const listing: Listing = { id: "jpg-value-source", chain: "cardano", venue: "jpg-v2", marketProfile: "jpg-v2-swap", marketAddress: sourceAddress, marketOwnerKey: owner, utxo: sourceRef, asset: { unit: nft, policyId: nft.slice(0, 56), assetName: nft.slice(56), quantity: "1" }, collectionPolicyId: nft.slice(0, 56), seller, priceLovelace: settlement.price.toString(), priceAssets: settlement.ask.priceAssets, ...(settlement.ask.nativePrice ? { nativePrice: settlement.ask.nativePrice } : {}), marketTerms: settlement.terms, name: "Exact native JPG ask", image: "" };
    const service = 5000000n, intent: TxIntent = { kind: "buy", chain: "cardano", venue: "jpg-v2", aggroService: true, description: "Buy one exact-value JPG ask", notes: [], payouts: [...jpgValueAskPresentation(settlement), { address: release.serviceAddress, lovelace: service.toString(), label: "Aggro service fee", side: "debit" }], build: { action: "buy", listings: [listing] } };
    const wallet: BuildWallet = { changeAddress: buyer, addresses: [buyer], operationWalletSpends: new Map(), operationServiceRequired: true, expectedServiceAddress: release.serviceAddress, expectedServiceLovelace: service, feeQuote: { id: "jpg-value-local-quote", programId: "jpg-value-program", network: "mainnet", releaseId: release.id, changeAddress: buyer, action: "buy", assetCount: 1, confirmedCount: 0, tier: 0, serviceLovelace: service.toString(), identityVerified: false, feeAuthorizationKeyHash: authority, expiresAt: new Date(Date.now() + 300000).toISOString(), expiresAtSlot: (Time.unixTimeToSlot(BigInt(Date.now()), mainnet.slotConfig) + 300n).toString() } };
    return { buyer, seller, recipient, client, rows, source, raw, witness, utxo, settlement, listing, intent, wallet, evaluated, payment, available: rows.filter(r => r.address === buyer).map(decodeUTxO) };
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

async function privatePointerValidation(e: Environment, built: { cbor: string; hash: string }) {
    return run({ ...fixture(e, built), loyalty: true, validateOnly: true }, "TestBrowserProducedTransactionFixture");
}
describe("holder-v1 exact native/mixed pointer bodies", () => {
    it.skipIf(!hasDB).each([{ pointers: true, pointerBuyer: true, pointerSource: true, paddedInputs: false }, { pointers: true, pointerBuyer: true, pointerSource: true, mixed: true, inline: true, paddedInputs: false }, { pointers: true, pointerBuyer: true, pointerSource: true, mixed: true, inline: true, paddedInputs: true }])("keeps source, buyer and payout pointer identities through real private quote and Validate ($mixed, padded=$paddedInputs)", async options => {
        const e = await prepare(await environment(options)), built = await build(e), tx = decodeDatumTransaction(built.cbor);
        expect(e.evaluated.at(-1)).toBe(built.cbor);
        expect(await privatePointerValidation(e, built)).toContain("PRIVATE_VALIDATION: exact browser body accepted; signature submission unrun");
        const suffix = options.paddedInputs ? "808198bd43808000808000" : "8198bd430000";
        expect(Address.toHex(e.utxo.address)).toBe("51" + JPG_V2_HASH + suffix);
        expect(Address.toHex(Address.fromBech32(e.buyer))).toBe("41" + buyerKey + suffix);
        expect(e.settlement.ask.source.sourceAddress).toBe(e.source.address);
        if (e.intent.build?.action !== "buy") throw new Error("Expected prepared buy.");
        expect(e.intent.build.listings[0]?.marketAddress).toBe(e.source.address);
        for (const address of [e.buyer, e.seller, e.recipient]) {
            const outputs = tx.body.outputs.filter(output => Address.toBech32(output.address) === address);
            expect(outputs.length).toBeGreaterThan(0);
            for (const output of outputs) {
                expect(output.address.pointer).toBeDefined();
                expect(Assets.lovelaceOf(output.assets)).toBeGreaterThanOrEqual(BigInt(protocol.coinsPerUtxoByte) * (160n + BigInt(TxOut.toCBORBytes(output).length)));
            }
            expect(built.cbor).toContain(Address.toHex(Address.fromBech32(address)));
        }
        expect(new Set(tx.body.requiredSigners!.map(key => KeyHash.toHex(key)))).toEqual(new Set([buyerKey, authority]));
        expect(tx.body.mint).toBeUndefined();
        expect(serializeDatumTransaction(tx)).toBe(built.cbor);
        expect(TransactionHash.toHex(TransactionBody.toHash(tx.body))).toBe(built.hash);
        expect(TransactionHash.toHex(TransactionBody.toHashFromBytes(transactionBodyBytes(built.cbor)))).toBe(built.hash);
    }, 180000);
    it.skipIf(!hasDB)("rejects changed pointer recipients, network, required authority and live source before any signature", async () => {
        const e = await prepare(await environment({ pointers: true, pointerBuyer: true, pointerSource: true, paddedInputs: true })), built = await build(e), tx = decodeDatumTransaction(built.cbor), parameters = await e.client.getProtocolParameters();
        expect(await privatePointerValidation(e, built)).toContain("PRIVATE_VALIDATION: exact browser body accepted; signature submission unrun");
        const index = tx.body.outputs.findIndex(output => Address.toBech32(output.address) === e.seller), output = tx.body.outputs[index]!, pointer = output.address.pointer!;
        const addresses = [new Address.Address({ ...output.address, pointer: { ...pointer, certIndex: pointer.certIndex + 1 } }), new Address.Address({ ...output.address, networkId: 0 })];
        const bodies = addresses.map(address => new TransactionBody.TransactionBody({ ...tx.body, outputs: tx.body.outputs.map((old, i) => i === index ? new TxOut.TransactionOutput({ ...old, address }) : old) }));
        bodies.push(new TransactionBody.TransactionBody({ ...tx.body, requiredSigners: [KeyHash.fromHex(buyerKey)] }));
        // The same pointer numbers with normalized bytes are a different raw
        // recipient from the padded buyer request that was prepared.
        const buyerIndex = tx.body.outputs.findIndex(output => Address.toBech32(output.address) === e.buyer), buyerOutput = tx.body.outputs[buyerIndex]!;
        const canonicalBuyer = new Address.Address({ networkId: 1, paymentCredential: buyerOutput.address.paymentCredential, pointer: buyerOutput.address.pointer });
        bodies.push(new TransactionBody.TransactionBody({ ...tx.body, outputs: tx.body.outputs.map((old, i) => i === buyerIndex ? new TxOut.TransactionOutput({ ...old, address: canonicalBuyer }) : old) }));
        for (const body of bodies) {
            const altered = withDatumWitnesses(new Transaction.Transaction({ ...tx, body }), e.witness ? [e.witness] : [], parameters);
            await expect(privatePointerValidation(e, { cbor: serializeDatumTransaction(altered), hash: TransactionHash.toHex(TransactionBody.toHash(body)) })).rejects.toThrow(/actual browser-built transaction rejected by Go:/);
        }
        e.rows[0] = { ...e.source, address: Address.toBech32(new Address.Address({ networkId: 1, paymentCredential: ScriptHash.fromHex("77".repeat(28)), pointer })) };
        await expect(privatePointerValidation(e, built)).rejects.toThrow(/actual browser-built transaction rejected by Go:/);
    }, 180000);
});
