// @vitest-environment node
import { Address, Assets, CBOR, Data, KeyHash, PrivateKey, Redeemer, Redeemers, Time, Transaction, TransactionHash, TransactionBody, TransactionInput, TransactionWitnessSet, TxOut, mainnet } from "@evolution-sdk/evolution";
import { blake2b } from "@noble/hashes/blake2.js";
import type { ContractRelease, PublicUTxO } from "@aggro/api";
import type { Listing, Offer, TxIntent } from "@aggro/types";
import { afterAll, beforeAll, describe, expect, it, vi } from "vitest";
// Candidate actions are admitted only in this process and its disposable Go catalog.
vi.mock("../../../backend/registry/market-profiles.json", async original => {
    const { default: catalog } = await original<{ default: typeof import("../../../backend/registry/market-profiles.json") }>();
    return { default: { ...catalog, profiles: catalog.profiles.map(profile => profile.id === "tokenriot-market" ? { ...profile, actions: { ...profile.actions, acceptOffer: true, cancelOffer: true } } : profile) } };
});
import evidence from "../test-fixtures/tokenriot-mainnet.json";
import protocol from "../test-fixtures/mainnet-protocol-2026-10-14.json";
import { createForeignGoHarness } from "../test-fixtures/foreign-browser-harness.ts";
import { approvedReleases } from "./approved-release.ts";
import { buildUnsignedTx } from "./build-tx.ts";
import { walletWitnessFormat } from "./datum-witness.ts";
import { compileRelease } from "./release-cli.ts";
import { applyFeeQuote, type FeeQuote } from "./fees.ts";
import { databaseBackedIntegrationEnabled } from "./integration-prerequisites.ts";
import { bytesToHex, hexToBytes } from "./hex.ts";
import { makePublicChainClient, type PublicAPI } from "./public-provider.ts";
import { addressFromPaymentStake } from "./scripts.ts";
import { decodeTokenRiotDatum, tokenRiotPayToAddress, tokenRiotPayToData } from "./tokenriot-market.ts";
import { parseTokenRiotValueOrder } from "./tokenriot-complete-value.ts";
import { assertStagedRecoveryOutput, deriveStagedRecoveryProof, parseStagedRecoveryReview, stagedRecoveryReview, verifyStagedWalletOutput } from "./staged-recovery.ts";
const hasDB = databaseBackedIntegrationEnabled(), authority = KeyHash.toHex(KeyHash.fromPrivateKey(PrivateKey.fromHex("79".repeat(32))));
const seed = "11".repeat(32), walletKey = KeyHash.toHex(KeyHash.fromPrivateKey(PrivateKey.fromHex(seed))), wallet = addressFromPaymentStake(walletKey, "22".repeat(28), "mainnet");
const nativePolicy = "cd".repeat(28), nativeUnit = nativePolicy + "41", remote = { payment: "77".repeat(28), stake: "88".repeat(28) };
const c = (index: number, fields: Data.Data[]) => new Data.Constr({ index: BigInt(index), fields });
function withDatum(row: PublicUTxO, data: Data.Data): PublicUTxO { const datum = Data.toCBORHex(data); return { ...row, datum, datumHash: bytesToHex(blake2b(hexToBytes(datum), { dkLen: 32 })) }; }
function rewrite(row: PublicUTxO, index: number, value: Data.Data): PublicUTxO { const data = Data.fromCBORHex(String(row.datum)); if (!(data instanceof Data.Constr))
    throw new Error("constructor fixture missing"); return withDatum(row, c(Number(data.index), data.fields.map((v, i) => i === index ? value : v))); }
