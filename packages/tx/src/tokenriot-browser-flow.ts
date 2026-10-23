import { Address, Assets, Data, InlineDatum, KeyHash, Time, Transaction, TransactionHash, TransactionInput, mainnet, type UTxO } from "@evolution-sdk/evolution";
import { marketProfileByHash, marketProfileCan, type Listing, type Offer, type Payout, type TxBuildSpec, type TxIntent } from "@aggro/types";
import type { BuildWallet, BuiltTx } from "./build-tx.ts";
import type { ChainClient } from "./evolution.ts";
import type { NetworkId } from "./network.ts";
import { paymentKeyHashHex } from "./address.ts";
import { normalizeForeignOutput, type ForeignOutput, type ForeignTerms } from "./foreign-settlement.ts";
import { serviceTag } from "./plutus-data.ts";
import { transactionRedeemers } from "./datum-witness.ts";
import { paymentScriptHash, resolveTokenRiotConfiguration, resolveVenueScript, tokenRiotInputFromUtxo, type VenueScriptCache } from "./venue-spend.ts";
import { assertTokenRiotInputComposition, authenticateTokenRiotOrder, planTokenRiotBuy, planTokenRiotRemove, tokenRiotOutsideTimeLock, tokenRiotPayToAddress, type TokenRiotAsset, type TokenRiotPlan } from "./tokenriot-market.ts";
import { planTokenRiotCancelTimeLock } from "./tokenriot-lock.ts";
import { planTokenRiotTokenBuy } from "./tokenriot-token-buy.ts";
import { planTokenRiotCancelValueOffer, planTokenRiotValueOffer } from "./tokenriot-value-offer.ts";
import { transactionValidityDeadline } from "./transaction-validity.ts";
export function isTokenRiotBuild(spec: TxBuildSpec): boolean {
    if (spec.action === "buy" || spec.action === "unlist")
        return spec.listings.some(l => l.venue === "tokenriot");
    if (spec.action === "accept-offer" || spec.action === "cancel-offer")
        return spec.offer.venue === "tokenriot" || ("listing" in spec && spec.listing?.venue === "tokenriot");
    return false;
}
const id = (u: UTxO.UTxO) => `${TransactionHash.toHex(u.transactionId)}#${u.index}`;
const refId = (u: {
    txHash: string;
    index: number;
}) => `${u.txHash}#${u.index}`;
const assetTerms = (assets: Assets.Assets): Array<{
    unit: string;
    quantity: string;
}> => Assets.getUnits(assets).filter(unit => unit !== "lovelace").sort().map(unit => ({ unit, quantity: Assets.getByUnit(assets, unit).toString() }));
const assetKey = (assets: readonly TokenRiotAsset[] | undefined) => JSON.stringify([...(assets ?? [])].sort((a, b) => a.unit.localeCompare(b.unit)).map(a => ({ unit: a.unit, quantity: a.quantity.toString() })));
function termsKey(terms: ForeignTerms | undefined): string {
    return JSON.stringify(terms && { payouts: terms.payouts.map(p => ({ address: p.address, lovelace: p.lovelace, label: p.label ?? "", assets: assetKey(p.assets) })), sellerLovelace: terms.sellerLovelace, royaltyLovelace: terms.royaltyLovelace, venueFeeLovelace: terms.venueFeeLovelace, depositLovelace: terms.depositLovelace, escrowLovelace: terms.escrowLovelace, nftDepositLovelace: terms.nftDepositLovelace });
}
function payoutKey(payouts: readonly Payout[]): string {
    return JSON.stringify(payouts.map(p => ({ address: p.address, lovelace: p.lovelace, label: p.label ?? "", side: p.side ?? "", assets: assetKey(p.assets) })));
}
/** One immutable-program operation. Preparation and private body validation use
 * the same actual Value plan, while each independently resolves chain inputs. */
