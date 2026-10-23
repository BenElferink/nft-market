import { Address, Assets, Data, DatumHash, InlineDatum, KeyHash, ScriptHash, Time, TransactionHash, TransactionInput, mainnet, type Transaction, type UTxO } from "@evolution-sdk/evolution";
import { blake2b } from "@noble/hashes/blake2.js";
import { transactionValidityDeadline } from "./transaction-validity.ts";
import { marketProfileById, marketProfileCan, type TxBuildSpec, type TxIntent, type Payout } from "@aggro/types";
import type { BuildWallet, BuiltTx, finishTransaction } from "./build-tx.ts";
import type { ChainClient } from "./evolution.ts";
import type { NetworkId } from "./network.ts";
import { authenticateDatum, decodeDatumTransaction, datumWitnessPreimages, serializeDatumTransaction, transactionRedeemers, type AuthenticatedDatum } from "./datum-witness.ts";
import { transactionBodyBytes } from "./cbor-slices.ts";
import { bytesToHex } from "./hex.ts";
import { jpgValueSourceFromUtxo, jpgValuePaymentKey } from "./jpg-value-ask.ts";
import { marketOrderManifestKey } from "./market-order-manifest.ts";
import { planVenueValue, type VenueValueAction, type VenueValueSettlement } from "./venue-value.ts";
import { assertPreparedForeignTerms, type ForeignOutput } from "./foreign-settlement.ts";
import { approvedFeeAuthorizationKeys } from "./approved-release.ts";
import { legacyFeePolicy } from "./legacy-fee-authorization.ts";
import { feeQuoteServiceFee } from "./fees.ts";
import { contractRelease } from "./scripts.ts";
import { serviceTag } from "./plutus-data.ts";
import { resolveVenueScript } from "./venue-spend.ts";
const profiles = ["jab-instant-buy", "jab-offer", "wayup-ask"];
const id = (u: {
    transactionId: TransactionHash.TransactionHash;
    index: bigint;
}) => `${TransactionHash.toHex(u.transactionId)}#${u.index}`;
const assets = (v: Assets.Assets) => Assets.getUnits(v).filter(u => u !== "lovelace").sort().map(unit => ({ unit, quantity: Assets.getByUnit(v, unit).toString() }));
const valueKey = (v: Assets.Assets) => JSON.stringify([Assets.lovelaceOf(v).toString(), assets(v)]);
const payoutKey = (rows: readonly Payout[]) => JSON.stringify(rows.map(p => [p.address, p.lovelace, p.label ?? "", p.side ?? "", p.assets ?? []]));
const session = (wallet: BuildWallet) => JSON.stringify([wallet.changeAddress, wallet.addresses ?? [], wallet.feeQuote ?? null, wallet.expectedServiceAddress, wallet.expectedServiceLovelace?.toString(), wallet.operationServiceRequired]);
const ordinary = (u: UTxO.UTxO, w: BuildWallet, allowInline = false) => (!u.datumOption || allowInline && u.datumOption._tag === "InlineDatum") && !u.scriptRef && u.address.networkId === 1 && jpgValuePaymentKey(Address.toBech32(u.address)) !== null && [w.changeAddress, ...w.addresses ?? []].some(a => jpgValuePaymentKey(a) === jpgValuePaymentKey(Address.toBech32(u.address)));
export function isVenueValueBuild(b: TxBuildSpec): boolean { const o = b.action === "buy" || b.action === "unlist" ? b.listings.length === 1 ? b.listings[0] : undefined : b.action === "accept-offer" || b.action === "cancel-offer" ? b.offer : undefined; return !!o?.marketOrder && profiles.includes(o.marketProfile ?? ""); }
export type VenueValueOperation = {
    source: UTxO.UTxO;
    witness?: AuthenticatedDatum;
    settlement: VenueValueSettlement;
    unit: string;
    outputs: ForeignOutput[];
    session: string;
    signers: string[];
    from: bigint;
    until: bigint;
    service: bigint;
    serviceAddress: string;
};
export async function buildVenueValueOperation(input: {
    client: ChainClient;
    wallet: BuildWallet;
    available: UTxO.UTxO[];
    network: NetworkId;
    intent: TxIntent;
    finish: typeof finishTransaction;
}): Promise<BuiltTx> {
    const { client, wallet, intent } = input, b = intent.build;
    if (input.network !== "mainnet" || !b || (b.action !== "buy" && b.action !== "unlist" && b.action !== "accept-offer" && b.action !== "cancel-offer") || !isVenueValueBuild(b))
        throw new Error("One complete mainnet venue Value source is required.");
    const action = b.action as VenueValueAction, operand = b.action === "buy" || b.action === "unlist" ? b.listings[0]! : b.action === "accept-offer" || b.action === "cancel-offer" ? b.offer : undefined;
    if (!operand || !operand.marketOrder)
        throw new Error("Venue operand manifest is missing.");
    if (b.action === "accept-offer" && b.listing || "selectedPayments" in b && b.selectedPayments?.length)
        throw new Error("JOB/Wayup Value action cannot consume another foreign order.");
    const profile = marketProfileById(operand.marketProfile ?? "");
    if (!profile || !marketProfileCan(profile.id, action === "accept-offer" ? "acceptOffer" : action === "cancel-offer" ? "cancelOffer" : action))
        throw new Error("Venue action deployment is unavailable.");
    const ref = operand.utxo, sourceRows = await client.getUtxosByOutRef([new TransactionInput.TransactionInput({ transactionId: TransactionHash.fromHex(ref.txHash), index: BigInt(ref.index) })]), source = sourceRows[0];
    if (sourceRows.length !== 1 || !source || id(source) !== `${ref.txHash}#${ref.index}` || Address.toBech32(source.address) !== operand.marketAddress)
        throw new Error("Original venue source changed.");
    const witness = source.datumOption?._tag === "DatumHash" && client.datumByHash ? authenticateDatum((await client.datumByHash(DatumHash.toHex(source.datumOption))).cbor, DatumHash.toHex(source.datumOption)) : undefined;
    const unit = b.action === "accept-offer" ? (b.offer.kind === "asset" ? b.offer.policyId + (b.offer.assetName ?? "") : b.assetUnit ?? "") : "", settlement = planVenueValue(jpgValueSourceFromUtxo(source, witness), action, wallet.changeAddress, await client.getProtocolParameters(), unit), order = settlement.order;
    if (operand.recoveryOnly || "nativePrice" in operand && operand.nativePrice || marketOrderManifestKey(operand.marketOrder) !== marketOrderManifestKey(settlement.manifest))
        throw new Error("Complete venue source allocation/receive manifest changed after review.");
    if (operand.marketProfile !== order.manifest.profile || operand.venue !== profile.venue)
        throw new Error("Venue deployment identity changed.");
    if ("asset" in operand) {
        if (operand.marketOwnerKey !== order.manifest.makerAuthority || operand.seller !== order.manifest.refundAddress || operand.asset.policyId + operand.asset.assetName !== operand.asset.unit || operand.collectionPolicyId !== operand.asset.policyId || !order.manifest.offered.some(a => a.unit === operand.asset.unit && a.quantity === operand.asset.quantity) || operand.priceAssets?.length)
            throw new Error("Focused source asset or seller differs from complete basket.");
    }
    else if (operand.offeror !== order.manifest.refundAddress || operand.amountAssets?.length || operand.amountLovelace !== order.price.toString() || !order.jabOffer || operand.policyId !== order.jabOffer.wanted.policyId || operand.kind !== order.jabOffer.wanted.kind || operand.kind === "asset" && (operand.assetName ?? "") !== (order.jabOffer.wanted.kind === "asset" ? order.jabOffer.wanted.assetName : ""))
        throw new Error("JOB offer target/ADA price changed.");
    if ("selectedReceives" in b && b.selectedReceives?.length && JSON.stringify(b.selectedReceives) !== JSON.stringify(order.manifest.offered))
        throw new Error("Venue source basket must be received in full.");
    const forbidden = approvedFeeAuthorizationKeys("mainnet").map(legacyFeePolicy);
    if (action === "buy" && order.manifest.offered.some(a => forbidden.some(p => a.unit.startsWith(p))) || action === "accept-offer" && forbidden.some(p => unit.startsWith(p)))
        throw new Error("Fee authorization receipts cannot be traded.");
    const release = contractRelease("mainnet"), authorization = release.feeAuthorizationKeyHash, charged = action === "buy";
    if (charged) {
        if (release.serviceFeeVersion !== "holder-v1" || !wallet.feeQuote || wallet.feeQuote.feeAuthorizationKeyHash !== authorization || wallet.operationServiceRequired !== true || wallet.expectedServiceAddress !== release.serviceAddress || wallet.expectedServiceLovelace !== feeQuoteServiceFee(wallet.feeQuote, { assetCount: 1, changeAddress: wallet.changeAddress, network: "mainnet", releaseId: release.id, action: "buy" }))
            throw new Error("Venue buy requires current authoritative private quote.");
    }
    else if (wallet.feeQuote || wallet.operationServiceRequired !== false || wallet.expectedServiceLovelace !== 0n)
        throw new Error("Venue exit/fill must be service free.");
    if (charged || action === "accept-offer") {
        if (order.payments.some(p => jpgValuePaymentKey(p.address) === authorization || [wallet.changeAddress, ...wallet.addresses ?? []].some(a => jpgValuePaymentKey(a) === jpgValuePaymentKey(p.address) && jpgValuePaymentKey(a) !== null)))
            throw new Error("Venue payout aliases actor or private authority.");
    }
    assertPreparedForeignTerms(operand, settlement);
    const service = wallet.expectedServiceLovelace ?? 0n, outputs = [...settlement.allOutputs];
    if (service > 0n)
        outputs.push({ address: release.serviceAddress, assets: Assets.fromLovelace(service), datum: serviceTag(), label: "Aggro service fee" });
    if (settlement.allOutputs.some(p => p.address === release.serviceAddress))
        throw new Error("Venue output aliases Aggro service.");
    if (payoutKey(intent.payouts.filter(p => p.label !== "Aggro service fee")) !== payoutKey(settlement.presentation) || payoutKey(intent.payouts.filter(p => p.label === "Aggro service fee")) !== payoutKey(service > 0n ? [{ address: release.serviceAddress, lovelace: service.toString(), label: "Aggro service fee", side: "debit" }] : []))
        throw new Error("Complete venue confirmation changed.");
    const script = await resolveVenueScript(client, source, new Map(), "mainnet");
    if (script._tag !== "PlutusV2" || ScriptHash.toHex(ScriptHash.fromScript(script)) !== profile.paymentHash)
        throw new Error("Pinned venue program changed.");
    let builder = client.newTx().collectFrom({ inputs: [source], redeemer: settlement.redeemer }).attachScript({ script }).addSigner({ keyHash: KeyHash.fromHex(settlement.requiredSigner) });
    for (const p of outputs)
        builder = builder.payToAddress({ address: Address.fromBech32(p.address), assets: p.assets, datum: p.datum !== undefined ? new InlineDatum.InlineDatum({ data: p.datum }) : undefined, autoMinUtxo: false });
    const fundingSigners: string[] = [];
    if (action === "accept-offer") {
        const nft = input.available.find(u => ordinary(u, wallet) && Assets.getByUnit(u.assets, unit) === 1n);
        if (!nft)
            throw new Error("Chosen JOB target must be an ordinary connected-wallet quantity-one asset.");
        builder = builder.collectFrom({ inputs: [nft] });
        (wallet.operationWalletSpends ??= new Map()).set(id(nft), new Set([unit]));
        const owner = jpgValuePaymentKey(Address.toBech32(nft.address))!;
        builder = builder.addSigner({ keyHash: KeyHash.fromHex(owner) });
        fundingSigners.push(owner);
    }
    wallet.operationForeign = true;
    wallet.operationDatums = witness ? [witness] : [];
    wallet.operationOutputCount = outputs.length;
    if (!client.getCurrentTime)
        throw new Error("Authoritative chain clock required.");
    const now = await client.getCurrentTime(), from = now / 1000n * 1000n, expiry = transactionValidityDeadline(now, wallet.feeQuote, input.network), until = expiry / 1000n * 1000n;
    wallet.operationValidity = { from, until };
    const signers = [...new Set([settlement.requiredSigner, ...fundingSigners, ...(charged ? [authorization!] : []), ...(wallet.feeQuote?.holderEvidence ?? []).map(e => e.holderPaymentKey), ...(action === "accept-offer" ? [jpgValuePaymentKey(wallet.changeAddress)!] : [])])];
    // The original InstantBuy C1 owner exit accepts key-controlled inline funding.
    // Keep trades, offer fills/exits and all collateral on the ordinary boundary.
    const ownerInlineFunding = action === "unlist" && order.manifest.profile === "jab-instant-buy";
    const operation: VenueValueOperation = { source, witness, settlement, unit, outputs, session: session(wallet), signers, from, until, service, serviceAddress: release.serviceAddress }, review = JSON.stringify(intent), built = await input.finish(client, builder, wallet, input.available.filter(u => ordinary(u, wallet, ownerInlineFunding)));
    if (review !== JSON.stringify(intent) || built.hash !== bytesToHex(blake2b(transactionBodyBytes(built.cbor), { dkLen: 32 })))
        throw new Error("Final venue review or original body hash changed.");
    await assertFinalVenueValue(client, decodeDatumTransaction(built.cbor), wallet, operation);
    return built;
}
export async function assertFinalVenueValue(client: ChainClient, tx: Transaction.Transaction, wallet: BuildWallet, op: VenueValueOperation): Promise<void> {
    if (session(wallet) !== op.session || tx.body.mint || tx.witnessSet.nativeScripts?.length || tx.body.validityIntervalStart === undefined || tx.body.ttl === undefined || Time.slotToUnixTime(tx.body.validityIntervalStart, mainnet.slotConfig) !== op.from || Time.slotToUnixTime(tx.body.ttl, mainnet.slotConfig) !== op.until)
        throw new Error("Venue final session/mint/validity changed.");
    const signers = tx.body.requiredSigners?.map(k => KeyHash.toHex(k)) ?? [];
    if (signers.length !== op.signers.length || signers.some(k => !op.signers.includes(k)))
        throw new Error("Venue required signer roles changed.");
    const refs = [...new Map([...tx.body.inputs, ...tx.body.collateralInputs ?? [], ...tx.body.referenceInputs ?? []].map(r => [id(r), r])).values()], live = await client.getUtxosByOutRef(refs);
    if (live.length !== refs.length || new Set(live.map(id)).size !== refs.length)
        throw new Error("Venue inputs changed.");
    const source = live.find(u => id(u) === id(op.source));
    if (!source || !tx.body.inputs.some(r => id(r) === id(source)) || tx.body.collateralInputs?.some(r => id(r) === id(source)) || source.scriptRef || valueKey(source.assets) !== valueKey(op.source.assets) || Address.toBech32(source.address) !== op.settlement.order.source.sourceAddress)
        throw new Error("Original source Value changed.");
    const witness = source.datumOption?._tag === "DatumHash" && client.datumByHash ? authenticateDatum((await client.datumByHash(DatumHash.toHex(source.datumOption))).cbor, DatumHash.toHex(source.datumOption)) : undefined, fresh = jpgValueSourceFromUtxo(source, witness), old = op.settlement.order.source;
    if (fresh.datumType !== old.datumType || fresh.datumCbor !== old.datumCbor || fresh.datumHash !== old.datumHash)
        throw new Error("Original venue datum changed.");
    const expected = planVenueValue(fresh, op.settlement.action, wallet.changeAddress, await client.getProtocolParameters(), op.unit), outs = [...expected.allOutputs, ...(op.service > 0n ? [{ address: op.serviceAddress, assets: Assets.fromLovelace(op.service), datum: serviceTag(), label: "Aggro service fee" }] : [])];
    for (const [i, p] of outs.entries()) {
        const actual = tx.body.outputs[i];
        if (!actual || Address.toBech32(actual.address) !== p.address || valueKey(actual.assets) !== valueKey(p.assets) || actual.scriptRef || (p.datum !== undefined ? actual.datumOption?._tag !== "InlineDatum" || !Data.equals(actual.datumOption.data, p.datum) : actual.datumOption !== undefined))
            throw new Error("Venue final payout, native refund, delivery or minimum changed.");
    }
    if (tx.body.outputs.slice(outs.length).some(p => Address.toBech32(p.address) !== wallet.changeAddress || p.datumOption || p.scriptRef))
        throw new Error("Unused venue funding must remain ordinary active-wallet change.");
    const ownerInlineFunding = expected.action === "unlist" && expected.manifest.profile === "jab-instant-buy";
    for (const r of tx.body.inputs) {
        const u = live.find(u => id(u) === id(r));
        if (!u || id(u) !== id(source) && !ordinary(u, wallet, ownerInlineFunding))
            throw new Error("Venue funding is not connected-wallet Value allowed by this action.");
    }
    for (const r of tx.body.collateralInputs ?? []) {
        const u = live.find(u => id(u) === id(r));
        if (!u || !ordinary(u, wallet))
            throw new Error("Venue collateral is not ordinary connected-wallet Value.");
    }
    if (tx.body.referenceInputs?.some(r => !(wallet.feeQuote?.holderEvidence ?? []).some(e => `${e.outRef.txHash}#${e.outRef.index}` === id(r))))
        throw new Error("Unexpected venue reference input.");
    const redeemers = transactionRedeemers(tx), r = redeemers[0];
    if (redeemers.length !== 1 || !r || r.tag !== "spend" || r.index !== BigInt(tx.body.inputs.findIndex(r => id(r) === id(source))) || !Data.equals(r.data, expected.redeemer) || tx.witnessSet.plutusV1Scripts?.length || tx.witnessSet.plutusV3Scripts?.length || tx.witnessSet.plutusV2Scripts?.length !== 1 || ScriptHash.toHex(ScriptHash.fromScript(tx.witnessSet.plutusV2Scripts[0]!)) !== marketProfileById(expected.manifest.profile)!.paymentHash)
        throw new Error("Venue exact program/redeemer changed.");
    const datums = datumWitnessPreimages(serializeDatumTransaction(tx));
    if (old.datumType === "hash" ? (datums.length !== 1 || datums[0] !== old.datumCbor) : datums.length !== 0)
        throw new Error("Venue original datum witness changed.");
    const balance = new Map<string, bigint>(), add = (v: Assets.Assets, s: bigint) => { for (const u of Assets.getUnits(v))
        balance.set(u, (balance.get(u) ?? 0n) + s * Assets.getByUnit(v, u)); };
    for (const r of tx.body.inputs)
        add(live.find(u => id(u) === id(r))!.assets, 1n);
    for (const p of tx.body.outputs)
        add(p.assets, -1n);
    balance.set("lovelace", (balance.get("lovelace") ?? 0n) - tx.body.fee);
    if ([...balance.values()].some(q => q !== 0n))
        throw new Error("Venue complete Value is not conserved.");
}
