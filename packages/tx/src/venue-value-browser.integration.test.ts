// @vitest-environment node
import { execFile } from "node:child_process";
import { mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { promisify } from "node:util";
import { Address, Assets, Data, KeyHash, PrivateKey, ScriptHash, Time, TransactionBody, TransactionHash, Transaction, TxOut, mainnet } from "@evolution-sdk/evolution";
import { blake2b } from "@noble/hashes/blake2.js";
import type { ContractRelease, PublicUTxO } from "@aggro/api";
import type { Listing, Offer, TxIntent } from "@aggro/types";
import { afterAll, beforeAll, describe, expect, it } from "vitest";
import job from "../test-fixtures/jab-recovery-deployments.json";
import wayup from "../test-fixtures/wayup-deployment.json";
import protocol from "../test-fixtures/mainnet-protocol-2026-10-14.json";
import { buildUnsignedTx, type BuildWallet } from "./build-tx.ts";
import { approvedReleases } from "./approved-release.ts";
import { compileRelease } from "./release-cli.ts";
import { addressFromPaymentStake, scriptAddressFromHash } from "./scripts.ts";
import { jabAddressData, jabAddressFromBech32, JAB_INSTANT_BUY_HASH, JAB_OFFER_HASH } from "./jab-market.ts";
import { WAYUP_HASH } from "./wayup-market.ts";
import { plutusAddress } from "./jpg-market.ts";
import { planVenueValue, type VenueValueAction } from "./venue-value.ts";
import { jpgValueSourceFromUtxo } from "./jpg-value-ask.ts";
import { authenticateDatum, decodeDatumTransaction, serializeDatumTransaction, withDatumWitnesses } from "./datum-witness.ts";
import { bytesToHex, hexToBytes } from "./hex.ts";
import { decodeUTxO, makePublicChainClient, type PublicAPI } from "./public-provider.ts";
import { databaseBackedIntegrationEnabled } from "./integration-prerequisites.ts";
const exec = promisify(execFile), seed = "11".repeat(32), actorKey = KeyHash.toHex(KeyHash.fromPrivateKey(PrivateKey.fromHex(seed))), actor = addressFromPaymentStake(actorKey, "77".repeat(28), "mainnet"), makerKey = "33".repeat(28), makerStake = "66".repeat(28), maker = addressFromPaymentStake(makerKey, makerStake, "mainnet"), recipient = addressFromPaymentStake("44".repeat(28), null, "mainnet"), target = "ab".repeat(28) + "41", second = "ab".repeat(28) + "42", fungible = "cd".repeat(28), unused = "ef".repeat(28), authority = KeyHash.toHex(KeyHash.fromPrivateKey(PrivateKey.fromHex("79".repeat(32)))), hasDB = databaseBackedIntegrationEnabled();
const c = (...fields: Data.Data[]) => new Data.Constr({ index: 0n, fields }), none = () => new Data.Constr({ index: 1n, fields: [] });
let release: ContractRelease, directory: string, compile: Promise<void> | undefined, next = 0;
const original = approvedReleases.mainnet;
beforeAll(() => { release = compileRelease("mainnet", "01".repeat(32) + "#0", "venue-value-candidate", authority); approvedReleases.mainnet = release; directory = mkdtempSync(path.join(tmpdir(), "venue-value-proof-")); });
afterAll(() => { approvedReleases.mainnet = original; if (directory)
    rmSync(directory, { recursive: true, force: true }); });
async function run(fixture: object, test: string) { const backend = path.resolve(import.meta.dirname, "../../../backend"), binary = path.join(directory, "transactions.test"); compile ??= exec(process.env.GO_TEST_BINARY ?? "go", ["test", "-c", "-p=2", "-o", binary, "./internal/transactions"], { cwd: backend, env: { ...process.env, GOMAXPROCS: "2" }, timeout: 90000, maxBuffer: 8 * 1024 * 1024 }).then(() => undefined); await compile; const file = path.join(directory, `fixture-${next++}.json`); writeFileSync(file, JSON.stringify(fixture)); try {
    return (await exec(binary, ["-test.run", `^${test}$`, "-test.v", "-test.count=1"], { cwd: backend, env: { ...process.env, NFT_MARKET_PRIVATE_BROWSER_FIXTURE: file, GOMAXPROCS: "2" }, timeout: 90000, maxBuffer: 8 * 1024 * 1024 })).stdout;
}
catch (e) {
    const error = e as {
        stdout?: string;
        stderr?: string;
    };
    throw new Error(`Actual venue Value private fixture failed: ${error.stdout ?? String(e)}\n${error.stderr ?? ""}`);
}
finally {
    rmSync(file, { force: true });
} }
type Profile = "jab-instant-buy" | "jab-offer" | "wayup-ask";
async function environment(profile: Profile, action: VenueValueAction, options: {
    inline?: boolean;
    sameUnit?: boolean;
    collection?: boolean;
    royalty?: boolean;
    alternate?: boolean;
    ownerAbsent?: boolean;
} = {}) {
    const isOffer = profile === "jab-offer", cancel = action === "unlist" || action === "cancel-offer", walletAddress = cancel ? maker : actor, owner = profile === "wayup-ask" ? makerStake : makerKey;
    const royalty = options.royalty ? c(c(500n, new Data.Constr({ index: 1n, fields: [c(hexToBytes("55".repeat(28)), 5n)] }))) : none();
    const datum = profile === "wayup-ask" ? c([c(plutusAddress(recipient), 5000000n), c(plutusAddress(options.ownerAbsent ? recipient : maker), 93000000n)], hexToBytes(owner)) : c(jabAddressData(jabAddressFromBech32(maker)), new Data.Constr({ index: 1n, fields: [c(hexToBytes("55".repeat(28)), 5n)] }), none(), 100000000n, ...(isOffer ? [options.collection ? new Data.Constr({ index: 1n, fields: [hexToBytes(target.slice(0, 56))] }) : c(c(hexToBytes(target.slice(0, 56)), hexToBytes(target.slice(56))))] : []), royalty);
    const raw = Data.toCBORHex(datum), hash = bytesToHex(blake2b(hexToBytes(raw), { dkLen: 32 })), paymentHash = profile === "wayup-ask" ? WAYUP_HASH : profile === "jab-offer" ? JAB_OFFER_HASH : JAB_INSTANT_BUY_HASH;
    const source: PublicUTxO = { txHash: "88".repeat(32), index: 1, address: scriptAddressFromHash(ScriptHash.fromHex(paymentHash), "mainnet"), lovelace: isOffer ? "120000000" : "2000000", assets: isOffer ? [{ unit: options.sameUnit ? target : fungible, quantity: "18446744073709551615" }] : [{ unit: target, quantity: "1" }, { unit: second, quantity: "1" }, { unit: fungible, quantity: "18446744073709551615" }], datumType: options.inline ? "inline" : "hash", datum: raw, datumHash: hash };
    const targetHolder = options.alternate ? addressFromPaymentStake("99".repeat(28), null, "mainnet") : walletAddress;
    const rows: PublicUTxO[] = [source, { txHash: "a1".repeat(32), index: 0, address: targetHolder, lovelace: "800000000", assets: isOffer && !cancel ? [{ unit: target, quantity: "1" }, { unit: unused, quantity: "7" }] : [] }, { txHash: "a2".repeat(32), index: 0, address: walletAddress, lovelace: "100000000", assets: [] }, { txHash: "b1".repeat(32), index: 0, address: walletAddress, lovelace: "50000000", assets: [] }];
    const evaluated: string[] = [], program = profile === "wayup-ask" ? wayup.cbor : job.profiles.find(p => p.profile === profile)!.cbor;
    const api = { protocol: async () => protocol, chainContext: async () => { const slot = Time.unixTimeToSlot(BigInt(Date.now()), mainnet.slotConfig).toString(); return { network: "mainnet", slot, blockSlot: slot, unixTimeMs: Date.now().toString() }; }, script: async () => ({ language: "PlutusV2" as const, cbor: program }), datum: async () => ({ cbor: raw }), utxos: async ({ body }: {
            body: {
                refs?: Array<{
                    txHash: string;
                    index: number;
                }>;
                addresses?: string[];
                address?: string;
                unit?: string;
            };
        }) => rows.filter(r => body.refs ? body.refs.some(q => q.txHash === r.txHash && q.index === r.index) : body.addresses ? body.addresses.includes(r.address) : body.address ? body.address === r.address : r.assets.some(a => a.unit === body.unit)), evaluate: async ({ body }: {
            body: {
                cbor: string;
            };
        }) => { const output = await run({ cbor: body.cbor, rows, protocol }, "TestBrowserScriptEvaluationFixture"), line = output.split("\n").find(l => l.startsWith("SCRIPT_EVALUATION:")); if (!line)
            throw new Error(output); evaluated.push(body.cbor); return JSON.parse(line.slice("SCRIPT_EVALUATION:".length)); } };
    const client = makePublicChainClient(api as unknown as PublicAPI, "mainnet"), witness = options.inline ? undefined : authenticateDatum(raw, hash), settlement = planVenueValue(jpgValueSourceFromUtxo(decodeUTxO(source), witness), action, walletAddress, await client.getProtocolParameters(), isOffer ? target : "");
    const common = { id: "venue-value-source", chain: "cardano" as const, venue: profile === "wayup-ask" ? "wayup" as const : "jamonbread" as const, marketProfile: profile, marketAddress: source.address, utxo: { txHash: source.txHash, index: source.index }, marketOrder: settlement.order.manifest, marketTerms: settlement.terms };
    const listing: Listing = { ...common, marketOwnerKey: owner, seller: settlement.order.manifest.refundAddress, priceLovelace: settlement.price.toString(), name: "Complete venue source", image: "", asset: { unit: target, policyId: target.slice(0, 56), assetName: target.slice(56), quantity: "1" }, collectionPolicyId: target.slice(0, 56) };
    const offer: Offer = { ...common, kind: options.collection ? "collection" : "asset", policyId: target.slice(0, 56), ...(options.collection ? {} : { assetName: target.slice(56) }), amountLovelace: "100000000", offeror: maker };
    const build = action === "buy" || action === "unlist" ? { action, listings: [listing] } : action === "accept-offer" ? { action, offer, assetUnit: target } : { action, offer };
    const intent: TxIntent = { kind: action, chain: "cardano", venue: common.venue, description: "Review complete original venue Value", aggroService: action === "buy", notes: [], payouts: [...settlement.presentation, ...(action === "buy" ? [{ address: release.serviceAddress, lovelace: "5000000", label: "Aggro service fee", side: "debit" as const }] : [])], build };
    const wallet: BuildWallet = { changeAddress: walletAddress, addresses: [walletAddress, ...(options.alternate ? [targetHolder] : [])] };
    if (action === "buy")
        wallet.feeQuote = { id: "local-venue-value", programId: "venue-value-program", network: "mainnet", releaseId: release.id, changeAddress: walletAddress, action: "buy", assetCount: 1, confirmedCount: 0, tier: 0, serviceLovelace: "5000000", identityVerified: false, feeAuthorizationKeyHash: authority, expiresAt: new Date(Date.now() + 300000).toISOString(), expiresAtSlot: (Time.unixTimeToSlot(BigInt(Date.now()), mainnet.slotConfig) + 300n).toString() };
    return { profile, action, rows, source, raw, witness, client, intent, wallet, settlement, evaluated };
}
type Environment = Awaited<ReturnType<typeof environment>>;
function fixture(e: Environment, built?: {
    cbor: string;
    hash: string;
}) { return { release, protocol, rows: e.rows, tip: Number(Time.unixTimeToSlot(BigInt(Date.now()), mainnet.slotConfig)), seed: Buffer.from(seed, "hex").toString("base64"), request: { cbor: built?.cbor ?? "", bodyHash: built?.hash ?? "", intent: e.intent, wallet: { changeAddress: e.wallet.changeAddress, addresses: e.wallet.addresses ?? [] } } }; }
async function build(e: Environment) { const output = await run(fixture(e), "TestBrowserForeignPreparedFixture"), line = output.split("\n").find(l => l.startsWith("PREPARED_INTENT:")); if (!line)
    throw new Error(output); e.intent = JSON.parse(line.slice("PREPARED_INTENT:".length)) as TxIntent; return buildUnsignedTx({ intent: { ...e.intent, ...(e.wallet.feeQuote ? { feeQuote: e.wallet.feeQuote } : {}) }, wallet: e.wallet, network: "mainnet", client: e.client }); }
describe("complete JOB/Wayup Value browser/private candidate", () => {
    it.each(["jab-instant-buy", "wayup-ask"] as const)("balances exact pinned %s basket buy and retains every raw quantity", async (profile) => { const e = await environment(profile, "buy"), built = await build(e), tx = decodeDatumTransaction(built.cbor); expect(e.evaluated.at(-1)).toBe(built.cbor); for (const a of e.source.assets)
        expect(tx.body.outputs.filter(o => Address.toBech32(o.address) === actor).reduce((n, o) => n + Assets.getByUnit(o.assets, a.unit), 0n)).toBe(BigInt(a.quantity)); expect(tx.body.mint).toBeUndefined(); }, 180000);
    it.each([false, true])("existing JOB offer returns every incidental unit (same target=%s)", async (sameUnit) => { const e = await environment("jab-offer", "accept-offer", { sameUnit }), built = await build(e), tx = decodeDatumTransaction(built.cbor); expect(e.evaluated.at(-1)).toBe(built.cbor); expect(tx.body.outputs.filter(o => Address.toBech32(o.address) === maker).reduce((n, o) => n + Assets.getByUnit(o.assets, e.source.assets[0]!.unit), 0n)).toBe(0xffffffffffffffffn + (sameUnit ? 1n : 0n)); expect(e.intent.payouts.some(p => p.label === "Native escrow returned to maker" && p.assets?.[0]?.quantity === "18446744073709551615")).toBe(true); expect(await run({ ...fixture(e, built), validateOnly: true }, "TestBrowserProducedTransactionFixture")).toContain("PRIVATE_VALIDATION:"); }, 180000);
    it("accepts an ordinary NFT from a different connected HD payment key", async () => { const e = await environment("jab-offer", "accept-offer", { alternate: true }), built = await build(e), tx = decodeDatumTransaction(built.cbor); expect(new Set(tx.body.requiredSigners!.map(k => KeyHash.toHex(k)))).toEqual(new Set([actorKey, "99".repeat(28)])); expect(await run({ ...fixture(e, built), validateOnly: true }, "TestBrowserProducedTransactionFixture")).toContain("PRIVATE_VALIDATION:"); }, 180000);
    it.each(["jab-instant-buy", "wayup-ask", "jab-offer"] as const)("complete %s owner exit independently validates without a private fee", async (profile) => { const e = await environment(profile, profile === "jab-offer" ? "cancel-offer" : "unlist"), built = await build(e), tx = decodeDatumTransaction(built.cbor); for (const a of e.source.assets)
        expect(Assets.getByUnit(tx.body.outputs[0]!.assets, a.unit)).toBe(BigInt(a.quantity)); expect(tx.body.requiredSigners!.map(k => KeyHash.toHex(k))).toContain(e.settlement.requiredSigner); expect(await run({ ...fixture(e, built), validateOnly: true }, "TestBrowserProducedTransactionFixture")).toContain("PRIVATE_VALIDATION:"); }, 180000);
    it.skipIf(!hasDB).each(["jab-instant-buy", "wayup-ask"] as const)("actual holder quote and private authority gates %s basket", async (profile) => { const e = await environment(profile, "buy", { inline: true }), built = await build(e); expect(await run(fixture(e, built), "TestBrowserJPGValueAuthorizationFixture")).toContain("JPG_VALUE_AUTHORIZATION:"); }, 180000);
    it.skipIf(!hasDB).each(["jab-instant-buy", "jab-offer"] as const)("merged fee/royalty withdrawal remains independently confirmed for %s", async (profile) => { const e = await environment(profile, profile === "jab-offer" ? "accept-offer" : "buy", { royalty: true }), built = await build(e); expect(e.intent.payouts.filter(p => p.label === "Collection royalties").reduce((n, p) => n + BigInt(p.lovelace), 0n)).toBe(5000000n); expect(await run({ ...fixture(e, built), ...(profile === "jab-offer" ? { validateOnly: true } : {}) }, profile === "jab-offer" ? "TestBrowserProducedTransactionFixture" : "TestBrowserJPGValueAuthorizationFixture")).toContain("PASS"); }, 180000);
    it.skipIf(!hasDB)("Wayup owner absent from ordered payouts uses authenticated refund and normal private authorization", async () => {
        const e = await environment("wayup-ask", "buy", { ownerAbsent: true }), built = await build(e), tx = decodeDatumTransaction(built.cbor);
        const expected = addressFromPaymentStake(makerStake, null, "mainnet");
        expect(e.settlement.order.manifest.refundAddress).toBe(expected);
        expect(tx.body.outputs.some(o => Address.toBech32(o.address) === expected && Assets.lovelaceOf(o.assets) === 2000000n)).toBe(true);
        expect(await run(fixture(e,built),"TestBrowserJPGValueAuthorizationFixture")).toContain("JPG_VALUE_AUTHORIZATION:");
    },180000);
    it("Wayup owner absent from ordered payouts retains complete service-free stake-authorized exit", async () => {
        const e = await environment("wayup-ask", "unlist", { ownerAbsent: true }), built = await build(e), tx = decodeDatumTransaction(built.cbor);
        expect(Address.toBech32(tx.body.outputs[0]!.address)).toBe(maker);
        expect(tx.body.requiredSigners!.map(k => KeyHash.toHex(k))).toContain(makerStake);
        for (const asset of e.source.assets) expect(Assets.getByUnit(tx.body.outputs[0]!.assets, asset.unit)).toBe(BigInt(asset.quantity));
        expect(await run({...fixture(e,built),validateOnly:true},"TestBrowserProducedTransactionFixture")).toContain("PRIVATE_VALIDATION:");
    },180000);
    it("private JOB fill rejects missing native refund, treasury/review/source mutations", async () => {
        const e = await environment("jab-offer", "accept-offer", { collection: true }), built = await build(e), tx = decodeDatumTransaction(built.cbor), parameters = await e.client.getProtocolParameters();
        const last = e.settlement.allOutputs.length - 1;
        const redirectBody = new TransactionBody.TransactionBody({ ...tx.body, outputs: tx.body.outputs.map((o, i) => i === last ? new TxOut.TransactionOutput({ ...o, address: Address.fromBech32(actor) }) : o) }), redirect = withDatumWitnesses(new Transaction.Transaction({ ...tx, body: redirectBody }), [e.witness!], parameters), redirectCbor = serializeDatumTransaction(redirect);
        expect(await run({ cbor: redirectCbor, rows: e.rows, protocol }, "TestBrowserScriptEvaluationFixture")).toContain("SCRIPT_EVALUATION:");
        await expect(run({ ...fixture(e, { cbor: redirectCbor, hash: TransactionHash.toHex(TransactionBody.toHash(redirectBody)) }), validateOnly: true }, "TestBrowserProducedTransactionFixture")).rejects.toThrow();
        for (const index of [1, e.settlement.allOutputs.length - 1]) {
            const body = new TransactionBody.TransactionBody({ ...tx.body, outputs: tx.body.outputs.map((o, i) => i === index ? new TxOut.TransactionOutput({ ...o, assets: Assets.merge(o.assets, index === 1 ? Assets.fromLovelace(-1n) : Assets.fromHexStrings(fungible, "", -1n, 0n)) }) : o) }), altered = withDatumWitnesses(new Transaction.Transaction({ ...tx, body }), [e.witness!], parameters);
            await expect(run({ ...fixture(e, { cbor: serializeDatumTransaction(altered), hash: TransactionHash.toHex(TransactionBody.toHash(body)) }), validateOnly: true }, "TestBrowserProducedTransactionFixture")).rejects.toThrow();
        }
        const original = e.intent;
        e.intent = { ...e.intent, payouts: e.intent.payouts.filter(p => p.label !== "Native escrow returned to maker") };
        await expect(run({ ...fixture(e, built), validateOnly: true }, "TestBrowserProducedTransactionFixture")).rejects.toThrow();
        e.intent = original;
        e.rows[0] = { ...e.source, datumHash: "00".repeat(32) };
        await expect(run({ ...fixture(e, built), validateOnly: true }, "TestBrowserProducedTransactionFixture")).rejects.toThrow();
    }, 180000);
});
