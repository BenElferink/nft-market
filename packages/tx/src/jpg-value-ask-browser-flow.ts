import { Address, Assets, Data, DatumHash, InlineDatum, KeyHash, ScriptHash, Time, TransactionHash, TransactionInput, mainnet, type Transaction, type UTxO } from "@evolution-sdk/evolution";
import { blake2b } from "@noble/hashes/blake2.js";
import { transactionValidityDeadline } from "./transaction-validity.ts";
import { marketProfileByHash, marketProfileCan, type Payout, type TxBuildSpec, type TxIntent } from "@aggro/types";
import type { BuildWallet, BuiltTx, finishTransaction } from "./build-tx.ts";
import type { ChainClient } from "./evolution.ts";
import type { NetworkId } from "./network.ts";
import { approvedFeeAuthorizationKeys } from "./approved-release.ts";
import { authenticateDatum, datumWitnessPreimages, decodeDatumTransaction, serializeDatumTransaction, transactionRedeemers, type AuthenticatedDatum } from "./datum-witness.ts";
import { transactionBodyBytes } from "./cbor-slices.ts";
import { assertPreparedForeignTerms, type ForeignOutput } from "./foreign-settlement.ts";
import { feeQuoteServiceFee } from "./fees.ts";
import { bytesToHex } from "./hex.ts";
import { JPG_V2_HASH } from "./jpg-market.ts";
import { jpgValueAskPresentation, jpgValuePaymentKey, jpgValueSourceFromUtxo, planJpgValueAsk, type JpgValueSettlement } from "./jpg-value-ask.ts";
import { legacyFeePolicy } from "./legacy-fee-authorization.ts";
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
const nativePriceKey = (v: {
    policyId: string;
    assetName: string;
    quantity: string;
    anyToken?: boolean;
} | undefined) => JSON.stringify(v ? [v.policyId, v.assetName, v.quantity, v.anyToken ?? false] : null);
const payoutKey = (v: readonly Payout[]) => JSON.stringify(v.map(p => ({ address: p.address, lovelace: p.lovelace, assets: assetKey(p.assets), label: p.label ?? "", side: p.side ?? "" })));
const sessionKey = (wallet: BuildWallet) => JSON.stringify({ changeAddress: wallet.changeAddress, addresses: wallet.addresses ?? [], quote: wallet.feeQuote, serviceAddress: wallet.expectedServiceAddress, service: wallet.expectedServiceLovelace?.toString(), required: wallet.operationServiceRequired });
function ordinary(u: UTxO.UTxO, wallet: BuildWallet): boolean { const key = jpgValuePaymentKey(Address.toBech32(u.address)); return key !== null && [wallet.changeAddress, ...wallet.addresses ?? []].some(a => jpgValuePaymentKey(a) === key) && !u.datumOption && !u.scriptRef; }
export function isJpgValueAskBuild(spec: TxBuildSpec): boolean { return spec.action === "buy" && spec.listings.some(l => l.marketProfile === "jpg-v2-swap" && (l.nativePrice !== undefined || (l.priceAssets?.length ?? 0) > 0)); }
export type JpgValueAskOperation = {
    source: UTxO.UTxO;
    settlement: JpgValueSettlement;
    witness?: AuthenticatedDatum;
    outputs: ForeignOutput[];
    serviceAddress: string;
    service: bigint;
    session: string;
    validity: {
        from: bigint;
        until: bigint;
    };
};
export async function buildJpgValueAskOperation(input: {
    client: ChainClient;
    wallet: BuildWallet;
    available: UTxO.UTxO[];
    network: NetworkId;
    intent: TxIntent;
    finish: typeof finishTransaction;
}): Promise<BuiltTx> {
    const { client, wallet } = input, spec = input.intent.build;
    if (input.network !== "mainnet" || !spec || !isJpgValueAskBuild(spec) || spec.action !== "buy" || spec.listings.length !== 1)
        throw new Error("JPG native ask requires one exact mainnet source.");
    const listing = spec.listings[0]!, ref = listing.utxo;
    if (!/^[a-f0-9]{64}$/.test(ref.txHash) || !Number.isSafeInteger(ref.index) || ref.index < 0 || ref.index > 65535)
        throw new Error("Invalid JPG source reference.");
    const profile = marketProfileByHash(JPG_V2_HASH, "PlutusV2", "mainnet"), release = contractRelease("mainnet"), authorization = wallet.feeQuote?.feeAuthorizationKeyHash;
    if (!profile || profile.id !== listing.marketProfile || profile.venue !== listing.venue || !marketProfileCan(profile.id, "buy") || release.serviceFeeVersion !== "holder-v1" || !authorization || authorization !== release.feeAuthorizationKeyHash || wallet.operationServiceRequired !== true || wallet.expectedServiceAddress !== release.serviceAddress || !wallet.feeQuote || wallet.expectedServiceLovelace !== feeQuoteServiceFee(wallet.feeQuote, { assetCount: 1, network: "mainnet", releaseId: release.id, changeAddress: wallet.changeAddress, action: "buy" }))
        throw new Error("JPG native ask requires its exact profile and authoritative private fee quote.");
    const sourceRows = await client.getUtxosByOutRef([new TransactionInput.TransactionInput({ transactionId: TransactionHash.fromHex(ref.txHash), index: BigInt(ref.index) })]), source = sourceRows[0];
    if (sourceRows.length !== 1 || !source || id(source) !== `${ref.txHash}#${ref.index}` || Address.toBech32(source.address) !== listing.marketAddress)
        throw new Error("JPG native source changed or is no longer live.");
    const witness = source.datumOption?._tag === "DatumHash" && client.datumByHash ? authenticateDatum((await client.datumByHash(DatumHash.toHex(source.datumOption))).cbor, DatumHash.toHex(source.datumOption)) : undefined;
    const settlement = planJpgValueAsk(jpgValueSourceFromUtxo(source, witness), wallet.changeAddress, await client.getProtocolParameters()), ask = settlement.ask;
    if (listing.recoveryOnly || listing.marketOwnerKey !== ask.owner || listing.seller !== ask.refundAddress || listing.asset.unit !== ask.unit || listing.asset.policyId + listing.asset.assetName !== ask.unit || listing.asset.quantity !== "1" || listing.collectionPolicyId !== ask.unit.slice(0, 56) || assetKey(listing.priceAssets) !== assetKey(ask.priceAssets) || nativePriceKey(listing.nativePrice) !== nativePriceKey(ask.nativePrice))
        throw new Error("JPG native ask consideration, owner or NFT changed after review.");
    const forbidden = approvedFeeAuthorizationKeys("mainnet").map(legacyFeePolicy);
    if (forbidden.some(policy => ask.unit.startsWith(policy) || ask.priceAssets.some(a => a.unit.startsWith(policy))))
        throw new Error("JPG trade assets cannot be fee authorization receipts.");
    if (ask.payouts.some(p => [wallet.changeAddress, ...wallet.addresses ?? []].some(a => jpgValuePaymentKey(a) !== null && jpgValuePaymentKey(a) === jpgValuePaymentKey(p.address)) || jpgValuePaymentKey(p.address) === authorization) || jpgValuePaymentKey(wallet.changeAddress) === authorization)
        throw new Error("JPG native ask payout aliases the connected wallet or private authority.");
    assertPreparedForeignTerms(listing, settlement);
    const service = wallet.expectedServiceLovelace!, serviceAddress = release.serviceAddress, outputs = [...settlement.outputs, settlement.nftOutput!];
    if (outputs.some(p => p.address === serviceAddress) || [wallet.changeAddress, ...wallet.addresses ?? []].includes(serviceAddress))
        throw new Error("JPG service address aliases a protocol recipient or wallet.");
    if (service > 0n)
        outputs.push({ address: serviceAddress, assets: Assets.fromLovelace(service), datum: serviceTag(), label: "Aggro service fee" });
    const serviceRows = input.intent.payouts.filter(p => p.label === "Aggro service fee");
    if (payoutKey(input.intent.payouts.filter(p => p.label !== "Aggro service fee")) !== payoutKey(jpgValueAskPresentation(settlement)) || payoutKey(serviceRows) !== payoutKey(service > 0n ? [{ address: serviceAddress, lovelace: service.toString(), label: "Aggro service fee", side: "debit" }] : []))
        throw new Error("JPG native confirmation differs from its complete source-bound Value.");
    const script = await resolveVenueScript(client, source, new Map(), "mainnet");
    if (script._tag !== "PlutusV2" || ScriptHash.toHex(ScriptHash.fromScript(script)) !== JPG_V2_HASH)
        throw new Error("JPG native program changed.");
    if (!client.getCurrentTime)
        throw new Error("JPG native buy requires the authoritative chain clock.");
    const now = await client.getCurrentTime(), expiry = transactionValidityDeadline(now, wallet.feeQuote, input.network), from = now / 1000n * 1000n, until = expiry / 1000n * 1000n;
    if (until <= now)
        throw new Error("JPG native fee quote expired.");
    let builder = client.newTx().collectFrom({ inputs: [source], redeemer: new Data.Constr({ index: 1n, fields: [] }) }).attachScript({ script }).addSigner({ keyHash: KeyHash.fromHex(settlement.requiredSigner) });
    for (const output of outputs)
        builder = builder.payToAddress({ address: Address.fromBech32(output.address), assets: output.assets, datum: output.datum ? new InlineDatum.InlineDatum({ data: output.datum }) : undefined, autoMinUtxo: false });
    const required = new Map(ask.priceAssets.map(a => [a.unit, BigInt(a.quantity)])), funded = new Map<string, bigint>(), spends = wallet.operationWalletSpends ??= new Map<string, Set<string>>();
    for (const u of input.available.filter(u => ordinary(u, wallet)).sort((a, b) => id(a).localeCompare(id(b)))) {
        if ([...required].every(([unit, q]) => (funded.get(unit) ?? 0n) >= q))
            break;
        const outgoing = [...required].filter(([unit, q]) => (funded.get(unit) ?? 0n) < q && Assets.getByUnit(u.assets, unit) > 0n).map(([unit]) => unit);
        if (!outgoing.length)
            continue;
        if (spends.has(id(u)))
            throw new Error("JPG native funding source was already selected.");
        builder = builder.collectFrom({ inputs: [u] });
        spends.set(id(u), new Set(outgoing));
        for (const unit of required.keys())
            funded.set(unit, (funded.get(unit) ?? 0n) + Assets.getByUnit(u.assets, unit));
    }
    if ([...required].some(([unit, q]) => (funded.get(unit) ?? 0n) < q))
        throw new Error("Connected wallet lacks the exact JPG native consideration.");
    wallet.operationForeign = true;
    wallet.operationDatums = witness ? [witness] : [];
    wallet.operationOutputCount = outputs.length;
    wallet.operationValidity = { from, until };
    const operation: JpgValueAskOperation = { source, settlement, witness, outputs, serviceAddress, service, session: sessionKey(wallet), validity: { from, until } }, built = await input.finish(client, builder, wallet, input.available.filter(u => ordinary(u, wallet)));
    if (bytesToHex(blake2b(transactionBodyBytes(built.cbor), { dkLen: 32 })) !== built.hash)
        throw new Error("JPG final original body hash changed.");
    await assertFinalJpgValueAskOperation(client, decodeDatumTransaction(built.cbor), wallet, operation);
    return built;
}
export async function assertFinalJpgValueAskOperation(client: ChainClient, tx: Transaction.Transaction, wallet: BuildWallet, operation: JpgValueAskOperation): Promise<void> {
    const { settlement } = operation, sourceId = id(operation.source), quote = wallet.feeQuote;
    if (sessionKey(wallet) !== operation.session || !quote || wallet.operationLegacy || wallet.operationLegacySettlement || tx.body.mint || tx.witnessSet.nativeScripts?.length || tx.body.validityIntervalStart == null || tx.body.ttl == null || Time.slotToUnixTime(tx.body.validityIntervalStart, mainnet.slotConfig) !== operation.validity.from || Time.slotToUnixTime(tx.body.ttl, mainnet.slotConfig) !== operation.validity.until)
        throw new Error("JPG native final session, authority, mint or validity changed.");
    const expectedSigners = new Set([settlement.requiredSigner, quote.feeAuthorizationKeyHash!, ...(quote.holderEvidence ?? []).map(e => e.holderPaymentKey)]), signers = tx.body.requiredSigners?.map(k => KeyHash.toHex(k)) ?? [];
    if (signers.length !== expectedSigners.size || signers.some(k => !expectedSigners.has(k)))
        throw new Error("JPG native operation signers changed.");
    const refs = [...new Map([...tx.body.inputs, ...tx.body.collateralInputs ?? [], ...tx.body.referenceInputs ?? []].map(r => [id(r), r])).values()], live = await client.getUtxosByOutRef(refs);
    if (live.length !== refs.length || new Set(live.map(id)).size !== refs.length || live.some(u => !refs.some(r => id(r) === id(u))) || new Set(tx.body.inputs.map(id)).size !== tx.body.inputs.length)
        throw new Error("JPG native live source or funding changed.");
    const source = live.find(u => id(u) === sourceId), original = settlement.ask.source;
    if (!source || !tx.body.inputs.some(r => id(r) === sourceId) || tx.body.collateralInputs?.some(r => id(r) === sourceId) || tx.body.referenceInputs?.some(r => id(r) === sourceId) || valueKey(source.assets) !== valueKey(operation.source.assets) || Address.toBech32(source.address) !== original.sourceAddress || source.scriptRef)
        throw new Error("JPG native original source Value changed.");
    const witness = source.datumOption?._tag === "DatumHash" && client.datumByHash ? authenticateDatum((await client.datumByHash(DatumHash.toHex(source.datumOption))).cbor, DatumHash.toHex(source.datumOption)) : undefined, fresh = jpgValueSourceFromUtxo(source, witness);
    if (fresh.datumType !== original.datumType || fresh.datumHash !== original.datumHash || fresh.datumCbor !== original.datumCbor)
        throw new Error("JPG native original datum changed.");
    const expected = planJpgValueAsk(fresh, wallet.changeAddress, await client.getProtocolParameters()), expectedOutputs = [...expected.outputs, expected.nftOutput!, ...(operation.service > 0n ? [{ address: operation.serviceAddress, assets: Assets.fromLovelace(operation.service), datum: serviceTag(), label: "Aggro service fee" }] : [])];
    for (const [index, out] of expectedOutputs.entries()) {
        const actual = tx.body.outputs[index];
        if (!actual || Address.toBech32(actual.address) !== out.address || valueKey(actual.assets) !== valueKey(out.assets) || actual.scriptRef || (out.datum ? actual.datumOption?._tag !== "InlineDatum" || !Data.equals(actual.datumOption.data, out.datum) : actual.datumOption !== undefined))
            throw new Error("JPG native final recipient, payout Value, refund or minimum changed.");
    }
    if (tx.body.outputs.slice(expectedOutputs.length).some(o => Address.toBech32(o.address) !== wallet.changeAddress || o.datumOption || o.scriptRef))
        throw new Error("JPG native unused funding must remain ordinary active-wallet change.");
    const holders = quote.holderEvidence ?? [];
    for (const ref of tx.body.referenceInputs ?? []) {
        if (!holders.some(e => `${e.outRef.txHash}#${e.outRef.index}` === id(ref)))
            throw new Error("JPG native contains an unrelated reference input.");
    }
    for (const ref of [...tx.body.inputs, ...tx.body.collateralInputs ?? []]) {
        const u = live.find(u => id(u) === id(ref))!;
        if (id(u) !== sourceId && (!ordinary(u, wallet) || Assets.getByUnit(u.assets, expected.ask.unit) !== 0n))
            throw new Error("JPG native funding/collateral is not ordinary connected-wallet Value.");
    }
    const redeemers = transactionRedeemers(tx), r = redeemers[0], data = r?.data;
    if (redeemers.length !== 1 || !r || r.tag !== "spend" || r.index !== BigInt(tx.body.inputs.findIndex(r => id(r) === sourceId)) || !(data instanceof Data.Constr) || data.index !== 1n || data.fields.length !== 0 || tx.witnessSet.plutusV1Scripts?.length || tx.witnessSet.plutusV3Scripts?.length || tx.witnessSet.plutusV2Scripts?.length !== 1 || ScriptHash.toHex(ScriptHash.fromScript(tx.witnessSet.plutusV2Scripts[0]!)) !== JPG_V2_HASH)
        throw new Error("JPG native canonical program or Accept redeemer changed.");
    const originalDatums = datumWitnessPreimages(serializeDatumTransaction(tx));
    if (original.datumType === "hash" ? (originalDatums.length !== 1 || originalDatums[0] !== original.datumCbor) : originalDatums.length !== 0)
        throw new Error("JPG native original datum witness changed.");
    if (tx.body.outputs.filter(o => Assets.getByUnit(o.assets, expected.ask.unit) !== 0n).length !== 1)
        throw new Error("JPG native NFT delivery is duplicated.");
    const balance = new Map<string, bigint>(), add = (v: Assets.Assets, sign: bigint) => { for (const unit of Assets.getUnits(v))
        balance.set(unit, (balance.get(unit) ?? 0n) + sign * Assets.getByUnit(v, unit)); };
    for (const ref of tx.body.inputs)
        add(live.find(u => id(u) === id(ref))!.assets, 1n);
    for (const out of tx.body.outputs)
        add(out.assets, -1n);
    balance.set("lovelace", (balance.get("lovelace") ?? 0n) - tx.body.fee);
    if ([...balance.values()].some(q => q !== 0n))
        throw new Error("JPG native final body does not conserve complete ADA/native Value.");
}
