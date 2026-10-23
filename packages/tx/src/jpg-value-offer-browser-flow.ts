import { buildJpgPairedValueOperation } from "./jpg-paired-value-browser-flow.ts";
import { Address, Assets, Data, DatumHash, KeyHash, ScriptHash, Time, TransactionHash, TransactionInput, mainnet, type Transaction, type UTxO } from "@evolution-sdk/evolution";
import { blake2b } from "@noble/hashes/blake2.js";
import { marketProfileById, marketProfileCan, type TxBuildSpec, type TxIntent, type Payout, type MarketPaymentSelection } from "@aggro/types";
import type { BuildWallet, BuiltTx, finishTransaction } from "./build-tx.ts";
import type { ChainClient } from "./evolution.ts";
import type { NetworkId } from "./network.ts";
import { authenticateDatum, decodeDatumTransaction, datumWitnessPreimages, serializeDatumTransaction, transactionRedeemers, type AuthenticatedDatum } from "./datum-witness.ts";
import { transactionBodyBytes } from "./cbor-slices.ts";
import { bytesToHex } from "./hex.ts";
import { jpgValueSourceFromUtxo, jpgValuePaymentKey } from "./jpg-value-ask.ts";
import { marketOrderManifestKey } from "./market-order-manifest.ts";
import { planJpgValueOffer, type JpgValueOfferSettlement } from "./jpg-value-offer.ts";
import { assertPreparedForeignTerms } from "./foreign-settlement.ts";
import { approvedFeeAuthorizationKeys } from "./approved-release.ts";
import { legacyFeePolicy } from "./legacy-fee-authorization.ts";
import { contractRelease } from "./scripts.ts";
import { resolveVenueScript } from "./venue-spend.ts";
import { JPG_V2_HASH } from "./jpg-market.ts";
const id = (u: {
    transactionId: TransactionHash.TransactionHash;
    index: bigint;
}) => `${TransactionHash.toHex(u.transactionId)}#${u.index}`;
const assets = (v: Assets.Assets) => Assets.getUnits(v).filter(u => u !== "lovelace").sort().map(unit => ({ unit, quantity: Assets.getByUnit(v, unit).toString() }));
const valueKey = (v: Assets.Assets) => JSON.stringify([Assets.lovelaceOf(v).toString(), assets(v)]);
const payoutKey = (p: readonly Payout[]) => JSON.stringify(p.map(p => [p.address, p.lovelace, p.label ?? "", p.side ?? "", p.assets ?? []]));
const session = (w: BuildWallet) => JSON.stringify([w.changeAddress, w.addresses ?? [], w.feeQuote ?? null, w.operationServiceRequired, w.expectedServiceLovelace?.toString()]);
const ordinary = (u: UTxO.UTxO, w: BuildWallet) => !u.datumOption && !u.scriptRef && u.address.networkId === 1 && jpgValuePaymentKey(Address.toBech32(u.address)) !== null && [w.changeAddress, ...w.addresses ?? []].some(a => jpgValuePaymentKey(a) === jpgValuePaymentKey(Address.toBech32(u.address)));
export function isJpgValueOfferBuild(b: TxBuildSpec): boolean { return (b.action === "accept-offer" || b.action === "cancel-offer") && b.offer.marketProfile === "jpg-v2-swap" && b.offer.marketOrder?.profile === "jpg-v2-swap"; }
export type JpgValueOfferOperation = {
    source: UTxO.UTxO;
    witness?: AuthenticatedDatum;
    settlement: JpgValueOfferSettlement;
    selections: MarketPaymentSelection[];
    session: string;
    signers: string[];
    from: bigint;
    until: bigint;
};
export async function buildJpgValueOfferOperation(input: {
    client: ChainClient;
    wallet: BuildWallet;
    available: UTxO.UTxO[];
    network: NetworkId;
    intent: TxIntent;
    finish: typeof finishTransaction;
}): Promise<BuiltTx> {
    const { client, wallet, intent } = input, b = intent.build;
    if (input.network !== "mainnet" || !b || (b.action !== "accept-offer" && b.action !== "cancel-offer") || !isJpgValueOfferBuild(b))
        throw new Error("One exact existing JPG Value offer is required.");
    if (b.action === "accept-offer" && b.listing) return buildJpgPairedValueOperation(input);
    if (b.action === "accept-offer" && (b.listing || b.assetUnit) || b.action === "accept-offer" && b.selectedReceives?.length)
        throw new Error("JPG Value offer can use only ordinary wallet funding and explicit wildcard payments.");
    const offer = b.offer, profile = marketProfileById("jpg-v2-swap"), release = contractRelease("mainnet"), selections = structuredClone(b.action === "accept-offer" ? b.selectedPayments ?? [] : []);
    if (!profile || !marketProfileCan(profile.id, b.action === "accept-offer" ? "acceptOffer" : "cancelOffer") || offer.venue !== profile.venue || wallet.feeQuote || wallet.operationServiceRequired !== false || wallet.expectedServiceLovelace !== 0n)
        throw new Error("JPG existing offer must use its exact service-free deployment.");
    const ref = offer.utxo;
    if (!/^[a-f0-9]{64}$/.test(ref.txHash) || !Number.isSafeInteger(ref.index) || ref.index < 0 || ref.index > 65535)
        throw new Error("Invalid JPG offer source reference.");
    const rows = await client.getUtxosByOutRef([new TransactionInput.TransactionInput({ transactionId: TransactionHash.fromHex(ref.txHash), index: BigInt(ref.index) })]), source = rows[0];
    if (rows.length !== 1 || !source || id(source) !== `${ref.txHash}#${ref.index}` || Address.toBech32(source.address) !== offer.marketAddress)
        throw new Error("Original JPG offer source changed.");
    const witness = source.datumOption?._tag === "DatumHash" && client.datumByHash ? authenticateDatum((await client.datumByHash(DatumHash.toHex(source.datumOption))).cbor, DatumHash.toHex(source.datumOption)) : undefined;
    const settlement = planJpgValueOffer(jpgValueSourceFromUtxo(source, witness), b.action, wallet.changeAddress, await client.getProtocolParameters(), selections, wallet.addresses ?? []), order = settlement.order;
    if (!offer.marketOrder || marketOrderManifestKey(offer.marketOrder) !== marketOrderManifestKey(settlement.manifest) || offer.recoveryOnly || offer.amountAssets?.length || offer.amountLovelace !== order.price.toString() || offer.offeror !== order.manifest.refundAddress || offer.kind !== order.kind || offer.policyId !== order.policyId || (offer.assetName ?? "") !== (order.assetName ?? "") || offer.targetListing)
        throw new Error("JPG offer source, gross ADA escrow, focused target or complete review manifest changed.");
    const keys = [wallet.changeAddress, ...wallet.addresses ?? []].map(jpgValuePaymentKey), authority = release.feeAuthorizationKeyHash;
    if (keys.includes(authority ?? "") || b.action === "accept-offer" && (keys.includes(order.manifest.makerAuthority) || order.manifest.obligations.some(p => { const key = jpgValuePaymentKey(p.address); return key !== null && (keys.includes(key) && ((p.exact.assets?.length ?? 0) > 0 || (p.wildcards?.length ?? 0) > 0) || key === authority); })))
        throw new Error("JPG offer actor or recipient has a conflicting authority role.");
    if (settlement.outputs.some(p => p.address === release.serviceAddress))
        throw new Error("JPG offer cannot acquire an Aggro service output.");
    const forbidden = approvedFeeAuthorizationKeys("mainnet").map(legacyFeePolicy);
    if (settlement.requestedAssets.some(a => forbidden.some(policy => a.unit.startsWith(policy))))
        throw new Error("Fee authority receipts cannot fulfill a JPG offer.");
    assertPreparedForeignTerms(offer, settlement);
    if (payoutKey(intent.payouts) !== payoutKey(settlement.presentation))
        throw new Error("JPG offer complete receive/pay confirmation changed.");
    const script = await resolveVenueScript(client, source, new Map(), "mainnet");
    if (script._tag !== "PlutusV2" || ScriptHash.toHex(ScriptHash.fromScript(script)) !== JPG_V2_HASH)
        throw new Error("JPG exact offer program changed.");
    let builder = client.newTx().collectFrom({ inputs: [source], redeemer: new Data.Constr({ index: b.action === "accept-offer" ? 1n : 0n, fields: [] }) }).attachScript({ script }).addSigner({ keyHash: KeyHash.fromHex(settlement.requiredSigner) });
    for (const p of settlement.outputs)
        builder = builder.payToAddress({ address: Address.fromBech32(p.address), assets: p.assets, autoMinUtxo: false });
    const required = new Map(settlement.requestedAssets.map(a => [a.unit, BigInt(a.quantity)])), funded = new Map<string, bigint>(), fundingSigners: string[] = [], spends = wallet.operationWalletSpends ??= new Map();
    for (const u of input.available.filter(u => ordinary(u, wallet)).sort((a, b) => id(a).localeCompare(id(b)))) {
        if ([...required].every(([unit, q]) => (funded.get(unit) ?? 0n) >= q))
            break;
        const outgoing = [...required].filter(([unit, q]) => (funded.get(unit) ?? 0n) < q && Assets.getByUnit(u.assets, unit) > 0n).map(([unit]) => unit);
        if (!outgoing.length)
            continue;
        if (spends.has(id(u)))
            throw new Error("JPG target funding source is already selected.");
        builder = builder.collectFrom({ inputs: [u] });
        spends.set(id(u), new Set(outgoing));
        const owner = jpgValuePaymentKey(Address.toBech32(u.address))!;
        builder = builder.addSigner({ keyHash: KeyHash.fromHex(owner) });
        fundingSigners.push(owner);
        for (const unit of required.keys())
            funded.set(unit, (funded.get(unit) ?? 0n) + Assets.getByUnit(u.assets, unit));
    }
    if ([...required].some(([unit, q]) => (funded.get(unit) ?? 0n) < q))
        throw new Error("Connected wallet lacks the complete JPG requested native quantities.");
    if (!client.getCurrentTime)
        throw new Error("Authoritative chain clock required for existing JPG offer.");
    const now = await client.getCurrentTime(), from = now / 1000n * 1000n, until = (now + 300000n) / 1000n * 1000n;
    wallet.operationForeign = true;
    wallet.operationDatums = witness ? [witness] : [];
    wallet.operationOutputCount = settlement.outputs.length;
    wallet.operationValidity = { from, until };
    const operation: JpgValueOfferOperation = { source, witness, settlement, selections, session: session(wallet), signers: [...new Set([settlement.requiredSigner, ...fundingSigners])], from, until }, review = JSON.stringify(intent), built = await input.finish(client, builder, wallet, input.available.filter(u => ordinary(u, wallet)));
    if (review !== JSON.stringify(intent) || built.hash !== bytesToHex(blake2b(transactionBodyBytes(built.cbor), { dkLen: 32 })))
        throw new Error("JPG final original body or receive/pay review changed.");
    await assertFinalJpgValueOffer(client, decodeDatumTransaction(built.cbor), wallet, operation);
    return built;
}
export async function assertFinalJpgValueOffer(client: ChainClient, tx: Transaction.Transaction, wallet: BuildWallet, op: JpgValueOfferOperation): Promise<void> {
    if (session(wallet) !== op.session || wallet.feeQuote || wallet.operationLegacy || wallet.operationLegacySettlement || tx.body.mint || tx.witnessSet.nativeScripts?.length || tx.body.referenceInputs?.length || tx.body.validityIntervalStart === undefined || tx.body.ttl === undefined || Time.slotToUnixTime(tx.body.validityIntervalStart, mainnet.slotConfig) !== op.from || Time.slotToUnixTime(tx.body.ttl, mainnet.slotConfig) !== op.until)
        throw new Error("JPG offer final wallet, service, mint, references or validity changed.");
    const signers = tx.body.requiredSigners?.map(k => KeyHash.toHex(k)) ?? [];
    if (signers.length !== op.signers.length || signers.some(k => !op.signers.includes(k)))
        throw new Error("JPG offer required signer roles changed.");
    const refs = [...new Map([...tx.body.inputs, ...tx.body.collateralInputs ?? []].map(r => [id(r), r])).values()], live = await client.getUtxosByOutRef(refs);
    if (live.length !== refs.length || new Set(live.map(id)).size !== refs.length || live.some(u => !refs.some(r => id(r) === id(u))) || new Set(tx.body.inputs.map(id)).size !== tx.body.inputs.length)
        throw new Error("JPG offer live input resolution changed.");
    const source = live.find(u => id(u) === id(op.source)), old = op.settlement.order.source;
    if (!source || !tx.body.inputs.some(r => id(r) === id(source)) || tx.body.collateralInputs?.some(r => id(r) === id(source)) || source.scriptRef || valueKey(source.assets) !== valueKey(op.source.assets) || Address.toBech32(source.address) !== old.sourceAddress)
        throw new Error("Original JPG offer full source changed.");
    const witness = source.datumOption?._tag === "DatumHash" && client.datumByHash ? authenticateDatum((await client.datumByHash(DatumHash.toHex(source.datumOption))).cbor, DatumHash.toHex(source.datumOption)) : undefined, fresh = jpgValueSourceFromUtxo(source, witness);
    if (fresh.datumType !== old.datumType || fresh.datumCbor !== old.datumCbor || fresh.datumHash !== old.datumHash)
        throw new Error("Original JPG offer datum changed.");
    const expected = planJpgValueOffer(fresh, op.settlement.action, wallet.changeAddress, await client.getProtocolParameters(), op.selections, wallet.addresses ?? []);
    for (const [index, p] of expected.outputs.entries()) {
        const actual = tx.body.outputs[index];
        if (!actual || Address.toBech32(actual.address) !== p.address || valueKey(actual.assets) !== valueKey(p.assets) || actual.scriptRef || actual.datumOption)
            throw new Error("JPG offer ordered raw targets, residual payout or minimum changed.");
    }
    if (tx.body.outputs.slice(expected.outputs.length).some(p => Address.toBech32(p.address) !== wallet.changeAddress || p.datumOption || p.scriptRef))
        throw new Error("JPG offer unused funding must return to ordinary active-wallet change.");
    for (const r of [...tx.body.inputs, ...tx.body.collateralInputs ?? []]) {
        const u = live.find(u => id(u) === id(r));
        if (!u || id(u) !== id(source) && !ordinary(u, wallet))
            throw new Error("JPG offer funding/collateral is not ordinary connected-wallet Value.");
    }
    const redeemers = transactionRedeemers(tx), r = redeemers[0], d = r?.data;
    if (redeemers.length !== 1 || !r || r.tag !== "spend" || r.index !== BigInt(tx.body.inputs.findIndex(r => id(r) === id(source))) || !(d instanceof Data.Constr) || d.index !== (op.settlement.action === "accept-offer" ? 1n : 0n) || d.fields.length !== 0 || tx.witnessSet.plutusV1Scripts?.length || tx.witnessSet.plutusV3Scripts?.length || tx.witnessSet.plutusV2Scripts?.length !== 1 || ScriptHash.toHex(ScriptHash.fromScript(tx.witnessSet.plutusV2Scripts[0]!)) !== JPG_V2_HASH)
        throw new Error("JPG offer exact program or redeemer changed.");
    const datums = datumWitnessPreimages(serializeDatumTransaction(tx));
    if (old.datumType === "hash" ? datums.length !== 1 || datums[0] !== old.datumCbor : datums.length !== 0)
        throw new Error("JPG offer original datum witness changed.");
    const balance = new Map<string, bigint>(), add = (v: Assets.Assets, s: bigint) => { for (const u of Assets.getUnits(v))
        balance.set(u, (balance.get(u) ?? 0n) + s * Assets.getByUnit(v, u)); };
    for (const r of tx.body.inputs)
        add(live.find(u => id(u) === id(r))!.assets, 1n);
    for (const p of tx.body.outputs)
        add(p.assets, -1n);
    balance.set("lovelace", (balance.get("lovelace") ?? 0n) - tx.body.fee);
    if ([...balance.values()].some(q => q !== 0n))
        throw new Error("JPG offer complete ADA/native Value is not conserved.");
}