type Scenario = "token" | "empty-name" | "wildcard" | "locked" | "ada-offer" | "native-offer" | "cancel";
function environment(scenario: Scenario) {
    const historical = evidence.witnesses[1]!.input;
    let source: PublicUTxO = { txHash: historical.txHash, index: historical.index, address: historical.address, lovelace: historical.lovelace, assets: historical.assets, datumType: "inline", datum: historical.datumCbor, datumHash: historical.datumHash };
    const recovering = scenario === "locked" || scenario.includes("offer");
    if (recovering)
        source = rewrite(source, 0, tokenRiotPayToData({ payment: walletKey, stake: "66".repeat(28) }));
    if (["token", "empty-name", "wildcard"].includes(scenario))
        source = rewrite(source, 1, c(0, [hexToBytes(nativePolicy), scenario === "empty-name" ? new Uint8Array() : hexToBytes("41"), 100n, scenario === "wildcard" ? 1n : 0n]));
    if (scenario === "locked")
        source = rewrite(source, 2, c(0, [BigInt(Date.now()) - 1000n, BigInt(Date.now()) + 600000n]));
    const d = decodeTokenRiotDatum(source.datum);
    if (d?.kind !== "ask")
        throw new Error("ask fixture missing");
    const unit = source.assets[0]!.unit, paymentUnit = scenario === "empty-name" ? nativePolicy : nativeUnit;
    const listing: Listing = { id: "tokenriot-remaining-ask", chain: "cardano", venue: "tokenriot", utxo: { txHash: source.txHash, index: source.index }, marketProfile: "tokenriot-market", marketAddress: source.address, marketOwnerKey: d.owner.payment, seller: tokenRiotPayToAddress(d.owner), priceLovelace: d.payment.policyId ? "0" : d.payment.amount.toString(), name: "Qualified Token Riot source", image: "", asset: { unit, policyId: unit.slice(0, 56), assetName: unit.slice(56), quantity: "1" }, collectionPolicyId: unit.slice(0, 56), ...(d.payment.policyId ? { nativePrice: { policyId: d.payment.policyId, assetName: d.payment.assetName, quantity: d.payment.amount.toString(), anyToken: d.payment.anyToken !== 0n } } : {}) };
    const owner = scenario === "cancel" ? { payment: walletKey, stake: "66".repeat(28) } : remote;
    const offered: PublicUTxO = withDatum({ txHash: "ef".repeat(32), index: 1, address: source.address, lovelace: "4000000", assets: scenario === "ada-offer" ? [] : [{ unit: nativeUnit, quantity: "500" }], datumType: "inline" }, c(2, [tokenRiotPayToData(owner), c(0, [hexToBytes(source.txHash), BigInt(source.index)]), c(0, [1n]), c(0, [new Uint8Array(), new Uint8Array(), 0n, 0n])]));
    const offer: Offer = { id: "tokenriot-remaining-offer", venue: "tokenriot", chain: "cardano", utxo: { txHash: offered.txHash, index: offered.index }, kind: "asset", policyId: unit.slice(0, 56), assetName: unit.slice(56), amountLovelace: offered.lovelace, offeror: tokenRiotPayToAddress(owner), marketProfile: "tokenriot-market", marketAddress: offered.address, targetListing: listing.utxo, ...(offered.assets.length ? { amountAssets: offered.assets } : {}) };
    const action = scenario === "locked" ? "unlist" : scenario === "cancel" ? "cancel-offer" : scenario.includes("offer") ? "accept-offer" : "buy";
    const intent: TxIntent = { kind: action, venue: "tokenriot", chain: "cardano", description: "Pinned Token Riot remaining branch execution", aggroService: action === "buy", payouts: action === "buy" ? [{ address: release.serviceAddress, lovelace: "5000000", label: "Aggro service fee" }] : [], notes: [], build: action === "buy" ? { action, listings: [listing], ...(scenario === "wildcard" ? { selectedPaymentUnit: paymentUnit } : {}) } : action === "unlist" ? { action, listings: [listing] } : action === "cancel-offer" ? { action, offer } : { action, offer, listing, assetUnit: unit } };
    const configuration: PublicUTxO = { ...evidence.configuration, datum: evidence.configuration.datumCbor, datumType: "inline" };
    const rows: PublicUTxO[] = [source, configuration, offered, { txHash: "aa".repeat(32), index: 0, address: wallet, lovelace: "500000000", assets: [{ unit: paymentUnit, quantity: "1000" }] }, { txHash: "bb".repeat(32), index: 0, address: wallet, lovelace: "50000000", assets: [] }];
    if (scenario === "cancel")
        rows.splice(rows.indexOf(source), 1);
    return { scenario, intent, source, offered, configuration, rows, unit, paymentUnit, walletContext: { changeAddress: wallet, addresses: [wallet] } };
}
type Environment = ReturnType<typeof environment>;
let release: ContractRelease, harness: ReturnType<typeof createForeignGoHarness>;
const previous = approvedReleases.mainnet;
beforeAll(() => { release = compileRelease("mainnet", "01".repeat(32) + "#0", "private-tokenriot-remaining", authority); approvedReleases.mainnet = release; harness = createForeignGoHarness({ "tokenriot-market": ["acceptOffer", "cancelOffer"] }); vi.useFakeTimers({ toFake: ["Date"] }); vi.setSystemTime(new Date("2026-10-21T00:00:00.875Z")); }, 60_000);
afterAll(() => { harness?.cleanup(); approvedReleases.mainnet = previous; vi.useRealTimers(); });
function marker<T>(output: string, prefix: string): T { const line = output.split("\n").find(l => l.startsWith(prefix)); if (!line)
    throw new Error(output); return JSON.parse(line.slice(prefix.length)) as T; }
