import { Address, Assets, Data, DatumHash, InlineDatum, KeyHash, ScriptHash, Time, TransactionHash, TransactionInput, mainnet, type Transaction, type UTxO } from "@evolution-sdk/evolution";
import { blake2b } from "@noble/hashes/blake2.js";
import { transactionValidityDeadline } from "./transaction-validity.ts";
import { marketProfileByHash, marketProfileCan, type Payout, type MarketPaymentSelection, type TxBuildSpec, type TxIntent } from "@aggro/types";
import type { BuildWallet, BuiltTx, finishTransaction } from "./build-tx.ts";
import type { ChainClient } from "./evolution.ts";
import type { NetworkId } from "./network.ts";
import { approvedFeeAuthorizationKeys } from "./approved-release.ts";
import { authenticateDatum, datumWitnessPreimages, decodeDatumTransaction, serializeDatumTransaction, transactionRedeemers, type AuthenticatedDatum } from "./datum-witness.ts";
import { transactionBodyBytes } from "./cbor-slices.ts";
import { assertPreparedForeignTerms, type ForeignOutput } from "./foreign-settlement.ts";
import { feeQuoteServiceFee } from "./fees.ts";
import { bytesToHex } from "./hex.ts";
import { JPG_V3_HASH } from "./jpg-market.ts";
import { jpgValuePaymentKey, jpgValueSourceFromUtxo } from "./jpg-value-ask.ts";
import { jpgV3BasketPresentation, planJpgV3Basket, type JpgV3BasketSettlement } from "./jpg-v3-basket.ts";
import { marketOrderManifestKey } from "./market-order-manifest.ts";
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
const payoutKey = (v: readonly Payout[]) => JSON.stringify(v.map(p => ({ address: p.address, lovelace: p.lovelace, assets: assetKey(p.assets), label: p.label ?? "", side: p.side ?? "" })));
const sessionKey = (wallet: BuildWallet) => JSON.stringify({ changeAddress: wallet.changeAddress, addresses: wallet.addresses ?? [], quote: wallet.feeQuote, serviceAddress: wallet.expectedServiceAddress, service: wallet.expectedServiceLovelace?.toString(), required: wallet.operationServiceRequired });
function ordinary(u: UTxO.UTxO, wallet: BuildWallet): boolean { const key = jpgValuePaymentKey(Address.toBech32(u.address)); return key !== null && [wallet.changeAddress, ...wallet.addresses ?? []].some(a => jpgValuePaymentKey(a) === key) && !u.datumOption && !u.scriptRef; }
export function isJpgV3BasketBuild(spec: TxBuildSpec): boolean { return (spec.action === "buy" || spec.action === "unlist") && spec.listings.some(l => l.marketProfile === "jpg-v3-ask" && (l.marketOrder?.profile === "jpg-v3-ask")); }
export type JpgV3BasketOperation = {
    source: UTxO.UTxO;
    selections: MarketPaymentSelection[];
    settlement: JpgV3BasketSettlement;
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
export async function buildJpgV3BasketOperation(input: {
    client: ChainClient;
    wallet: BuildWallet;
    available: UTxO.UTxO[];
    network: NetworkId;
    intent: TxIntent;
    finish: typeof finishTransaction;
}): Promise<BuiltTx> {
    const { client, wallet } = input, spec = input.intent.build;
    if (input.network !== "mainnet" || !spec || !isJpgV3BasketBuild(spec) || (spec.action !== "buy" && spec.action !== "unlist") || spec.listings.length !== 1)
        throw new Error("JPG V3 complete basket ask requires one exact mainnet source.");
    const listing = spec.listings[0]!, ref = listing.utxo, selections = structuredClone(spec.action === "buy" ? spec.selectedPayments ?? [] : []);
    if (!/^[a-f0-9]{64}$/.test(ref.txHash) || !Number.isSafeInteger(ref.index) || ref.index < 0 || ref.index > 65535)
        throw new Error("Invalid JPG source reference.");
    const profile = marketProfileByHash(JPG_V3_HASH, "PlutusV2", "mainnet"), release = contractRelease("mainnet"), authorization = wallet.feeQuote?.feeAuthorizationKeyHash;
    if (!profile || profile.id !== listing.marketProfile || profile.venue !== listing.venue || !marketProfileCan(profile.id, spec.action) || release.serviceFeeVersion !== "holder-v1" || wallet.expectedServiceAddress !== release.serviceAddress || (spec.action === "buy" ? !authorization || authorization !== release.feeAuthorizationKeyHash || wallet.operationServiceRequired !== true || !wallet.feeQuote || wallet.expectedServiceLovelace !== feeQuoteServiceFee(wallet.feeQuote, { assetCount:1, network:"mainnet",releaseId:release.id,changeAddress:wallet.changeAddress,action:"buy" }) : wallet.operationServiceRequired !== false || wallet.expectedServiceLovelace !== 0n || wallet.feeQuote !== undefined))
        throw new Error("JPG V3 complete basket ask requires its exact profile and authoritative private fee quote.");
    const sourceRows = await client.getUtxosByOutRef([new TransactionInput.TransactionInput({ transactionId: TransactionHash.fromHex(ref.txHash), index: BigInt(ref.index) })]), source = sourceRows[0];
    if (sourceRows.length !== 1 || !source || id(source) !== `${ref.txHash}#${ref.index}` || Address.toBech32(source.address) !== listing.marketAddress)
        throw new Error("JPG V3 complete basket source changed or is no longer live.");
    const witness = source.datumOption?._tag === "DatumHash" && client.datumByHash ? authenticateDatum((await client.datumByHash(DatumHash.toHex(source.datumOption))).cbor, DatumHash.toHex(source.datumOption)) : undefined;
    const settlement = planJpgV3Basket(jpgValueSourceFromUtxo(source, witness), wallet.changeAddress, await client.getProtocolParameters(), spec.action), ask = settlement.order;
    const focused = ask.manifest.offered.find(a => a.unit === listing.asset.unit);
    if (!listing.marketOrder || marketOrderManifestKey(listing.marketOrder) !== marketOrderManifestKey(settlement.manifest) || listing.recoveryOnly || listing.nativePrice || listing.marketOwnerKey !== ask.manifest.makerAuthority || listing.seller !== ask.manifest.refundAddress || !focused || listing.asset.policyId + listing.asset.assetName !== focused.unit || listing.asset.quantity !== focused.quantity || listing.collectionPolicyId !== focused.unit.slice(0, 56) || assetKey(listing.priceAssets) !== assetKey(settlement.priceAssets))
        throw new Error("JPG complete receive/payment manifest changed after review.");
    if (spec.action === "buy" && spec.selectedReceives?.length && assetKey(spec.selectedReceives) !== assetKey(ask.manifest.offered)) throw new Error("JPG delivers the complete reviewed source basket.");
    if(selections.length) throw new Error("JPG V3 has no native payment selection ABI.");
    const forbidden = approvedFeeAuthorizationKeys("mainnet").map(legacyFeePolicy);
    if (forbidden.some(policy => ask.manifest.offered.some(a => a.unit.startsWith(policy))))
        throw new Error("JPG trade assets cannot be fee authorization receipts.");
    if (spec.action === "buy" && ask.manifest.obligations.some(p => [wallet.changeAddress, ...wallet.addresses ?? []].some(a => jpgValuePaymentKey(a) !== null && jpgValuePaymentKey(a) === jpgValuePaymentKey(p.address)) || jpgValuePaymentKey(p.address) === authorization) || jpgValuePaymentKey(wallet.changeAddress) === authorization)
        throw new Error("JPG V3 complete basket ask payout aliases the connected wallet or private authority.");
    assertPreparedForeignTerms(listing, settlement);
    const service = wallet.expectedServiceLovelace!, serviceAddress = release.serviceAddress, outputs = [...settlement.outputs, ...(settlement.nftOutput ? [settlement.nftOutput] : [])];
    if (outputs.some(p => p.address === serviceAddress) || [wallet.changeAddress, ...wallet.addresses ?? []].includes(serviceAddress))
        throw new Error("JPG service address aliases a protocol recipient or wallet.");
    if (service > 0n)
        outputs.push({ address: serviceAddress, assets: Assets.fromLovelace(service), datum: serviceTag(), label: "Aggro service fee" });
    const serviceRows = input.intent.payouts.filter(p => p.label === "Aggro service fee");
    if (payoutKey(input.intent.payouts.filter(p => p.label !== "Aggro service fee")) !== payoutKey(jpgV3BasketPresentation(settlement)) || payoutKey(serviceRows) !== payoutKey(service > 0n ? [{ address: serviceAddress, lovelace: service.toString(), label: "Aggro service fee", side: "debit" }] : []))
        throw new Error("JPG V3 complete basket confirmation differs from its complete source-bound Value.");
    const script = await resolveVenueScript(client, source, new Map(), "mainnet");
    if (script._tag !== "PlutusV2" || ScriptHash.toHex(ScriptHash.fromScript(script)) !== JPG_V3_HASH)
        throw new Error("JPG V3 complete basket program changed.");
    if (!client.getCurrentTime)
        throw new Error("JPG V3 complete basket buy requires the authoritative chain clock.");
    const now = await client.getCurrentTime(), expiry = transactionValidityDeadline(now, wallet.feeQuote, input.network), from = now / 1000n * 1000n, until = expiry / 1000n * 1000n;
    if (until <= now)
        throw new Error("JPG V3 complete basket fee quote expired.");
    let builder = client.newTx().collectFrom({ inputs: [source], redeemer: new Data.Constr({ index: spec.action === "buy" ? 0n : 1n, fields: spec.action === "buy" ? [0n] : [] }) }).attachScript({ script }).addSigner({ keyHash: KeyHash.fromHex(settlement.requiredSigner) });
    for (const output of outputs)
        builder = builder.payToAddress({ address: Address.fromBech32(output.address), assets: output.assets, datum: output.datum ? new InlineDatum.InlineDatum({ data: output.datum }) : undefined, autoMinUtxo: false });
    wallet.operationForeign = true;
    wallet.operationDatums = witness ? [witness] : [];
    wallet.operationOutputCount = outputs.length;
    wallet.operationValidity = { from, until };
    const operation: JpgV3BasketOperation = { source, selections, settlement, witness, outputs, serviceAddress, service, session: sessionKey(wallet), validity: { from, until } }, built = await input.finish(client, builder, wallet, input.available.filter(u => ordinary(u, wallet)));
    if (bytesToHex(blake2b(transactionBodyBytes(built.cbor), { dkLen: 32 })) !== built.hash)
        throw new Error("JPG final original body hash changed.");
    if (JSON.stringify(spec.action === "buy" ? spec.selectedPayments ?? [] : []) !== JSON.stringify(selections)) throw new Error("JPG payment selection changed during construction.");
    await assertFinalJpgV3BasketOperation(client, decodeDatumTransaction(built.cbor), wallet, operation);
    return built;
}
export async function assertFinalJpgV3BasketOperation(client: ChainClient, tx: Transaction.Transaction, wallet: BuildWallet, operation: JpgV3BasketOperation): Promise<void> {
    const { settlement } = operation, sourceId = id(operation.source), quote = wallet.feeQuote;
    if (sessionKey(wallet) !== operation.session || settlement.action === "buy" && !quote || settlement.action === "unlist" && quote !== undefined || wallet.operationLegacy || wallet.operationLegacySettlement || tx.body.mint || tx.witnessSet.nativeScripts?.length || tx.body.validityIntervalStart == null || tx.body.ttl == null || Time.slotToUnixTime(tx.body.validityIntervalStart, mainnet.slotConfig) !== operation.validity.from || Time.slotToUnixTime(tx.body.ttl, mainnet.slotConfig) !== operation.validity.until)
        throw new Error("JPG V3 complete basket final session, authority, mint or validity changed.");
    const expectedSigners = new Set([settlement.requiredSigner, ...(quote ? [quote.feeAuthorizationKeyHash!, ...(quote.holderEvidence ?? []).map(e => e.holderPaymentKey)] : [])]), signers = tx.body.requiredSigners?.map(k => KeyHash.toHex(k)) ?? [];
    if (signers.length !== expectedSigners.size || signers.some(k => !expectedSigners.has(k)))
        throw new Error("JPG V3 complete basket operation signers changed.");
    const refs = [...new Map([...tx.body.inputs, ...tx.body.collateralInputs ?? [], ...tx.body.referenceInputs ?? []].map(r => [id(r), r])).values()], live = await client.getUtxosByOutRef(refs);
    if (live.length !== refs.length || new Set(live.map(id)).size !== refs.length || live.some(u => !refs.some(r => id(r) === id(u))) || new Set(tx.body.inputs.map(id)).size !== tx.body.inputs.length)
        throw new Error("JPG V3 complete basket live source or funding changed.");
    const source = live.find(u => id(u) === sourceId), original = settlement.order.source;
    if (!source || !tx.body.inputs.some(r => id(r) === sourceId) || tx.body.collateralInputs?.some(r => id(r) === sourceId) || tx.body.referenceInputs?.some(r => id(r) === sourceId) || valueKey(source.assets) !== valueKey(operation.source.assets) || Address.toBech32(source.address) !== original.sourceAddress || source.scriptRef)
        throw new Error("JPG V3 complete basket original source Value changed.");
    const witness = source.datumOption?._tag === "DatumHash" && client.datumByHash ? authenticateDatum((await client.datumByHash(DatumHash.toHex(source.datumOption))).cbor, DatumHash.toHex(source.datumOption)) : undefined, fresh = jpgValueSourceFromUtxo(source, witness);
    if (fresh.datumType !== original.datumType || fresh.datumHash !== original.datumHash || fresh.datumCbor !== original.datumCbor)
        throw new Error("JPG V3 complete basket original datum changed.");
    const expected = planJpgV3Basket(fresh, wallet.changeAddress, await client.getProtocolParameters(), operation.settlement.action), expectedOutputs = [...expected.outputs, ...(expected.nftOutput ? [expected.nftOutput] : []), ...(operation.service > 0n ? [{ address: operation.serviceAddress, assets: Assets.fromLovelace(operation.service), datum: serviceTag(), label: "Aggro service fee" }] : [])];
    for (const [index, out] of expectedOutputs.entries()) {
        const actual = tx.body.outputs[index];
        if (!actual || Address.toBech32(actual.address) !== out.address || valueKey(actual.assets) !== valueKey(out.assets) || actual.scriptRef || (out.datum ? actual.datumOption?._tag !== "InlineDatum" || !Data.equals(actual.datumOption.data, out.datum) : actual.datumOption !== undefined))
            throw new Error("JPG V3 complete basket final recipient, payout Value, refund or minimum changed.");
    }
    if (tx.body.outputs.slice(expectedOutputs.length).some(o => Address.toBech32(o.address) !== wallet.changeAddress || o.datumOption || o.scriptRef))
        throw new Error("JPG V3 complete basket unused funding must remain ordinary active-wallet change.");
    const holders = quote?.holderEvidence ?? [];
    for (const ref of tx.body.referenceInputs ?? []) {
        if (!holders.some(e => `${e.outRef.txHash}#${e.outRef.index}` === id(ref)))
            throw new Error("JPG V3 complete basket contains an unrelated reference input.");
    }
    for (const ref of [...tx.body.inputs, ...tx.body.collateralInputs ?? []]) {
        const u = live.find(u => id(u) === id(ref))!;
        if (id(u) !== sourceId && !ordinary(u, wallet))
            throw new Error("JPG V3 complete basket funding/collateral is not ordinary connected-wallet Value.");
    }
    const redeemers = transactionRedeemers(tx), r = redeemers[0], data = r?.data;
    if (redeemers.length !== 1 || !r || r.tag !== "spend" || r.index !== BigInt(tx.body.inputs.findIndex(r => id(r) === sourceId)) || !(data instanceof Data.Constr) || (settlement.action === "buy" ? data.index !== 0n || data.fields.length !== 1 || data.fields[0] !== 0n : data.index !== 1n || data.fields.length !== 0) || tx.witnessSet.plutusV1Scripts?.length || tx.witnessSet.plutusV3Scripts?.length || tx.witnessSet.plutusV2Scripts?.length !== 1 || ScriptHash.toHex(ScriptHash.fromScript(tx.witnessSet.plutusV2Scripts[0]!)) !== JPG_V3_HASH)
        throw new Error("JPG V3 complete basket canonical program or branch/offset redeemer changed.");
    const originalDatums = datumWitnessPreimages(serializeDatumTransaction(tx));
    if (original.datumType === "hash" ? (originalDatums.length !== 1 || originalDatums[0] !== original.datumCbor) : originalDatums.length !== 0)
        throw new Error("JPG V3 complete basket original datum witness changed.");
    const balance = new Map<string, bigint>(), add = (v: Assets.Assets, sign: bigint) => { for (const unit of Assets.getUnits(v))
        balance.set(unit, (balance.get(unit) ?? 0n) + sign * Assets.getByUnit(v, unit)); };
    for (const ref of tx.body.inputs)
        add(live.find(u => id(u) === id(ref))!.assets, 1n);
    for (const out of tx.body.outputs)
        add(out.assets, -1n);
    balance.set("lovelace", (balance.get("lovelace") ?? 0n) - tx.body.fee);
    if ([...balance.values()].some(q => q !== 0n))
        throw new Error("JPG V3 complete basket final body does not conserve complete ADA/native Value.");
}
