// @vitest-environment node
import { Address, Assets, Data, KeyHash, PrivateKey, ScriptHash, Time, Transaction, TransactionBody, TransactionHash, TxOut, mainnet } from "@evolution-sdk/evolution";
import { blake2b } from "@noble/hashes/blake2.js";
import type { ContractRelease, PublicUTxO } from "@aggro/api";
import type { Listing, Offer, MarketPaymentSelection, TxIntent } from "@aggro/types";
import { afterAll, beforeAll, describe, expect, it } from "vitest";
import deployments from "../test-fixtures/legacy-deployments.json";
import protocol from "../test-fixtures/mainnet-protocol-2026-10-14.json";
import { createForeignGoHarness } from "../test-fixtures/foreign-browser-harness.ts";
import { approvedReleases } from "./approved-release.ts";
import { buildUnsignedTx, type BuildWallet } from "./build-tx.ts";
import { compileRelease } from "./release-cli.ts";
import { authenticateDatum, datumWitnessPreimages, decodeDatumTransaction, serializeDatumTransaction, withDatumWitnesses } from "./datum-witness.ts";
import { bytesToHex, hexToBytes } from "./hex.ts";
import { plutusAddress } from "./jpg-market.ts";
import { jpgValueSourceFromUtxo } from "./jpg-value-ask.ts";
import { LEGACY_JPG_VALUE_HASH, planLegacyJpgValue } from "./legacy-jpg-value.ts";
import { legacyFeeReceipt } from "./legacy-fee-authorization.ts";
import { decodeUTxO, makePublicChainClient, type PublicAPI } from "./public-provider.ts";
import { addressFromPaymentStake, scriptAddressFromHash } from "./scripts.ts";
import { databaseBackedIntegrationEnabled } from "./integration-prerequisites.ts";
const seed = "11".repeat(32), buyerKey = KeyHash.toHex(KeyHash.fromPrivateKey(PrivateKey.fromHex(seed))), buyer = addressFromPaymentStake(buyerKey, "77".repeat(28), "mainnet"), owner = "22".repeat(28), seller = addressFromPaymentStake(owner, "66".repeat(28), "mainnet"), royalty = addressFromPaymentStake("44".repeat(28), null, "mainnet"), authority = KeyHash.toHex(KeyHash.fromPrivateKey(PrivateKey.fromHex("79".repeat(32))));
const policy = "aa".repeat(28), otherPolicy = "bb".repeat(28), base = "33".repeat(28), units = [base + "01", base + "02", "44".repeat(28) + "03", "55".repeat(28)], sourceRef = { txHash: "88".repeat(32), index: 1 }, sourceAddress = scriptAddressFromHash(ScriptHash.fromHex(LEGACY_JPG_VALUE_HASH), "mainnet"), max = 0xffffffffffffffffn;
const c = (...fields: Data.Data[]) => new Data.Constr({ index: 0n, fields });
let release: ContractRelease, harness: ReturnType<typeof createForeignGoHarness>;
const previous = approvedReleases.mainnet, hasDB = databaseBackedIntegrationEnabled();
beforeAll(() => { release = compileRelease("mainnet", "01".repeat(32) + "#0", "legacy-jpg-value-candidate", authority); approvedReleases.mainnet = release; harness = createForeignGoHarness({}); }, 60000);
afterAll(() => { harness?.cleanup(); approvedReleases.mainnet = previous; });
const marker = <T>(output: string, prefix: string): T => { const line = output.split("\n").find(l => l.startsWith(prefix)); if (!line)
    throw new Error(output); return JSON.parse(line.slice(prefix.length)) as T; };