function fixture(env: Environment, intent: TxIntent, built?: {
    cbor: string;
    hash: string;
}) { return { release, loyalty: intent.build?.action === "buy", request: { cbor: built?.cbor ?? "", bodyHash: built?.hash ?? "", intent, wallet: env.walletContext }, rows: env.rows, protocol, tip: Number(Time.unixTimeToSlot(BigInt(Date.now()), mainnet.slotConfig)), seed: Buffer.from(seed, "hex").toString("base64") }; }
async function prepare(env: Environment) {
    const intent = marker<TxIntent>(await harness.run(fixture(env, env.intent), "TestBrowserForeignPreparedFixture"), "PREPARED_INTENT:");
    if (intent.build?.action !== "buy") return intent;
    const slot = Time.unixTimeToSlot(BigInt(Date.now()), mainnet.slotConfig);
    const quote: FeeQuote = { id: "private-tokenriot-quote", programId: "browser-program", network: "mainnet", releaseId: release.id, changeAddress: wallet, action: "buy", assetCount: 1, confirmedCount: 0, tier: 0, serviceLovelace: "5000000", identityVerified: false, feeAuthorizationKeyHash: authority, expiresAt: new Date(Date.now() + 300_000).toISOString(), expiresAtSlot: (slot + 300n).toString() };
    return applyFeeQuote(intent, quote);
}
function clientFor(env: Environment, query?: (refs: readonly {
    txHash: string;
    index: number;
}[], rows: PublicUTxO[]) => PublicUTxO[]) {
    const evaluated: string[] = [];
    const api = { protocol: async () => protocol, chainContext: async () => ({ network: "mainnet", slot: Time.unixTimeToSlot(BigInt(Date.now()), mainnet.slotConfig).toString(), blockSlot: Time.unixTimeToSlot(BigInt(Date.now()), mainnet.slotConfig).toString(), unixTimeMs: Date.now().toString() }), utxos: async ({ body }: {
            body: {
                addresses?: string[];
                address?: string;
                unit?: string;
                refs?: Array<{
                    txHash: string;
                    index: number;
                }>;
            };
        }) => { const rows = env.rows.filter(r => body.addresses ? body.addresses.includes(r.address) : body.address ? body.address === r.address : body.unit ? r.assets.some(a => a.unit === body.unit) : body.refs?.some(ref => ref.txHash === r.txHash && ref.index === r.index)); return query && body.refs ? query(body.refs, rows) : rows; }, script: async ({ path }: {
            path: {
                hash: string;
            };
        }) => { const program = Object.values(evidence.programs).find(p => p.hash === path.hash); if (!program)
            throw new Error("Unrecognized program hash"); return { language: "PlutusV2" as const, cbor: program.cbor }; }, evaluate: async ({ body }: {
            body: {
                cbor: string;
            };
        }) => { evaluated.push(body.cbor); return marker<Array<{
            tag: "spend";
            index: number;
            memory: string;
            cpu: string;
        }>>(await harness.run({ cbor: body.cbor, rows: env.rows, protocol }, "TestBrowserScriptEvaluationFixture"), "SCRIPT_EVALUATION:"); } };
    return { client: makePublicChainClient(api as unknown as PublicAPI, "mainnet"), evaluated };
}
type Produced = { env: Environment; intent: TxIntent; built: { cbor: string; hash: string }; tx: Transaction.Transaction };
const produced = new Map<Scenario, Produced>();
function mutated(result: Produced, body: TransactionBody.TransactionBody) {
    const tx = new Transaction.Transaction({ ...result.tx, body });
    return { cbor: Transaction.toCBORHexWithFormat(tx, walletWitnessFormat(result.built.cbor)), hash: TransactionHash.toHex(TransactionBody.toHash(body)) };
}
describe("Token Riot remaining browser to independent Go and exact deployed-program flows", () => {
    it.skipIf(!hasDB)("retains a locked C8 complete-source staged receipt across private validation and later config changes", async () => {
        const env = environment("locked"), ancillary = "de".repeat(28);
        env.source.assets = [...env.source.assets, { unit: ancillary, quantity: "18446744073709551615" }];
        if (env.intent.build?.action !== "unlist") throw new Error("locked source missing");
        const original = env.intent.build.listings[0]!;
        original.marketOrder = parseTokenRiotValueOrder({ ...env.source, datumType: "inline", datumCbor: String(env.source.datum) }).manifest;
        const intent = await prepare(env);
        if (intent.build?.action !== "unlist") throw new Error("prepared locked source missing");
        const listing = intent.build.listings[0]!, { client, evaluated } = clientFor(env), built = await buildUnsignedTx({ client, intent, wallet: env.walletContext, network: "mainnet" });
        expect(evaluated.at(-1)).toBe(built.cbor);
        expect(await harness.run({ ...fixture(env, intent, built), validateOnly: true }, "TestBrowserProducedTransactionFixture")).toContain("PRIVATE_VALIDATION:");
        const options = { ...built, listing, wallet: env.walletContext, network: "mainnet" as const }, review = stagedRecoveryReview({ ...options, intent });
        expect(review?.configurationRef).toEqual({ txHash: env.configuration.txHash, index: env.configuration.index });
        expect(review?.cashier.lovelace).toBe(listing.marketTerms!.payouts[0]!.lovelace);
        const receipt = parseStagedRecoveryReview(JSON.parse(JSON.stringify(review))), proof = deriveStagedRecoveryProof({ ...options, recoveryReview: receipt });
        expect(proof.assets).toEqual([...env.source.assets].sort((a, b) => a.unit.localeCompare(b.unit)));
        expect(proof.address).toBe(original.seller);
        expect(() => deriveStagedRecoveryProof({ ...options, listing: original, recoveryReview: receipt })).not.toThrow();
        const tx = Transaction.fromCBORHex(built.cbor), output = tx.body.outputs[proof.returnedUtxo.index]!, changeIndex = tx.body.outputs.findIndex((o, index) => index > 1 && Address.toBech32(o.address) === wallet);
        if (changeIndex < 0) throw new Error("ordinary change missing");
        const cash = tx.body.outputs[1]!, change = tx.body.outputs[changeIndex]!;
        const mutations = [
            new TransactionBody.TransactionBody({ ...tx.body, referenceInputs: undefined }),
            new TransactionBody.TransactionBody({ ...tx.body, referenceInputs: [new TransactionInput.TransactionInput({ transactionId: TransactionHash.fromHex("99".repeat(32)), index: BigInt(env.configuration.index) })] }),
            new TransactionBody.TransactionBody({ ...tx.body, outputs: tx.body.outputs.map((o, i) => i === 1 ? new TxOut.TransactionOutput({ ...cash, address: Address.fromBech32(wallet) }) : o) }),
            new TransactionBody.TransactionBody({ ...tx.body, outputs: tx.body.outputs.map((o, i) => i === 1 ? new TxOut.TransactionOutput({ ...cash, assets: Assets.merge(cash.assets, Assets.fromLovelace(1n)) }) : i === changeIndex ? new TxOut.TransactionOutput({ ...change, assets: Assets.merge(change.assets, Assets.fromLovelace(-1n)) }) : o) }),
            new TransactionBody.TransactionBody({ ...tx.body, outputs: tx.body.outputs.map((o, i) => i === proof.returnedUtxo.index ? new TxOut.TransactionOutput({ ...output, assets: Assets.merge(output.assets, Assets.fromHexStrings(ancillary, "", -1n)) }) : i === changeIndex ? new TxOut.TransactionOutput({ ...change, assets: Assets.merge(change.assets, Assets.fromHexStrings(ancillary, "", 1n)) }) : o) }),
        ];
        const result: Produced = { env, intent, built, tx };
        for (const body of mutations) {
            const altered = mutated(result, body);
            expect(() => deriveStagedRecoveryProof({ ...options, ...altered, recoveryReview: receipt })).toThrow();
            await expect(harness.run({ ...fixture(env, intent, altered), validateOnly: true }, "TestBrowserProducedTransactionFixture")).rejects.toThrow();
        }
        const redeemer = tx.witnessSet.redeemers!.toArray()[0]!, changed = new Transaction.Transaction({ ...tx, witnessSet: new TransactionWitnessSet.TransactionWitnessSet({ ...tx.witnessSet, redeemers: Redeemers.makeRedeemerMap([new Redeemer.Redeemer({ ...redeemer, data: c(0, []) })]) }) }), wrongRedeemer = { cbor: Transaction.toCBORHexWithFormat(changed, walletWitnessFormat(built.cbor)), hash: built.hash };
        expect(() => deriveStagedRecoveryProof({ ...options, ...wrongRedeemer, recoveryReview: receipt })).toThrow(/cancellation/);
        await expect(harness.run({ ...fixture(env, intent, wrongRedeemer), validateOnly: true }, "TestBrowserProducedTransactionFixture")).rejects.toThrow();
        // Restoration reads only the original receipt and returned output. The
        // previously referenced configuration may now be spent or replaced.
        env.rows.splice(env.rows.indexOf(env.configuration), 1);
        const restored = deriveStagedRecoveryProof({ ...options, recoveryReview: receipt });
        expect(restored).toEqual(proof);
        assertStagedRecoveryOutput(restored, [{ ...restored.returnedUtxo, address: restored.address, lovelace: restored.lovelace, assets: restored.assets }], "mainnet", env.walletContext);
        const walletOutput = CBOR.toCBORHex([CBOR.fromCBORHex(TransactionInput.toCBORHex(new TransactionInput.TransactionInput({ transactionId: TransactionHash.fromHex(built.hash), index: BigInt(restored.returnedUtxo.index) }))), CBOR.fromCBORHex(TxOut.toCBORHex(output))]);
        verifyStagedWalletOutput(restored, [walletOutput], "mainnet", env.walletContext);
    }, 180_000);
    for (const scenario of ["token", "empty-name", "wildcard", "locked", "ada-offer", "native-offer", "cancel"] as const) {
        it(`executes ${scenario} with exact full Values and explicit ADA/native amounts`, async () => {
            const env = environment(scenario), intent = await prepare(env), { client, evaluated } = clientFor(env);
            if (intent.build?.action === "buy") {
                const l = intent.build.listings[0]!;
                expect(l.priceAssets).toEqual([{ unit: env.paymentUnit, quantity: "100" }]);
                expect(BigInt(l.priceLovelace)).toBeGreaterThan(1000000n);
                expect(l.priceLovelace).not.toBe("100");
                expect(l.nativePrice?.quantity).toBe("100");
            }
            const built = await buildUnsignedTx({ client, intent, wallet: env.walletContext, network: "mainnet" });
            expect(evaluated.at(-1)).toBe(built.cbor);
            const tx = Transaction.fromCBORHex(built.cbor);
            expect(TransactionHash.toHex(TransactionBody.toHash(tx.body))).toBe(built.hash);
            expect(tx.body.referenceInputs?.some(r => TransactionHash.toHex(r.transactionId) === env.configuration.txHash) ?? false).toBe(scenario !== "cancel");
            const buyer = scenario.includes("offer") ? tokenRiotPayToAddress(remote) : scenario === "locked" ? tokenRiotPayToAddress({ payment: walletKey, stake: "66".repeat(28) }) : wallet;
            if (scenario !== "cancel") {
                const nft = tx.body.outputs.find(o => Assets.getByUnit(o.assets, env.unit) === 1n);
                expect(nft && Address.toBech32(nft.address)).toBe(buyer);
                expect(Assets.lovelaceOf(nft!.assets)).toBeGreaterThanOrEqual(BigInt(env.source.lovelace));
            }
            if (scenario === "cancel") {
                const refund = tx.body.outputs.find(o => Assets.getByUnit(o.assets, nativeUnit) === 500n);
                expect(refund && Address.toBech32(refund.address)).toBe(tokenRiotPayToAddress({ payment: walletKey, stake: "66".repeat(28) }));
                expect(Assets.lovelaceOf(refund!.assets)).toBeGreaterThanOrEqual(BigInt(env.offered.lovelace));
            }
            if (hasDB || intent.build?.action !== "buy") {
                const output = await harness.run(fixture(env, intent, built), "TestBrowserProducedTransactionFixture");
                expect(output).toContain("PASS");
                if (intent.build?.action === "buy") expect(tx.body.requiredSigners?.map(key => KeyHash.toHex(key))).toContain(authority);
            }
            produced.set(scenario, { env, intent, built, tx });
        }, 90000);
    }
    it("rejects changed native offer proceeds, NFT/refund, target, source Value and actor at the real private boundary", async () => {
        const result = produced.get("native-offer");
        if (!result) throw new Error("The exact private native-offer baseline must pass first.");
        const { tx, env, intent } = result;
        if (intent.build?.action !== "accept-offer") throw new Error("Expected paired offer.");
        const sellerIndex = tx.body.outputs.findIndex(output => Assets.getByUnit(output.assets, nativeUnit) === 500n), sellerOutput = tx.body.outputs[sellerIndex]!;
        const nftIndex = tx.body.outputs.findIndex(output => Assets.getByUnit(output.assets, env.unit) === 1n), nft = tx.body.outputs[nftIndex]!;
        const changeIndex = tx.body.outputs.findIndex((output, index) => index !== sellerIndex && index !== nftIndex && Address.toBech32(output.address) === wallet && !output.datumOption);
        if (changeIndex < 0) throw new Error("Expected ordinary change for conservation test.");
        const changedNative = tx.body.outputs.map((output, index) => index === sellerIndex ? new TxOut.TransactionOutput({ ...sellerOutput, assets: Assets.merge(sellerOutput.assets, Assets.fromHexStrings(nativePolicy, "41", -1n)) }) : index === changeIndex ? new TxOut.TransactionOutput({ ...output, assets: Assets.merge(output.assets, Assets.fromHexStrings(nativePolicy, "41", 1n)) }) : output);
        const bodies = [
            new TransactionBody.TransactionBody({ ...tx.body, outputs: changedNative }),
            new TransactionBody.TransactionBody({ ...tx.body, fee: tx.body.fee + 1n, outputs: tx.body.outputs.map((output, index) => index === nftIndex ? new TxOut.TransactionOutput({ ...nft, assets: Assets.merge(nft.assets, Assets.fromLovelace(-1n)) }) : output) }),
            new TransactionBody.TransactionBody({ ...tx.body, outputs: tx.body.outputs.map((output, index) => index === nftIndex ? new TxOut.TransactionOutput({ ...nft, address: Address.fromBech32(tokenRiotPayToAddress({ payment: remote.payment, stake: "99".repeat(28) })) }) : output) }),
            new TransactionBody.TransactionBody({ ...tx.body, requiredSigners: [KeyHash.fromHex(remote.payment)] }),
            new TransactionBody.TransactionBody({ ...tx.body, inputs: tx.body.inputs.filter(input => TransactionHash.toHex(input.transactionId) !== env.source.txHash) }),
        ];
        for (const body of bodies) await expect(harness.run(fixture(env, intent, mutated(result, body)), "TestBrowserProducedTransactionFixture")).rejects.toThrow(/actual browser-built transaction rejected by Go:/);
        const changedReview = structuredClone(intent);
        if (changedReview.build?.action !== "accept-offer") throw new Error("Expected paired review.");
        changedReview.build.offer.amountAssets![0]!.quantity = "501";
        await expect(harness.run(fixture(env, changedReview, result.built), "TestBrowserProducedTransactionFixture")).rejects.toThrow(/actual browser-built transaction rejected by Go:/);
        changedReview.build.offer.amountAssets![0]!.quantity = "500";
        changedReview.build.offer.targetListing = { ...env.source, index: env.source.index + 1 };
        await expect(harness.run(fixture(env, changedReview, result.built), "TestBrowserProducedTransactionFixture")).rejects.toThrow(/actual browser-built transaction rejected by Go:/);
        const original = fixture(env, intent, result.built);
        await expect(harness.run({ ...original, rows: original.rows.map(row => row.txHash === env.offered.txHash ? { ...row, assets: [{ unit: nativeUnit, quantity: "501" }] } : row) }, "TestBrowserProducedTransactionFixture")).rejects.toThrow(/actual browser-built transaction rejected by Go:/);
    }, 90000);

    it("returns a cancelled native offer without its stale target and rejects shortened or aliased full refunds", async () => {
        const result = produced.get("cancel");
        if (!result) throw new Error("The exact private cancellation baseline must pass first.");
        const { tx, env, intent } = result;
        expect(tx.body.inputs.some(input => TransactionHash.toHex(input.transactionId) === env.source.txHash)).toBe(false);
        expect(tx.body.requiredSigners?.map(key => KeyHash.toHex(key))).not.toContain(authority);
        const refundIndex = tx.body.outputs.findIndex(output => Assets.getByUnit(output.assets, nativeUnit) === 500n), refund = tx.body.outputs[refundIndex]!;
        const alias = addressFromPaymentStake(walletKey, "99".repeat(28), "mainnet");
        const bodies = [
            new TransactionBody.TransactionBody({ ...tx.body, fee: tx.body.fee + 1n, outputs: tx.body.outputs.map((output, index) => index === refundIndex ? new TxOut.TransactionOutput({ ...refund, assets: Assets.merge(refund.assets, Assets.fromLovelace(-1n)) }) : output) }),
            new TransactionBody.TransactionBody({ ...tx.body, outputs: tx.body.outputs.map((output, index) => index === refundIndex ? new TxOut.TransactionOutput({ ...refund, address: Address.fromBech32(alias) }) : output) }),
            new TransactionBody.TransactionBody({ ...tx.body, requiredSigners: [KeyHash.fromHex(remote.payment)] }),
        ];
        for (const body of bodies) await expect(harness.run(fixture(env, intent, mutated(result, body)), "TestBrowserProducedTransactionFixture")).rejects.toThrow(/actual browser-built transaction rejected by Go:/);
    }, 90000);

    it("rejects stale target fills, malformed amounts, changed confirmation and missing wildcard choice", async () => {
        const stale = environment("native-offer");
        stale.rows.splice(stale.rows.indexOf(stale.source), 1);
        await expect(prepare(stale)).rejects.toThrow(/live|spent/);
        const native = environment("token"), intent = await prepare(native);
        if (intent.build?.action !== "buy")
            throw new Error("buy missing");
        intent.build.listings[0]!.priceAssets![0]!.quantity = "101";
        await expect(buildUnsignedTx({ client: clientFor(native).client, intent, wallet: native.walletContext, network: "mainnet" })).rejects.toThrow(/payment assets/);
        const wildcard = environment("wildcard");
        if (wildcard.intent.build?.action !== "buy")
            throw new Error("buy missing");
        delete wildcard.intent.build.selectedPaymentUnit;
        await expect(prepare(wildcard)).rejects.toThrow(/payment token/);
        const changed = environment("locked"), prepared = await prepare(changed);
        prepared.payouts.find(p => p.label === "Venue fee")!.lovelace = "1";
        await expect(buildUnsignedTx({ client: clientFor(changed).client, intent: prepared, wallet: changed.walletContext, network: "mainnet" })).rejects.toThrow(/confirmation/);
    }, 90000);
    it("rejects a source or configuration disappearing after evaluation", async () => {
        const env = environment("native-offer"), intent = await prepare(env);
        let sourceReads = 0;
        const { client } = clientFor(env, (refs, rows) => { if (refs.some(r => r.txHash === env.source.txHash) && refs.length > 1) {
            sourceReads++;
            return rows.filter(r => r.txHash !== env.source.txHash);
        } return rows; });
        await expect(buildUnsignedTx({ client, intent, wallet: env.walletContext, network: "mainnet" })).rejects.toThrow(/liveness|inputs changed/);
        expect(sourceReads).toBeGreaterThan(0);
        const native = environment("token"), prepared = await prepare(native);
        let references = 0;
        const second = clientFor(native, (refs, rows) => { if (refs.some(r => r.txHash === native.configuration.txHash)) {
            references++;
            if (references > 1)
                return [];
        } return rows; });
        await expect(buildUnsignedTx({ client: second.client, intent: prepared, wallet: native.walletContext, network: "mainnet" })).rejects.toThrow(/configuration|reference|inputs changed/);
        expect(references).toBeGreaterThan(1);
    }, 90000);
});
