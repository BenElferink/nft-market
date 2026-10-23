import { Address, Assets, Data, DatumHash, KeyHash, ScriptHash, Time, TransactionHash, TransactionInput, mainnet, type Transaction, type UTxO } from "@evolution-sdk/evolution";
import { blake2b } from "@noble/hashes/blake2.js";
import { transactionValidityDeadline } from "./transaction-validity.ts";
import { marketProfileByHash, marketProfileCan, type Listing, type Offer, type Payout, type MarketPaymentSelection, type TxBuildSpec, type TxIntent } from "@aggro/types";
import type { BuildWallet, BuiltTx, finishTransaction } from "./build-tx.ts";
import type { ChainClient } from "./evolution.ts";
import type { NetworkId } from "./network.ts";
import { approvedFeeAuthorizationKeys } from "./approved-release.ts";
import { authenticateDatum, datumWitnessPreimages, decodeDatumTransaction, serializeDatumTransaction, transactionRedeemers, type AuthenticatedDatum } from "./datum-witness.ts";
import { transactionBodyBytes } from "./cbor-slices.ts";
import { assertPreparedForeignTerms, type ForeignOutput } from "./foreign-settlement.ts";
import { feeQuoteServiceFee } from "./fees.ts";
import { bytesToHex } from "./hex.ts";
import { jpgValuePaymentKey, jpgValueSourceFromUtxo } from "./jpg-value-ask.ts";
import { LEGACY_JPG_VALUE_HASH, planLegacyJpgValue, type LegacyJpgValueSettlement } from "./legacy-jpg-value.ts";
import { marketOrderManifestKey } from "./market-order-manifest.ts";
import { assertLegacyFeeReceipt, legacyFeePolicy } from "./legacy-fee-authorization.ts";
import { serviceTag } from "./plutus-data.ts";
import { contractRelease } from "./scripts.ts";
import { resolveVenueScript } from "./venue-spend.ts";
const id = (r: {
    transactionId: TransactionHash.TransactionHash;
    index: bigint;
}) => `${TransactionHash.toHex(r.transactionId)}#${r.index}`;
const rows = (v: Assets.Assets) => Assets.getUnits(v).filter(u => u !== "lovelace").sort().map(unit => ({ unit, quantity: Assets.getByUnit(v, unit).toString() }));
const valueKey = (v: Assets.Assets) => JSON.stringify([Assets.lovelaceOf(v).toString(), rows(v)]);
const assetKey = (v: readonly {
    unit: string;
    quantity: string;
}[] | undefined) => JSON.stringify([...(v ?? [])].sort((a, b) => a.unit.localeCompare(b.unit)));
const payoutKey = (v: readonly Payout[]) => JSON.stringify(v.map(p => ({ address: p.address, lovelace: p.lovelace, assets: assetKey(p.assets), label: p.label ?? "", side: p.side ?? "" })));
const sessionKey = (w: BuildWallet) => JSON.stringify({ change: w.changeAddress, addresses: w.addresses ?? [], quote: w.feeQuote, serviceAddress: w.expectedServiceAddress, service: w.expectedServiceLovelace?.toString(), required: w.operationServiceRequired });
const ordinary = (u: UTxO.UTxO, w: BuildWallet) => !u.datumOption && !u.scriptRef && [w.changeAddress, ...w.addresses ?? []].some(a => jpgValuePaymentKey(a) !== null && jpgValuePaymentKey(a) === jpgValuePaymentKey(Address.toBech32(u.address)));
type Operand = {
    action: LegacyJpgValueSettlement["action"];
    listing?: Listing;
    offer?: Offer;
    selections: MarketPaymentSelection[];
    receives?: Array<{
        unit: string;
        quantity: string;
    }>;
};
function operand(spec: TxBuildSpec): Operand | null {
    if ((spec.action === "buy" || spec.action === "unlist") && spec.listings.some(l => l.marketProfile === "jpg-legacy-offers" && l.marketOrder)) {
        if (spec.listings.length !== 1)
            throw new Error("Original a55f Value needs a separate transaction per source.");
        return { action: spec.action, listing: spec.listings[0]!, selections: spec.action === "buy" ? structuredClone(spec.selectedPayments ?? []) : [], receives: spec.action === "buy" ? spec.selectedReceives : undefined };
    }
    if ((spec.action === "accept-offer" || spec.action === "cancel-offer") && spec.offer.marketProfile === "jpg-legacy-offers" && spec.offer.marketOrder) {
        if (spec.action === "accept-offer" && spec.listing)
            throw new Error("Original a55f cannot co-spend another datum source.");
        return { action: spec.action, offer: spec.offer, selections: spec.action === "accept-offer" ? structuredClone(spec.selectedPayments ?? []) : [], receives: spec.action === "accept-offer" ? spec.selectedReceives : undefined };
    }
    return null;
}
export function isLegacyJpgValueBuild(spec: TxBuildSpec): boolean { return operand(spec) !== null; }
export type LegacyJpgValueOperation = {
    source: UTxO.UTxO;
    witness: AuthenticatedDatum;
    settlement: LegacyJpgValueSettlement;
    selections: MarketPaymentSelection[];
    outputs: ForeignOutput[];
    serviceAddress: string;
    service: bigint;
    session: string;
    validity: {
        from: bigint;
        until: bigint;
    };
};
export async function buildLegacyJpgValueOperation(input: {
    client: ChainClient;
    wallet: BuildWallet;
    available: UTxO.UTxO[];
    network: NetworkId;
    intent: TxIntent;
    finish: typeof finishTransaction;
}): Promise<BuiltTx> {
    const { client, wallet } = input, spec = input.intent.build, op = spec && operand(spec), order = op?.listing ?? op?.offer, intentKey = JSON.stringify(input.intent);
    if (input.network !== "mainnet" || !op || !order || !order.marketOrder)
        throw new Error("Original a55f Value requires one exact mainnet source.");
    const ref = order.utxo, profile = marketProfileByHash(LEGACY_JPG_VALUE_HASH, "PlutusV1", "mainnet"), release = contractRelease("mainnet"), buy = op.action === "buy", authorization = wallet.feeQuote?.feeAuthorizationKeyHash;
    if (!profile || profile.id !== order.marketProfile || profile.venue !== order.venue || !marketProfileCan(profile.id, op.action === "accept-offer" ? "acceptOffer" : op.action === "cancel-offer" ? "cancelOffer" : op.action) || !/^[a-f0-9]{64}$/.test(ref.txHash) || !Number.isSafeInteger(ref.index) || ref.index < 0 || ref.index > 65535)
        throw new Error("Original a55f profile, action or source differs.");
    if (buy ? release.serviceFeeVersion !== "holder-v1" || !wallet.feeQuote || authorization !== release.feeAuthorizationKeyHash || wallet.operationServiceRequired !== true || wallet.expectedServiceAddress !== release.serviceAddress || wallet.expectedServiceLovelace !== feeQuoteServiceFee(wallet.feeQuote, { assetCount: 1, network: "mainnet", releaseId: release.id, changeAddress: wallet.changeAddress, action: "buy" }) : wallet.feeQuote !== undefined || wallet.operationServiceRequired !== false || wallet.expectedServiceLovelace !== 0n)
        throw new Error("Original a55f buy/offer/exit fee policy changed.");
    const live = await client.getUtxosByOutRef([new TransactionInput.TransactionInput({ transactionId: TransactionHash.fromHex(ref.txHash), index: BigInt(ref.index) })]), source = live[0];
    if (live.length !== 1 || !source || id(source) !== `${ref.txHash}#${ref.index}` || Address.toBech32(source.address) !== order.marketAddress || source.datumOption?._tag !== "DatumHash" || !client.datumByHash)
        throw new Error("Original a55f source or hash datum changed.");
    const witness = authenticateDatum((await client.datumByHash(DatumHash.toHex(source.datumOption))).cbor, DatumHash.toHex(source.datumOption)), settlement = planLegacyJpgValue(jpgValueSourceFromUtxo(source, witness), op.action, wallet.changeAddress, await client.getProtocolParameters(), op.selections, buy ? authorization : undefined), manifest = settlement.manifest;
    if (marketOrderManifestKey(order.marketOrder) !== marketOrderManifestKey(manifest) || order.recoveryOnly)
        throw new Error("Original a55f complete receive/payment manifest changed.");
    if (op.listing) {
        const l = op.listing, focused = manifest.offered.find(a => a.unit === l.asset.unit);
        if (l.nativePrice || l.marketOwnerKey !== manifest.makerAuthority || l.seller !== manifest.refundAddress || !focused || l.asset.policyId + l.asset.assetName !== focused.unit || l.asset.quantity !== focused.quantity || l.collectionPolicyId !== focused.unit.slice(0, 56) || assetKey(l.priceAssets) !== assetKey(settlement.priceAssets))
            throw new Error("Original a55f focused source or price changed.");
    }
    else {
        const o = op.offer!;
        if (o.kind !== settlement.order.kind || o.policyId !== settlement.order.policyId || (o.assetName ?? "") !== settlement.order.assetName || o.offeror !== manifest.refundAddress || BigInt(o.amountLovelace) !== settlement.order.price || o.amountAssets?.length)
            throw new Error("Original a55f offer escrow or target changed.");
    }
    if (op.receives?.length && assetKey(op.receives) !== assetKey(manifest.offered))
        throw new Error("Original a55f receives the complete source basket.");
    const forbidden = approvedFeeAuthorizationKeys("mainnet").map(legacyFeePolicy);
    if (forbidden.some(p => buy && manifest.offered.some(a => a.unit.startsWith(p)) || settlement.requestedAssets.some(a => a.unit.startsWith(p))))
        throw new Error("Fee authorization receipts cannot be original a55f trade assets.");
    const cancel = op.action === "unlist" || op.action === "cancel-offer";
    if (!cancel && manifest.obligations.some(p => [wallet.changeAddress, ...wallet.addresses ?? []].some(a => jpgValuePaymentKey(a) !== null && jpgValuePaymentKey(a) === jpgValuePaymentKey(p.address)) || jpgValuePaymentKey(p.address) === release.feeAuthorizationKeyHash))
        throw new Error("Original a55f payout aliases wallet or private authority.");
    assertPreparedForeignTerms(order, settlement);
    const service = buy ? wallet.expectedServiceLovelace! : 0n, serviceAddress = release.serviceAddress, outputs = [...settlement.outputs, ...(settlement.nftOutput ? [settlement.nftOutput] : [])];
    if (outputs.some(p => p.address === serviceAddress) || [wallet.changeAddress, ...wallet.addresses ?? []].includes(serviceAddress))
        throw new Error("Original a55f service address aliases wallet/payout.");
    if (service > 0n)
        outputs.push({ address: serviceAddress, assets: Assets.fromLovelace(service), datum: serviceTag(), label: "Aggro service fee" });
    if (payoutKey(input.intent.payouts) !== payoutKey([...settlement.presentation, ...(service > 0n ? [{ address: serviceAddress, lovelace: service.toString(), label: "Aggro service fee", side: "debit" as const }] : [])]))
        throw new Error("Original a55f confirmation changed.");
    const script = await resolveVenueScript(client, source, new Map(), "mainnet");
    if (script._tag !== "PlutusV1" || ScriptHash.toHex(ScriptHash.fromScript(script)) !== LEGACY_JPG_VALUE_HASH)
        throw new Error("Original a55f deployed V1 program changed.");
    if (!client.getCurrentTime)
        throw new Error("Original a55f needs authoritative chain time.");
    const now = await client.getCurrentTime(), expiry = transactionValidityDeadline(now, wallet.feeQuote, input.network), from = now / 1000n * 1000n, until = expiry / 1000n * 1000n;
    if (until <= now)
        throw new Error("Original a55f quote expired.");
    const redeemer = new Data.Constr({ index: cancel ? 0n : 1n, fields: [] });
    let builder = client.newTx().collectFrom({ inputs: [source], redeemer }).attachScript({ script }).addSigner({ keyHash: KeyHash.fromHex(settlement.requiredSigner) });
    if (settlement.receipt)
        builder = builder.attachScript({ script: settlement.receipt.script }).mintAssets({ assets: Assets.fromHexStrings(settlement.receipt.policy, settlement.receipt.unit.slice(56), 1n, 0n) });
    for (const out of outputs)
        builder = builder.payToAddress({ address: Address.fromBech32(out.address), assets: out.assets, datum: out.datum ? Data.toDatumHash(out.datum) : undefined, autoMinUtxo: false });
    const required = new Map(settlement.requestedAssets.map(a => [a.unit, BigInt(a.quantity)])), funded = new Map<string, bigint>(), spends = wallet.operationWalletSpends ??= new Map<string, Set<string>>();
    for (const u of input.available.filter(u => ordinary(u, wallet)).sort((a, b) => id(a).localeCompare(id(b)))) {
        if ([...required].every(([unit, q]) => (funded.get(unit) ?? 0n) >= q))
            break;
        const units = [...required].filter(([unit, q]) => (funded.get(unit) ?? 0n) < q && Assets.getByUnit(u.assets, unit) > 0n).map(([unit]) => unit);
        if (!units.length)
            continue;
        if (spends.has(id(u)))
            throw new Error("Original a55f funding is already selected.");
        builder = builder.collectFrom({ inputs: [u] });
        spends.set(id(u), new Set(units));
        for (const unit of required.keys())
            funded.set(unit, (funded.get(unit) ?? 0n) + Assets.getByUnit(u.assets, unit));
    }
    if ([...required].some(([unit, q]) => (funded.get(unit) ?? 0n) < q))
        throw new Error("Connected wallet lacks original a55f native consideration/targets.");
    wallet.operationForeign = true;
    wallet.operationDatums = [witness];
    wallet.operationOutputCount = outputs.length;
    wallet.operationValidity = { from, until };
    wallet.operationLegacySettlement = { kind: buy ? "buy" : "fill", source, datumHash: witness.hash, signer: settlement.requiredSigner, redeemer, ...(settlement.receipt ? { receipt: settlement.receipt } : {}) };
    const operation: LegacyJpgValueOperation = { source, witness, settlement, selections: op.selections, outputs, serviceAddress, service, session: sessionKey(wallet), validity: { from, until } }, built = await input.finish(client, builder, wallet, input.available.filter(u => ordinary(u, wallet)));
    if (JSON.stringify(input.intent) !== intentKey || bytesToHex(blake2b(transactionBodyBytes(built.cbor), { dkLen: 32 })) !== built.hash)
        throw new Error("Original a55f intent or original final body hash changed.");
    await assertFinalLegacyJpgValueOperation(client, decodeDatumTransaction(built.cbor), wallet, operation);
    return built;
}
export async function assertFinalLegacyJpgValueOperation(client: ChainClient, tx: Transaction.Transaction, wallet: BuildWallet, operation: LegacyJpgValueOperation): Promise<void> {
    const { settlement } = operation, sourceId = id(operation.source), buy = settlement.action === "buy", cancel = settlement.action === "unlist" || settlement.action === "cancel-offer";
    if (sessionKey(wallet) !== operation.session || wallet.operationLegacy || tx.body.referenceInputs?.length || tx.body.requiredSigners?.length !== 1 || KeyHash.toHex(tx.body.requiredSigners[0]!) !== settlement.requiredSigner || tx.body.validityIntervalStart == null || tx.body.ttl == null || Time.slotToUnixTime(tx.body.validityIntervalStart, mainnet.slotConfig) !== operation.validity.from || Time.slotToUnixTime(tx.body.ttl, mainnet.slotConfig) !== operation.validity.until)
        throw new Error("Original a55f final session, singleton signer or V1 context changed.");
    const refs = [...new Map([...tx.body.inputs, ...tx.body.collateralInputs ?? []].map(r => [id(r), r])).values()], live = await client.getUtxosByOutRef(refs);
    if (live.length !== refs.length || new Set(live.map(id)).size !== refs.length || live.some(u => !refs.some(r => id(r) === id(u))) || new Set(tx.body.inputs.map(id)).size !== tx.body.inputs.length)
        throw new Error("Original a55f live input set changed.");
    const source = live.find(u => id(u) === sourceId), original = settlement.order.source;
    if (!source || !tx.body.inputs.some(r => id(r) === sourceId) || tx.body.collateralInputs?.some(r => id(r) === sourceId) || source.datumOption?._tag !== "DatumHash" || DatumHash.toHex(source.datumOption) !== original.datumHash || Address.toBech32(source.address) !== original.sourceAddress || valueKey(source.assets) !== valueKey(operation.source.assets) || source.scriptRef || live.some(u => id(u) !== sourceId && !ordinary(u, wallet)) || !client.datumByHash || authenticateDatum((await client.datumByHash(original.datumHash!)).cbor, original.datumHash!).cbor !== original.datumCbor)
        throw new Error("Original a55f original source Value/datum or funding changed.");
    const expected = planLegacyJpgValue(jpgValueSourceFromUtxo(source, operation.witness), settlement.action, wallet.changeAddress, await client.getProtocolParameters(), operation.selections, buy ? wallet.feeQuote?.feeAuthorizationKeyHash : undefined), expectedOutputs = [...expected.outputs, ...(expected.nftOutput ? [expected.nftOutput] : []), ...(operation.service > 0n ? [{ address: operation.serviceAddress, assets: Assets.fromLovelace(operation.service), datum: serviceTag(), label: "Aggro service fee" }] : [])];
    for (const [index, out] of expectedOutputs.entries()) {
        const actual = tx.body.outputs[index];
        if (!actual || Address.toBech32(actual.address) !== out.address || valueKey(actual.assets) !== valueKey(out.assets) || actual.scriptRef || (out.datum ? actual.datumOption?._tag !== "DatumHash" || DatumHash.toHex(actual.datumOption) !== DatumHash.toHex(Data.toDatumHash(out.datum)) : actual.datumOption !== undefined))
            throw new Error("Original a55f final payout, complete delivery, refund or minimum changed.");
    }
    if (tx.body.outputs.slice(expectedOutputs.length).some(o => Address.toBech32(o.address) !== wallet.changeAddress || o.datumOption || o.scriptRef) || tx.body.collateralReturn?.datumOption || tx.body.collateralReturn?.scriptRef)
        throw new Error("Original a55f unused funding must remain ordinary active-wallet change.");
    const redeemers = transactionRedeemers(tx), r = redeemers[0], d = r?.data;
    if (redeemers.length !== 1 || !r || r.tag !== "spend" || r.index !== BigInt(tx.body.inputs.findIndex(r => id(r) === sourceId)) || !(d instanceof Data.Constr) || d.index !== (cancel ? 0n : 1n) || d.fields.length || tx.witnessSet.plutusV1Scripts?.length !== 1 || ScriptHash.toHex(ScriptHash.fromScript(tx.witnessSet.plutusV1Scripts[0]!)) !== LEGACY_JPG_VALUE_HASH || tx.witnessSet.plutusV2Scripts?.length || tx.witnessSet.plutusV3Scripts?.length)
        throw new Error("Original a55f canonical original program/redeemer changed.");
    const datums = datumWitnessPreimages(serializeDatumTransaction(tx));
    if (datums.length !== 1 || datums[0] !== original.datumCbor)
        throw new Error("Original a55f original datum witness changed.");
    if (expected.receipt)
        assertLegacyFeeReceipt(tx, expected.receipt, tx.body.outputs[expected.outputs.length]!);
    else if (tx.body.mint || tx.witnessSet.nativeScripts?.length || operation.service !== 0n || wallet.feeQuote)
        throw new Error("Service-free a55f cannot mint or charge service.");
    const balance = new Map<string, bigint>(), add = (v: Assets.Assets, sign: bigint) => { for (const unit of Assets.getUnits(v))
        balance.set(unit, (balance.get(unit) ?? 0n) + sign * Assets.getByUnit(v, unit)); };
    for (const ref of tx.body.inputs)
        add(live.find(u => id(u) === id(ref))!.assets, 1n);
    if (expected.receipt)
        balance.set(expected.receipt.unit, (balance.get(expected.receipt.unit) ?? 0n) + 1n);
    for (const out of tx.body.outputs)
        add(out.assets, -1n);
    balance.set("lovelace", (balance.get("lovelace") ?? 0n) - tx.body.fee);
    if ([...balance.values()].some(q => q !== 0n))
        throw new Error("Original a55f final body does not conserve complete raw Value.");
}