type Form = "ada" | "native" | "mixed" | "aggregate" | "same-unit" | "offer";
async function environment(form: Form = "ada", exit = false) {
    const offer = form === "offer", action = offer ? exit ? "cancel-offer" : "accept-offer" : exit ? "unlist" : "buy", actor = exit ? seller : buyer;
    const expected = (ada: bigint, exact: bigint = 0n, wild: bigint = 0n, p = policy, name = "") => new Map<Data.Data, Data.Data>([...(ada > 0n ? [[new Uint8Array(), c(0n, new Map([[new Uint8Array(), ada]]))] as [
                Data.Data,
                Data.Data
            ]] : []), ...(exact > 0n || wild > 0n ? [[hexToBytes(p), c(wild, new Map(exact > 0n ? [[name ? hexToBytes(name) : new Uint8Array(), exact]] : []))] as [
                Data.Data,
                Data.Data
            ]] : [])]);
    const payment = form === "same-unit" ? units[0]! : policy;
    let payouts: Data.Data[];
    if (form === "ada")
        payouts = [c(plutusAddress(seller), expected(40000000n))];
    else if (form === "aggregate")
        payouts = [c(plutusAddress(seller), expected(0n, max, 1n))];
    else if (form === "same-unit")
        payouts = [c(plutusAddress(seller), expected(0n, 7n, 0n, payment.slice(0, 56), payment.slice(56)))];
    else if (offer)
        payouts = [c(plutusAddress(seller), expected(4000000n, 7n, 2n)), c(plutusAddress(royalty), expected(3000000n, 9007199254740993n, 0n, otherPolicy, "01"))];
    else
        payouts = [c(plutusAddress(seller), expected(form === "mixed" ? 7000000n : 0n, 9007199254740993n, 2n)), c(plutusAddress(royalty), expected(form === "mixed" ? 3000000n : 0n, 13n))];
    const raw = Data.toCBORHex(c(hexToBytes(owner), payouts)), datumHash = bytesToHex(blake2b(hexToBytes(raw), { dkLen: 32 })), source: PublicUTxO = { ...sourceRef, address: sourceAddress, lovelace: offer ? "60000000" : "2000000", assets: offer ? [] : units.map((unit, i) => ({ unit, quantity: ["7", "1", "9007199254740993", max.toString()][i]! })), datumType: "hash", datumHash, datum: raw };
    const funding: PublicUTxO[] = [{ txHash: "a1".repeat(32), index: 0, address: actor, lovelace: "90000000", assets: [] }, { txHash: "a2".repeat(32), index: 0, address: actor, lovelace: "90000000", assets: [] }, { txHash: "b1".repeat(32), index: 0, address: actor, lovelace: "60000000", assets: [] }, { txHash: "b2".repeat(32), index: 0, address: actor, lovelace: "60000000", assets: [] }];
    if (form === "aggregate") {
        funding[0]!.assets = [{ unit: policy, quantity: max.toString() }];
        funding[1]!.assets = [{ unit: policy, quantity: "1" }];
    }
    else if (form === "same-unit")
        funding[0]!.assets = [{ unit: payment, quantity: "7" }];
    else if (form !== "ada") {
        funding[0]!.assets = [{ unit: policy, quantity: offer ? "7" : "9007199254740993" }, { unit: policy + "42", quantity: "2" }, ...(offer ? [{ unit: otherPolicy + "01", quantity: "9007199254740993" }] : [])];
        if (!offer)
            funding[1]!.assets = [{ unit: policy, quantity: "13" }];
    }
    const rows = [source, ...funding], selections: MarketPaymentSelection[] = form === "aggregate" ? [{ payoutIndex: 0, policyId: policy, assets: [{ unit: policy, quantity: "1" }] }] : form === "mixed" || form === "native" || offer ? [{ payoutIndex: 0, policyId: policy, assets: [{ unit: policy + "42", quantity: "2" }] }] : [];
    const evaluated: string[] = [];
    const api = { protocol: async () => protocol, chainContext: async () => { const slot = Time.unixTimeToSlot(BigInt(Date.now()), mainnet.slotConfig).toString(); return { network: "mainnet", slot, blockSlot: slot, unixTimeMs: Date.now().toString() }; }, script: async () => ({ language: "PlutusV1" as const, cbor: deployments.profiles.find(p => p.id === "jpg-legacy-offers")!.cbor }), datum: async () => ({ cbor: raw }), utxos: async ({ body }: {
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
        }) => { const result = marker<Array<{
            tag: "spend";
            index: number;
            memory: string;
            cpu: string;
        }>>(await harness.run({ cbor: body.cbor, rows, protocol }, "TestBrowserScriptEvaluationFixture"), "SCRIPT_EVALUATION:"); evaluated.push(body.cbor); return result; } };
    const client = makePublicChainClient(api as unknown as PublicAPI, "mainnet"), utxo = decodeUTxO(source), witness = authenticateDatum(raw, datumHash), settlement = planLegacyJpgValue(jpgValueSourceFromUtxo(utxo, witness), action, actor, await client.getProtocolParameters(), exit ? [] : selections, action === "buy" ? authority : undefined), g = settlement.order, service = action === "buy" ? 5000000n : 0n;
    const common = { id: "legacy-jpg-value", chain: "cardano" as const, venue: "jpg-v2" as const, marketProfile: "jpg-legacy-offers", marketAddress: sourceAddress, utxo: sourceRef, marketOrder: settlement.manifest, marketTerms: settlement.terms };
    const listing: Listing = { ...common, marketOwnerKey: owner, seller, priceLovelace: g.price.toString(), priceAssets: settlement.priceAssets, asset: { unit: units[0]!, policyId: base, assetName: "01", quantity: "7" }, collectionPolicyId: base, name: "Complete source", image: "" };
    const o: Offer = { ...common, offeror: seller, kind: g.kind === "collection" ? "collection" : "asset", policyId: g.policyId, ...(g.kind === "asset" ? { assetName: g.assetName } : {}), amountLovelace: g.price.toString() };
    const intent: TxIntent = { kind: action, chain: "cardano", venue: "jpg-v2", aggroService: action === "buy", description: "Original V1 complete Value", notes: [], payouts: [...settlement.presentation, ...(service > 0n ? [{ address: release.serviceAddress, lovelace: service.toString(), label: "Aggro service fee", side: "debit" as const }] : [])], build: offer ? { action: exit ? "cancel-offer" : "accept-offer", offer: o, ...(!exit ? { selectedPayments: selections } : {}) } : { action: exit ? "unlist" : "buy", listings: [listing], ...(!exit ? { selectedPayments: selections } : {}) } };
    const wallet: BuildWallet = { changeAddress: actor, addresses: [actor], operationWalletSpends: new Map(), operationServiceRequired: action === "buy", expectedServiceAddress: release.serviceAddress, expectedServiceLovelace: service, ...(action === "buy" ? { feeQuote: { id: "legacy-jpg-local-quote", programId: "browser-program", network: "mainnet", releaseId: release.id, changeAddress: actor, action: "buy", assetCount: 1, confirmedCount: 0, tier: 0, serviceLovelace: service.toString(), identityVerified: false, feeAuthorizationKeyHash: authority, expiresAt: new Date(Date.now() + 300000).toISOString(), expiresAtSlot: (Time.unixTimeToSlot(BigInt(Date.now()), mainnet.slotConfig) + 300n).toString() } } : {}) };
    return { form, exit, source, rows, raw, utxo, witness, client, intent, wallet, settlement, evaluated, payment };
}
type Environment = Awaited<ReturnType<typeof environment>>;
const fixture = (e: Environment, built?: {
    cbor: string;
    hash: string;
}) => ({ release, protocol, rows: e.rows, tip: Number(Time.unixTimeToSlot(BigInt(Date.now()), mainnet.slotConfig)), request: { cbor: built?.cbor ?? "", bodyHash: built?.hash ?? "", intent: e.intent, wallet: { changeAddress: e.wallet.changeAddress, addresses: e.wallet.addresses ?? [] } }, loyalty: e.intent.kind === "buy", validateOnly: true });
async function prepare(e: Environment) { e.intent = marker<TxIntent>(await harness.run(fixture(e), "TestBrowserForeignPreparedFixture"), "PREPARED_INTENT:"); return e; }
async function build(e: Environment) { return buildUnsignedTx({ intent: { ...e.intent, ...(e.wallet.feeQuote ? { feeQuote: e.wallet.feeQuote } : {}) }, wallet: e.wallet, network: "mainnet", client: e.client }); }
describe("original a55f complete Value candidate", () => {
    it.each(["ada", "native", "mixed", "aggregate", "same-unit", "offer"] as const)("prepares, balances and executes original V1 %s", async (form) => { const e = await prepare(await environment(form)), built = await build(e), tx = decodeDatumTransaction(built.cbor); expect(e.evaluated.at(-1)).toBe(built.cbor); expect(tx.body.requiredSigners!.map(k => KeyHash.toHex(k))).toEqual([buyerKey]); expect(datumWitnessPreimages(built.cbor)).toEqual([e.raw]); expect(tx.body.referenceInputs?.length ?? 0).toBe(0); expect([...tx.body.outputs, ...(tx.body.collateralReturn ? [tx.body.collateralReturn] : [])].some(o => o.datumOption?._tag === "InlineDatum")).toBe(false); if (form === "offer") {
        expect(tx.body.mint).toBeUndefined();
        expect(e.intent.build?.action === "accept-offer" && e.intent.build.offer.amountLovelace).toBe("60000000");
    }
    else {
        const receipt = legacyFeeReceipt(authority, sourceRef), delivery = tx.body.outputs.find(o => Assets.getByUnit(o.assets, receipt.unit) === 1n)!;
        expect(Address.toBech32(delivery.address)).toBe(buyer);
        for (const a of e.source.assets)
            expect(Assets.getByUnit(delivery.assets, a.unit).toString()).toBe(a.quantity);
        expect(tx.witnessSet.nativeScripts).toHaveLength(1);
        if (form === "same-unit")
            expect(tx.body.outputs.filter(o => Address.toBech32(o.address) === seller).reduce((q, o) => q + Assets.getByUnit(o.assets, e.payment), 0n)).toBe(7n);
    } }, 180000);
    it.each([false, true])("owner exit preserves full raw source (offer %s)", async (offer) => { const e = await prepare(await environment(offer ? "offer" : "mixed", true)), built = await build(e), tx = decodeDatumTransaction(built.cbor); expect(tx.body.requiredSigners!.map(k => KeyHash.toHex(k))).toEqual([owner]); expect(tx.body.mint).toBeUndefined(); expect(Address.toBech32(tx.body.outputs[0]!.address)).toBe(seller); for (const a of e.source.assets)
        expect(Assets.getByUnit(tx.body.outputs[0]!.assets, a.unit).toString()).toBe(a.quantity); expect(await harness.run(fixture(e, built), "TestBrowserProducedTransactionFixture")).toContain("PRIVATE_VALIDATION: exact browser body accepted"); }, 180000);
    it("requires independent same-unit wallet consideration", async () => { const e = await prepare(await environment("same-unit")); for (const u of e.rows.slice(1))
        u.assets = []; await expect(build(e)).rejects.toThrow(/wallet lacks/); }, 180000);
    it.skipIf(!hasDB).each(["ada", "mixed", "aggregate", "same-unit", "offer"] as const)("actual Go final-body validation, no signing/submission (%s)", async (form) => { const e = await prepare(await environment(form)), built = await build(e); expect(await harness.run(fixture(e, built), "TestBrowserProducedTransactionFixture")).toContain("PRIVATE_VALIDATION: exact browser body accepted"); }, 180000);
    it.skipIf(!hasDB)("private boundary rejects missing delivery, native payout, receipt and extra signer", async () => { const e = await prepare(await environment("mixed")), built = await build(e), tx = decodeDatumTransaction(built.cbor), parameters = await e.client.getProtocolParameters(), receipt = legacyFeeReceipt(authority, sourceRef), delivery = tx.body.outputs.findIndex(o => Assets.getByUnit(o.assets, receipt.unit) === 1n); const changed = [new TransactionBody.TransactionBody({ ...tx.body, outputs: tx.body.outputs.map((o, i) => i === delivery ? new TxOut.TransactionOutput({ ...o, assets: Assets.merge(o.assets, Assets.fromHexStrings(base, "01", -1n, 0n)) }) : o) }), new TransactionBody.TransactionBody({ ...tx.body, outputs: tx.body.outputs.map((o, i) => i === 0 ? new TxOut.TransactionOutput({ ...o, assets: Assets.merge(o.assets, Assets.fromHexStrings(policy, "", -1n, 0n)) }) : o) }), new TransactionBody.TransactionBody({ ...tx.body, mint: undefined }), new TransactionBody.TransactionBody({ ...tx.body, requiredSigners: [...tx.body.requiredSigners!, KeyHash.fromHex(authority)] })]; for (const body of changed) {
        const altered = withDatumWitnesses(new Transaction.Transaction({ ...tx, body }), [e.witness], parameters);
        await expect(harness.run(fixture(e, { cbor: serializeDatumTransaction(altered), hash: TransactionHash.toHex(TransactionBody.toHash(body)) }), "TestBrowserProducedTransactionFixture")).rejects.toThrow();
    } }, 180000);
});