export async function buildTokenRiotOperation(opts: {
    client: ChainClient;
    network: NetworkId;
    wallet: BuildWallet;
    available: UTxO.UTxO[];
    intent: TxIntent;
    finish: (client: ChainClient, builder: ReturnType<ChainClient["newTx"]>, wallet: BuildWallet, available: UTxO.UTxO[], check?: (tx: Transaction.Transaction) => void) => Promise<BuiltTx>;
}): Promise<BuiltTx> {
    const { client, network, wallet, intent } = opts, spec = intent.build;
    if (!spec || !isTokenRiotBuild(spec) || network !== "mainnet")
        throw new Error("Unsupported Token Riot operation.");
    if (!client.getCurrentTime)
        throw new Error("Token Riot requires the authoritative mainnet chain clock.");
    const now = await client.getCurrentTime(), expiry = transactionValidityDeadline(now, wallet.feeQuote, network);
    const validity = { from: now / 1000n * 1000n, until: expiry / 1000n * 1000n };
    if (validity.until <= now)
        throw new Error("Token Riot validity has expired.");
    wallet.operationValidity = validity;
    wallet.operationForeign = true;
    const cache: VenueScriptCache = new Map(), sources: UTxO.UTxO[] = [];
    const resolve = async (expected: Listing | Offer, action: "buy" | "unlist" | "acceptOffer" | "cancelOffer") => {
        const rows = await client.getUtxosByOutRef([new TransactionInput.TransactionInput({ transactionId: TransactionHash.fromHex(expected.utxo.txHash), index: BigInt(expected.utxo.index) })]);
        if (rows.length !== 1 || id(rows[0]!) !== refId(expected.utxo))
            throw new Error("Token Riot source is no longer live.");
        const u = rows[0]!, script = await resolveVenueScript(client, u, cache, network), profile = marketProfileByHash(paymentScriptHash(u), script._tag, network);
        if (!profile || profile.id !== "tokenriot-market" || expected.venue !== "tokenriot" || expected.marketProfile !== profile.id || expected.marketAddress !== Address.toBech32(u.address) || !marketProfileCan(profile.id, action))
            throw new Error("Unverified Token Riot operation.");
        const order = authenticateTokenRiotOrder(tokenRiotInputFromUtxo(u), network);
        sources.push(u);
        return { u, script, order };
    };
    const ownerWallet = (key: string) => { const found = [wallet.changeAddress, ...(wallet.addresses ?? [])].find(address => paymentKeyHashHex(address) === key); if (!found)
        throw new Error("Token Riot requires its datum owner's payment key."); return found; };
    let configuration: Awaited<ReturnType<typeof resolveTokenRiotConfiguration>> | undefined;
    const config = async () => configuration ??= await resolveTokenRiotConfiguration(client, network, cache);
    let pure: TokenRiotPlan, priceAssets: TokenRiotAsset[] = [], review: Listing | Offer, script: Awaited<ReturnType<typeof resolveVenueScript>>;
    if (spec.action === "buy" || spec.action === "unlist") {
        if (spec.listings.length !== 1)
            throw new Error("Token Riot requires one source listing.");
        const listing = spec.listings[0]!, resolved = await resolve(listing, spec.action), d = resolved.order.datum;
        script = resolved.script;
        review = listing;
        if (d.kind !== "ask" || resolved.order.input.assets.length !== 1 || listing.asset.unit !== resolved.order.input.assets[0]!.unit || listing.asset.policyId + listing.asset.assetName !== listing.asset.unit || listing.asset.quantity !== "1" || listing.collectionPolicyId !== listing.asset.policyId || listing.seller !== tokenRiotPayToAddress(d.owner) || listing.marketOwnerKey !== d.owner.payment)
            throw new Error("Token Riot listing differs from its live datum or source NFT.");
        const native = d.payment.policyId === "" ? undefined : { policyId: d.payment.policyId, assetName: d.payment.assetName, quantity: d.payment.amount.toString(), anyToken: d.payment.anyToken !== 0n };
        if (JSON.stringify(listing.nativePrice) !== JSON.stringify(native))
            throw new Error("Token Riot native price changed.");
        if (spec.action === "buy") {
            const reference = await config();
            if (native) {
                const plan = planTokenRiotTokenBuy({ order: resolved.order.input, configuration: reference.authenticated.input, buyerAddress: wallet.changeAddress, selectedPaymentUnit: spec.selectedPaymentUnit, validity, network });
                pure = plan;
                priceAssets = plan.priceAssets;
            }
            else
                pure = planTokenRiotBuy({ order: resolved.order.input, configuration: reference.authenticated.input, buyerAddress: wallet.changeAddress, validity, network });
        }
        else {
            const owner = ownerWallet(d.owner.payment);
            pure = tokenRiotOutsideTimeLock(d.time, validity) ? planTokenRiotRemove({ order: resolved.order.input, walletAddress: owner, validity, network }) : planTokenRiotCancelTimeLock({ order: resolved.order.input, configuration: (await config()).authenticated.input, walletAddress: owner, validity, network });
        }
    }
    else if (spec.action === "accept-offer" || spec.action === "cancel-offer") {
        const offer = spec.offer, resolved = await resolve(offer, spec.action === "accept-offer" ? "acceptOffer" : "cancelOffer"), d = resolved.order.datum;
        script = resolved.script;
        review = offer;
        if (d.kind !== "offer" || offer.kind !== "asset" || offer.offeror !== tokenRiotPayToAddress(d.owner) || offer.amountLovelace !== String(resolved.order.input.lovelace) || assetKey(offer.amountAssets) !== assetKey(resolved.order.input.assets) || !offer.targetListing || refId(offer.targetListing) !== refId(d.target))
            throw new Error("Token Riot offer Value or exact target changed.");
        if (spec.action === "cancel-offer")
            pure = planTokenRiotCancelValueOffer({ order: resolved.order.input, walletAddress: ownerWallet(d.owner.payment), network });
        else {
            const listing = spec.listing;
            if (!listing || refId(listing.utxo) !== refId(d.target))
                throw new Error("Token Riot acceptance requires the exact live target listing.");
            const ask = await resolve(listing, "acceptOffer"), ad = ask.order.datum, unit = ask.order.input.assets[0]?.unit;
            if (ad.kind !== "ask" || ask.order.input.assets.length !== 1 || !unit || listing.asset.unit !== unit || listing.asset.policyId + listing.asset.assetName !== unit || listing.asset.quantity !== "1" || listing.seller !== tokenRiotPayToAddress(ad.owner) || offer.policyId + offer.assetName !== unit || spec.assetUnit !== unit)
                throw new Error("Token Riot offer target NFT changed.");
            const plan = planTokenRiotValueOffer({ ask: ask.order.input, offer: resolved.order.input, configuration: (await config()).authenticated.input, walletAddress: ownerWallet(ad.owner.payment), validity, network });
            pure = plan;
            priceAssets = plan.priceAssets;
        }
    }
    else
        throw new Error("Unsupported Token Riot action.");
    const protocol = await client.getProtocolParameters(), outputs: ForeignOutput[] = [];
    const nftLabel = spec.action === "accept-offer" ? "ADA with the offeror's NFT" : "ADA with your NFT";
    for (const output of [...pure.outputs.filter(o => o.label !== "NFT delivery"), ...pure.outputs.filter(o => o.label === "NFT delivery")]) {
        let assets = Assets.fromLovelace(output.lovelace);
        for (const asset of output.assets)
            assets = Assets.merge(assets, Assets.fromHexStrings(asset.unit.slice(0, 56), asset.unit.slice(56), BigInt(asset.quantity), 0n));
        const normalized = normalizeForeignOutput({ address: output.address, assets, label: output.label === "NFT delivery" ? nftLabel : output.label === "Order returned" ? "Returned to you" : output.label }, protocol);
        if (output.exactLovelace && Assets.lovelaceOf(normalized.assets) !== output.lovelace)
            throw new Error("Token Riot's exact seller price is below the protocol minimum UTxO.");
        outputs.push(normalized);
    }
    const total = (label: string) => outputs.filter(o => o.label === label).reduce((sum, o) => sum + Assets.lovelaceOf(o.assets), 0n), returned = outputs.find(o => o.label === "Returned to you");
    const terms: ForeignTerms = { payouts: outputs.filter(o => ["Seller", "Venue fee", "Collection royalties"].includes(o.label)).map(o => ({ address: o.address, lovelace: Assets.lovelaceOf(o.assets).toString(), label: o.label, ...(assetTerms(o.assets).length ? { assets: assetTerms(o.assets) } : {}) })), sellerLovelace: total("Seller").toString(), royaltyLovelace: total("Collection royalties").toString(), venueFeeLovelace: total("Venue fee").toString(), depositLovelace: (returned ? Assets.lovelaceOf(returned.assets) : BigInt(sources[0]!.assets ? Assets.lovelaceOf(sources[0]!.assets) : 0n)).toString(), escrowLovelace: pure.escrowLovelace.toString(), nftDepositLovelace: total(nftLabel).toString() };
    if (termsKey(review.marketTerms) !== termsKey(terms))
        throw new Error("Token Riot payouts or output minima changed. Refresh and review again.");
    if (spec.action === "buy" && (BigInt(spec.listings[0]!.priceLovelace) !== total("Seller") + total("Venue fee") + total("Collection royalties") || assetKey(spec.listings[0]!.priceAssets) !== assetKey(priceAssets)))
        throw new Error("Token Riot prepared ADA funding or payment assets changed.");
    const presentation: Payout[] = [], escrow = sources.reduce((sum, u) => sum + Assets.lovelaceOf(u.assets), 0n);
    let obligations = 0n;
    for (const output of outputs) {
        let side: "info" | "debit" | "credit" = "info";
        if (spec.action === "buy" && output.label !== "ADA with your NFT") {
            side = "debit";
            obligations += Assets.lovelaceOf(output.assets);
        }
        if (spec.action === "accept-offer" && output.label === "Seller" || output.label === "Returned to you")
            side = "credit";
        presentation.push({ address: output.address, lovelace: Assets.lovelaceOf(output.assets).toString(), label: output.label, side, ...(assetTerms(output.assets).length ? { assets: assetTerms(output.assets) } : {}) });
    }
    const extra = outputs.reduce((sum, o) => sum + Assets.lovelaceOf(o.assets), 0n) - escrow - obligations;
    if (extra > 0n)
        presentation.push({ address: wallet.changeAddress, lovelace: extra.toString(), label: "Additional ADA funding", side: "debit" });
    if (payoutKey(intent.payouts.filter(p => p.label !== "Aggro service fee")) !== payoutKey(presentation))
        throw new Error("Token Riot confirmation differs from the complete source Value settlement.");
    let builder = client.newTx().attachScript({ script }).addSigner({ keyHash: KeyHash.fromHex(pure.requiredSigner) });
    for (const spend of pure.spends) {
        const source = sources.find(u => id(u) === refId(spend.ref));
        if (!source)
            throw new Error("Token Riot source missing.");
        builder = builder.collectFrom({ inputs: [source], redeemer: spend.redeemer });
    }
    if (configuration)
        builder = builder.readFrom({ referenceInputs: [configuration.utxo] });
    for (const output of outputs)
        builder = builder.payToAddress({ address: Address.fromBech32(output.address), assets: output.assets, autoMinUtxo: false });
    const service = wallet.expectedServiceLovelace ?? 0n;
    if (service > 0n) {
        if (!wallet.expectedServiceAddress)
            throw new Error("Aggro service recipient unavailable.");
        builder = builder.payToAddress({ address: Address.fromBech32(wallet.expectedServiceAddress), assets: Assets.fromLovelace(service), datum: new InlineDatum.InlineDatum({ data: serviceTag() }), autoMinUtxo: false });
    }
    wallet.operationOutputCount = outputs.length + (service > 0n ? 1 : 0);
    const check = (tx: Transaction.Transaction) => {
        for (const [i, expected] of outputs.entries()) {
            const actual = tx.body.outputs[i];
            if (!actual || Address.toBech32(actual.address) !== expected.address || actual.datumOption || actual.scriptRef || Assets.lovelaceOf(actual.assets) !== Assets.lovelaceOf(expected.assets) || assetKey(assetTerms(actual.assets)) !== assetKey(assetTerms(expected.assets)))
                throw new Error("Finished Token Riot recipient or complete Value changed.");
        }
        if (tx.body.validityIntervalStart == null || tx.body.ttl == null || Time.slotToUnixTime(tx.body.validityIntervalStart, mainnet.slotConfig) !== validity.from || Time.slotToUnixTime(tx.body.ttl, mainnet.slotConfig) !== validity.until)
            throw new Error("Finished Token Riot validity changed.");
        const inputs = [...tx.body.inputs].sort((a, b) => TransactionHash.toHex(a.transactionId).localeCompare(TransactionHash.toHex(b.transactionId)) || Number(a.index - b.index));
        for (const spend of pure.spends) {
            const index = inputs.findIndex(i => TransactionHash.toHex(i.transactionId) === spend.ref.txHash && Number(i.index) === spend.ref.index), redeemer = transactionRedeemers(tx).find(r => r.tag === "spend" && r.index === BigInt(index));
            if (!redeemer || Data.toCBORHex(redeemer.data) !== Data.toCBORHex(spend.redeemer))
                throw new Error("Finished Token Riot action or coupled redeemer changed.");
        }
    };
    const built = await opts.finish(client, builder, wallet, opts.available.filter(u => !u.datumOption && !u.scriptRef), check), tx = Transaction.fromCBORHex(built.cbor);
    check(tx);
    const live = await client.getUtxosByOutRef([...tx.body.inputs]);
    if (live.length !== tx.body.inputs.length || new Set(live.map(id)).size !== live.length || live.some(u => !tx.body.inputs.some(r => id(u) === `${TransactionHash.toHex(r.transactionId)}#${r.index}`)))
        throw new Error("Token Riot input liveness changed before signing.");
    assertTokenRiotInputComposition(live.map(u => ({ address: Address.toBech32(u.address), datumType: u.datumOption?._tag === "InlineDatum" ? "inline" : "other" })), Address.toBech32(sources[0]!.address), sources.length === 2 ? 2 : 1);
    for (const source of sources) {
        const current = live.find(u => id(u) === id(source));
        if (!current || Address.toBech32(current.address) !== Address.toBech32(source.address) || Assets.lovelaceOf(current.assets) !== Assets.lovelaceOf(source.assets) || assetKey(assetTerms(current.assets)) !== assetKey(assetTerms(source.assets)) || authenticateTokenRiotOrder(tokenRiotInputFromUtxo(current), network).datumCbor !== authenticateTokenRiotOrder(tokenRiotInputFromUtxo(source), network).datumCbor)
            throw new Error("Token Riot source Value or datum changed before signing.");
    }
    if (configuration) {
        const current = await resolveTokenRiotConfiguration(client, network, cache);
        if (id(current.utxo) !== id(configuration.utxo) || current.authenticated.datumCbor !== configuration.authenticated.datumCbor || Assets.lovelaceOf(current.utxo.assets) !== Assets.lovelaceOf(configuration.utxo.assets) || assetKey(assetTerms(current.utxo.assets)) !== assetKey(assetTerms(configuration.utxo.assets)) || !tx.body.referenceInputs?.some(r => `${TransactionHash.toHex(r.transactionId)}#${r.index}` === id(current.utxo)) || tx.body.inputs.some(r => `${TransactionHash.toHex(r.transactionId)}#${r.index}` === id(current.utxo)))
            throw new Error("Token Riot live configuration changed before signing.");
    }
    return built;
}
