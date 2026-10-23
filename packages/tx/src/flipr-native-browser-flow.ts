import { fliprNativeSourceManifest } from "./flipr-native-value.ts";
import { transactionValidityDeadline } from "./transaction-validity.ts";
import { marketOrderManifestKey } from "./market-order-manifest.ts";
import { Address, Assets, Data, DatumHash, KeyHash, ScriptHash, Time, Transaction, TransactionBody, TransactionHash, TransactionInput, TxOut, mainnet, type UTxO } from "@evolution-sdk/evolution";
import { marketProfileByHash, marketProfileCan, type Listing, type Payout, type TxBuildSpec, type TxIntent } from "@aggro/types";
import type { ProtocolParameters } from "@evolution-sdk/evolution/sdk/provider/Provider";
import type { BuildWallet, BuiltTx, finishTransaction } from "./build-tx.ts";
import type { ChainClient } from "./evolution.ts";
import type { NetworkId } from "./network.ts";
import { approvedFeeAuthorizationKeys } from "./approved-release.ts";
import { authenticateDatum, datumWitnessPreimages, decodeDatumTransaction, serializeDatumTransaction, transactionRedeemers, type AuthenticatedDatum } from "./datum-witness.ts";
import { assertPreparedForeignTerms, normalizeForeignOutput, type ForeignOutput, type ForeignSettlement } from "./foreign-settlement.ts";
import { authenticateFliprNativeOrder, normalizeFliprNativeBuy, planFliprNativePurchase, type FliprNativeBuyPlan, type FliprNativeOrderInput } from "./flipr-native.ts";
import { FLIPR_HASHES } from "./flipr-purchase.ts";
import { assertLegacyFeeReceipt, legacyFeePolicy } from "./legacy-fee-authorization.ts";
import { serviceTag } from "./plutus-data.ts";
import { addressFromPaymentStake, contractRelease, paymentKeyHashHex } from "./scripts.ts";
import { resolveVenueScript } from "./venue-spend.ts";

type PlannedOutput = ForeignOutput & { hashDatum?: string };
export type FliprNativeSettlement = ForeignSettlement & { plan: FliprNativeBuyPlan; source: FliprNativeOrderInput; witness: AuthenticatedDatum };
export type FliprNativeOperation = {
  utxo: UTxO.UTxO;
  settlement: FliprNativeSettlement;
  outputs: PlannedOutput[];
  serviceAddress: string;
  serviceLovelace: bigint;
  authorizationKey: string;
  validity: { from: bigint; until: bigint };
};
const id = (ref: { transactionId: TransactionHash.TransactionHash; index: bigint }) => `${TransactionHash.toHex(ref.transactionId)}#${ref.index}`;
const assetsOf = (assets: Assets.Assets) => Assets.getUnits(assets).filter(unit => unit !== "lovelace").sort().map(unit => ({ unit, quantity: Assets.getByUnit(assets, unit).toString() }));
const sameAssets = (a: Assets.Assets, b: Assets.Assets) => Assets.getUnits(a).length === Assets.getUnits(b).length && Assets.getUnits(a).every(unit => Assets.getByUnit(a, unit) === Assets.getByUnit(b, unit));
const assetKey = (assets: readonly { unit: string; quantity: string }[] | undefined) => JSON.stringify([...(assets ?? [])].sort((a, b) => a.unit.localeCompare(b.unit)));
const payoutKey = (payouts: readonly Payout[]) => JSON.stringify(payouts.map(p => ({ address: p.address, lovelace: p.lovelace, assets: assetKey(p.assets), label: p.label ?? "", side: p.side ?? "" })));
function ordinary(utxo: UTxO.UTxO, wallet: BuildWallet): boolean {
  return utxo.address.networkId === 1 && utxo.address.paymentCredential._tag === "KeyHash" && !utxo.datumOption && !utxo.scriptRef && [wallet.changeAddress, ...(wallet.addresses ?? [])].includes(Address.toBech32(utxo.address));
}

/** Dispatch the fixed-unit native buy and independently typed C1 owner branch.
 * New listings and offers remain Aggro-only. */
export function isFliprNativeBuild(spec: TxBuildSpec): boolean {
  return (spec.action === "buy" || spec.action === "unlist") && spec.listings.some(order => order.marketProfile === "flipr-v2" && (order.nativePrice !== undefined || (order.priceAssets?.length ?? 0) > 0 || order.recoveryOnly));
}

export function fliprNativeSourceFromUtxo(utxo: UTxO.UTxO, witness: AuthenticatedDatum, network: NetworkId): FliprNativeOrderInput {
  if (utxo.index < 0n || utxo.index > 65535n || utxo.scriptRef || utxo.datumOption?._tag !== "DatumHash" || DatumHash.toHex(utxo.datumOption) !== witness.hash) throw new Error("Flipr native buy requires its original hash datum and attached V1 program.");
  const authenticated = authenticateDatum(witness.cbor, witness.hash);
  return { profile: "flipr-v2", sourceAddress: Address.toBech32(utxo.address), sourceRef: { txHash: TransactionHash.toHex(utxo.transactionId), index: Number(utxo.index) }, datumType: "hash", datumCbor: authenticated.cbor, datumHash: authenticated.hash, inputLovelace: Assets.lovelaceOf(utxo.assets), inputAssets: assetsOf(utxo.assets), network };
}

/** Native quantities stay in priceAssets. price is only the additional ADA for
 * payment outputs/refund minima; the NFT/receipt deposit remains separate. */
export function planFliprNativeSettlement(input: { utxo: UTxO.UTxO; witness: AuthenticatedDatum; buyerAddress: string; network: NetworkId; protocol: ProtocolParameters; authorizationKey: string }): FliprNativeSettlement {
  const source = fliprNativeSourceFromUtxo(input.utxo, input.witness, input.network);
  const pure = planFliprNativePurchase({ ...source, buyerAddress: input.buyerAddress });
  const plan = normalizeFliprNativeBuy(pure, input.protocol, input.authorizationKey), unit = plan.datum.policyId + plan.datum.assetName;
  if (plan.priceAssets[0]!.unit === unit || approvedFeeAuthorizationKeys(input.network).map(legacyFeePolicy).some(policy => plan.priceAssets[0]!.unit.startsWith(policy))) throw new Error("Flipr native consideration cannot be the source NFT or a fee authorization receipt.");
  const normalized: ForeignOutput[] = plan.payouts.map(payout => {
    let assets = Assets.fromLovelace(payout.lovelace);
    for (const asset of payout.assets) assets = Assets.merge(assets, Assets.fromHexStrings(asset.unit.slice(0, 56), asset.unit.slice(56), BigInt(asset.quantity), 0n));
    return { address: payout.address, assets, label: payout.label === "NFT delivery" ? "ADA with your NFT" : payout.label };
  });
  const outputs = normalized.filter(output => output.label !== "ADA with your NFT"), nftOutput = normalized.find(output => output.label === "ADA with your NFT");
  if (!nftOutput || !plan.receipt) throw new Error("Flipr native purchase is missing its NFT and private receipt delivery.");
  const total = (label: string) => outputs.filter(output => output.label === label).reduce((sum, output) => sum + Assets.lovelaceOf(output.assets), 0n);
  const seller = total("Seller"), royalty = total("Collection royalties"), venueFee = total("Venue fee"), deposit = total("Source escrow returned to owner");
  return { source, witness: authenticateDatum(source.datumCbor, source.datumHash), plan, outputs, nftOutput, price: plan.priceLovelace, seller, royalty, venueFee, deposit, nftDeposit: plan.nftDepositLovelace,
    terms: { payouts: outputs.filter(output => output.label !== "Source escrow returned to owner").map(output => ({ address: output.address, lovelace: Assets.lovelaceOf(output.assets).toString(), label: output.label, assets: assetsOf(output.assets) })), sellerLovelace: seller.toString(), royaltyLovelace: royalty.toString(), venueFeeLovelace: venueFee.toString(), depositLovelace: deposit.toString(), escrowLovelace: plan.sourceLovelace.toString(), nftDepositLovelace: plan.nftDepositLovelace.toString() } };
}

/** Exact preparation presentation. Escrow is informational; only its minimum
 * top-up and the NFT/receipt output need additional wallet ADA. */
export function fliprNativePresentation(settlement: FliprNativeSettlement): Payout[] {
  const payouts: Payout[] = settlement.outputs.map(output => ({ address: output.address, lovelace: Assets.lovelaceOf(output.assets).toString(), label: output.label, side: output.label === "Source escrow returned to owner" ? "info" : "debit", ...(assetsOf(output.assets).length ? { assets: assetsOf(output.assets) } : {}) }));
  const refundTopUp = settlement.deposit - settlement.plan.sourceLovelace;
  if (refundTopUp > 0n) payouts.push({ address: addressFromPaymentStake(settlement.plan.datum.owner, null, "mainnet"), lovelace: refundTopUp.toString(), label: "Additional ADA funding", side: "debit" });
  payouts.push({ address: settlement.plan.buyerAddress, lovelace: settlement.nftDeposit.toString(), label: "ADA with your NFT", side: "debit" });
  return payouts;
}

function assertPrepared(order: Listing, settlement: FliprNativeSettlement): void {
  if (settlement.source.inputAssets.length > 1 && (!order.marketOrder || marketOrderManifestKey(order.marketOrder) !== marketOrderManifestKey(fliprNativeSourceManifest(settlement.source)))) throw new Error("Flipr complete source review differs from its authenticated maker escrow.");
  const d = settlement.plan.datum, native = order.nativePrice;
  if (!native || native.policyId !== d.paymentPolicyId || native.assetName !== d.paymentAssetName || native.quantity !== d.quantity.toString() || native.anyToken !== false || assetKey(order.priceAssets) !== assetKey(settlement.plan.priceAssets)) throw new Error("Flipr native unit or raw quantity changed after confirmation.");
  const unit = d.policyId + d.assetName;
  if (order.recoveryOnly || order.asset.unit !== unit || order.asset.policyId + order.asset.assetName !== unit || order.asset.quantity !== "1" || order.collectionPolicyId !== d.policyId || order.seller !== addressFromPaymentStake(d.owner, null, "mainnet") || order.marketOwnerKey !== d.owner) throw new Error("Flipr native source NFT or owner changed after confirmation.");
  assertPreparedForeignTerms(order, settlement);
}

export async function buildFliprNativeOperation(input: { client: ChainClient; network: NetworkId; wallet: BuildWallet; available: UTxO.UTxO[]; intent: TxIntent; finish: typeof finishTransaction }): Promise<BuiltTx> {
  const spec = input.intent.build;
  if (spec?.action === "unlist" && isFliprNativeBuild(spec)) return buildFliprNativeRecoveryOperation(input);
  if (!spec || !isFliprNativeBuild(spec) || spec.action !== "buy" || spec.listings.length !== 1 || input.network !== "mainnet") throw new Error("Flipr native buy requires one exact mainnet source.");
  const order = spec.listings[0]!, ref = order.utxo, { client, wallet } = input;
  if (!/^[a-f0-9]{64}$/.test(ref.txHash) || !Number.isSafeInteger(ref.index) || ref.index < 0 || ref.index > 65535) throw new Error("Invalid Flipr native source reference.");
  const rows = await client.getUtxosByOutRef([new TransactionInput.TransactionInput({ transactionId: TransactionHash.fromHex(ref.txHash), index: BigInt(ref.index) })]), utxo = rows[0];
  if (rows.length !== 1 || !utxo || id(utxo) !== `${ref.txHash}#${ref.index}` || utxo.datumOption?._tag !== "DatumHash" || !client.datumByHash) throw new Error("Flipr native source or original datum is unavailable.");
  const catalog = marketProfileByHash(FLIPR_HASHES["flipr-v2"], "PlutusV1", input.network);
  if (!catalog || catalog.id !== "flipr-v2" || catalog.venue !== order.venue || order.marketProfile !== catalog.id || order.marketAddress !== Address.toBech32(utxo.address) || !marketProfileCan(catalog.id, "buy")) throw new Error("Flipr native deployment or action differs from its approved profile.");
  const release = contractRelease(input.network), authorizationKey = wallet.feeQuote?.feeAuthorizationKeyHash;
  if (release.serviceFeeVersion !== "holder-v1" || !authorizationKey || authorizationKey !== release.feeAuthorizationKeyHash || wallet.operationServiceRequired !== true || wallet.expectedServiceAddress !== release.serviceAddress || wallet.expectedServiceLovelace === undefined || wallet.expectedServiceLovelace < 0n || wallet.expectedServiceLovelace > 0xffffffffffffffffn) throw new Error("Flipr native buy requires its pinned holder-v1 private fee quote.");
  const witness = authenticateDatum((await client.datumByHash(DatumHash.toHex(utxo.datumOption))).cbor, DatumHash.toHex(utxo.datumOption));
  const settlement = planFliprNativeSettlement({ utxo, witness, buyerAddress: wallet.changeAddress, network: input.network, protocol: await client.getProtocolParameters(), authorizationKey });
  assertPrepared(order, settlement);
  if (payoutKey(input.intent.payouts.filter(payout => payout.label !== "Aggro service fee")) !== payoutKey(fliprNativePresentation(settlement))) throw new Error("Flipr native confirmation differs from its complete Value settlement.");
  const script = await resolveVenueScript(client, utxo, new Map(), input.network);
  if (script._tag !== "PlutusV1" || ScriptHash.toHex(ScriptHash.fromScript(script)) !== FLIPR_HASHES["flipr-v2"]) throw new Error("Flipr native buy requires its exact deployed V1 program.");
  if (!client.getCurrentTime) throw new Error("Flipr native buy requires the authoritative chain clock.");
  const now = await client.getCurrentTime(), expiry = transactionValidityDeadline(now, wallet.feeQuote, input.network), from = now / 1000n * 1000n, until = expiry / 1000n * 1000n;
  if (until <= now) throw new Error("Flipr native quote expired before construction.");
  const outputs: PlannedOutput[] = [...settlement.outputs, settlement.nftOutput!], serviceAddress = release.serviceAddress, serviceLovelace = wallet.expectedServiceLovelace;
  if (outputs.some(output => output.address === serviceAddress) || [wallet.changeAddress, ...(wallet.addresses ?? [])].includes(serviceAddress)) throw new Error("Flipr native service address aliases a payout or wallet address.");
  if (serviceLovelace > 0n) outputs.push({ address: serviceAddress, assets: Assets.fromLovelace(serviceLovelace), label: "Aggro service fee", hashDatum: DatumHash.toHex(Data.toDatumHash(serviceTag())) });
  const receipt = settlement.plan.receipt!;
  let builder = client.newTx().collectFrom({ inputs: [utxo], redeemer: settlement.plan.redeemer }).attachScript({ script }).addSigner({ keyHash: KeyHash.fromHex(settlement.plan.requiredSigner) }).attachScript({ script: receipt.script }).mintAssets({ assets: Assets.fromHexStrings(receipt.policy, receipt.unit.slice(56), 1n, 0n) });
  for (const output of outputs) builder = builder.payToAddress({ address: Address.fromBech32(output.address), assets: output.assets, datum: output.hashDatum ? DatumHash.fromHex(output.hashDatum) : undefined, autoMinUtxo: false });
  const spends = wallet.operationWalletSpends ??= new Map<string, Set<string>>(), payment = settlement.plan.priceAssets[0]!;
  let funded = 0n;
  for (const candidate of input.available.filter(utxo => ordinary(utxo, wallet) && Assets.getByUnit(utxo.assets, payment.unit) > 0n).sort((a, b) => id(a).localeCompare(id(b)))) {
    if (funded >= BigInt(payment.quantity)) break;
    if (spends.has(id(candidate))) throw new Error("Flipr native funding input was already selected by another operation.");
    builder = builder.collectFrom({ inputs: [candidate] });
    spends.set(id(candidate), new Set([payment.unit]));
    funded += Assets.getByUnit(candidate.assets, payment.unit);
  }
  if (funded < BigInt(payment.quantity)) throw new Error("Connected wallet lacks the exact Flipr native consideration.");
  wallet.operationForeign = true; wallet.operationValidity = { from, until }; wallet.operationDatums = [settlement.witness]; wallet.operationOutputCount = outputs.length;
  wallet.operationLegacySettlement = { kind: "buy", source: utxo, datumHash: witness.hash, signer: settlement.plan.requiredSigner, redeemer: settlement.plan.redeemer, receipt };
  const operation: FliprNativeOperation = { utxo, settlement, outputs, serviceAddress, serviceLovelace, authorizationKey, validity: { from, until } };
  const built = await input.finish(client, builder, wallet, input.available.filter(utxo => ordinary(utxo, wallet)));
  const tx = decodeDatumTransaction(built.cbor);
  if (TransactionHash.toHex(TransactionBody.toHash(tx.body)) !== built.hash) throw new Error("Flipr native final body hash changed.");
  await assertFinalFliprNativeOperation(client, tx, wallet, operation);
  return built;
}

export type FliprNativeRecoverySettlement = ForeignSettlement & { source: FliprNativeOrderInput; witness: AuthenticatedDatum; owner: string; actorAddress: string; redeemer: Data.Constr; recoveryOnly: boolean };
export type FliprNativeRecoveryOperation = { utxo: UTxO.UTxO; settlement: FliprNativeRecoverySettlement; validity: { from: bigint; until: bigint } };

/** C1 authenticates typed fields and authority without applying C0 economics.
 * Every escrow asset returns; negative/zero price or fee terms grant no buy. */
export function planFliprNativeRecoverySettlement(input: { utxo: UTxO.UTxO; witness: AuthenticatedDatum; ownerAddress: string; network: NetworkId; protocol: ProtocolParameters }): FliprNativeRecoverySettlement {
  const source = fliprNativeSourceFromUtxo(input.utxo, input.witness, input.network), address = Address.fromBech32(source.sourceAddress), data = authenticateDatum(source.datumCbor, source.datumHash).data;
  if (input.network !== "mainnet" || address.networkId !== 1 || address.paymentCredential._tag !== "ScriptHash" || ScriptHash.toHex(address.paymentCredential) !== FLIPR_HASHES["flipr-v2"] || !(data instanceof Data.Constr) || data.index !== 0n || data.fields.length !== 10) throw new Error("Flipr native recovery requires its exact mainnet typed deployment.");
  const fields = data.fields;
  if ([0, 2, 4, 6, 8].some(index => !(fields[index] instanceof Uint8Array) || fields[index].length !== 28) || [3, 7].some(index => !(fields[index] instanceof Uint8Array) || fields[index].length > 32) || [1, 5, 9].some(index => typeof fields[index] !== "bigint")) throw new Error("Malformed typed native Flipr recovery datum.");
  const owner = Array.from(fields[0] as Uint8Array, byte => byte.toString(16).padStart(2, "0")).join(""), actor = Address.fromBech32(input.ownerAddress);
  if (actor.networkId !== 1 || actor.paymentCredential._tag !== "KeyHash" || KeyHash.toHex(actor.paymentCredential) !== owner) throw new Error("Flipr native cancellation requires its owner payment key.");
  if (source.inputLovelace <= 0n || source.inputLovelace > 0xffffffffffffffffn || source.inputAssets.length > 256 || source.inputAssets.some(asset => !/^[a-f0-9]{56}(?:[a-f0-9]{2}){0,32}$/.test(asset.unit) || !/^[1-9][0-9]*$/.test(asset.quantity) || BigInt(asset.quantity) > 0xffffffffffffffffn) || new Set(source.inputAssets.map(asset => asset.unit)).size !== source.inputAssets.length) throw new Error("Flipr native recovery source Value is invalid.");
  let value = Assets.fromLovelace(source.inputLovelace);
  for (const asset of source.inputAssets) value = Assets.merge(value, Assets.fromHexStrings(asset.unit.slice(0, 56), asset.unit.slice(56), BigInt(asset.quantity), 0n));
  const output = normalizeForeignOutput({ address: input.ownerAddress, assets: value, label: "Returned to you" }, input.protocol), deposit = Assets.lovelaceOf(output.assets);
  let recoveryOnly = true;
  try { const datum = authenticateFliprNativeOrder(source); recoveryOnly = datum.policyId + datum.assetName === datum.paymentPolicyId + datum.paymentAssetName; } catch { /* Typed owner cancellation remains separate from purchase admission. */ }
  return { source, witness: authenticateDatum(source.datumCbor, source.datumHash), owner, actorAddress: input.ownerAddress, redeemer: new Data.Constr({ index: 1n, fields: [] }), recoveryOnly, outputs: [output], price: 0n, seller: 0n, royalty: 0n, venueFee: 0n, deposit, nftDeposit: 0n, terms: { payouts: [], sellerLovelace: "0", royaltyLovelace: "0", venueFeeLovelace: "0", depositLovelace: deposit.toString(), escrowLovelace: source.inputLovelace.toString(), nftDepositLovelace: "0" } };
}

export function fliprNativeRecoveryPresentation(settlement: FliprNativeRecoverySettlement, changeAddress: string): Payout[] {
  const payouts: Payout[] = [{ address: settlement.actorAddress, lovelace: settlement.deposit.toString(), assets: assetsOf(settlement.outputs[0]!.assets), label: "Returned to you", side: "info" }];
  const topUp = settlement.deposit - settlement.source.inputLovelace;
  if (topUp > 0n) payouts.push({ address: changeAddress, lovelace: topUp.toString(), label: "Additional output funding", side: "debit" });
  return payouts;
}

async function buildFliprNativeRecoveryOperation(input: { client: ChainClient; network: NetworkId; wallet: BuildWallet; available: UTxO.UTxO[]; intent: TxIntent; finish: typeof finishTransaction }): Promise<BuiltTx> {
  const spec = input.intent.build, { client, wallet } = input;
  if (spec?.action !== "unlist" || spec.listings.length !== 1 || input.network !== "mainnet") throw new Error("Native Flipr cancellation requires one mainnet source.");
  const order = spec.listings[0]!, ref = order.utxo;
  if (!/^[a-f0-9]{64}$/.test(ref.txHash) || !Number.isSafeInteger(ref.index) || ref.index < 0 || ref.index > 65535 || wallet.feeQuote || wallet.operationServiceRequired !== false || wallet.expectedServiceLovelace !== 0n) throw new Error("Native Flipr cancellation requires an exact source and no service fee or fee authority.");
  const rows = await client.getUtxosByOutRef([new TransactionInput.TransactionInput({ transactionId: TransactionHash.fromHex(ref.txHash), index: BigInt(ref.index) })]), utxo = rows[0];
  if (rows.length !== 1 || !utxo || id(utxo) !== `${ref.txHash}#${ref.index}` || utxo.datumOption?._tag !== "DatumHash" || !client.datumByHash) throw new Error("Native Flipr cancellation source is no longer live.");
  const catalog = marketProfileByHash(FLIPR_HASHES["flipr-v2"], "PlutusV1", input.network);
  if (!catalog || !marketProfileCan(catalog.id, "unlist") || catalog.id !== order.marketProfile || catalog.venue !== order.venue || order.marketAddress !== Address.toBech32(utxo.address)) throw new Error("Native Flipr cancellation deployment is not approved.");
  const witness = authenticateDatum((await client.datumByHash(DatumHash.toHex(utxo.datumOption))).cbor, DatumHash.toHex(utxo.datumOption));
  const ownerAddress = [wallet.changeAddress, ...(wallet.addresses ?? [])].find(address => paymentKeyHashHex(address) === order.marketOwnerKey);
  if (!ownerAddress) throw new Error("This wallet does not control the native Flipr owner payment key.");
  const settlement = planFliprNativeRecoverySettlement({ utxo, witness, ownerAddress, network: input.network, protocol: await client.getProtocolParameters() });
  if (settlement.recoveryOnly) {
    if (order.nativePrice || order.priceAssets?.length) throw new Error("Native Flipr recovery-only source cannot advertise purchase consideration.");
  } else {
    const native = authenticateFliprNativeOrder(settlement.source), expected = [{ unit: native.paymentPolicyId + native.paymentAssetName, quantity: native.quantity.toString() }];
    if (settlement.source.inputAssets.length > 1 && (!order.marketOrder || marketOrderManifestKey(order.marketOrder) !== marketOrderManifestKey(fliprNativeSourceManifest(settlement.source)))) throw new Error("Flipr complete source review differs from its authenticated maker escrow.");
    if (!order.nativePrice || order.nativePrice.policyId !== native.paymentPolicyId || order.nativePrice.assetName !== native.paymentAssetName || order.nativePrice.quantity !== native.quantity.toString() || order.nativePrice.anyToken !== false || assetKey(order.priceAssets) !== assetKey(expected)) throw new Error("Native Flipr cancellation consideration changed after review.");
  }
  const quantity = Assets.getByUnit(utxo.assets, order.asset.unit);
  if (order.marketOwnerKey !== settlement.owner || order.seller !== addressFromPaymentStake(settlement.owner, null, "mainnet") || !!order.recoveryOnly !== settlement.recoveryOnly || order.asset.unit !== order.asset.policyId + order.asset.assetName || order.collectionPolicyId !== order.asset.policyId || quantity <= 0n || quantity.toString() !== order.asset.quantity) throw new Error("Native Flipr cancellation source Value, owner or recovery mode changed.");
  assertPreparedForeignTerms(order, settlement);
  if (payoutKey(input.intent.payouts) !== payoutKey(fliprNativeRecoveryPresentation(settlement, wallet.changeAddress))) throw new Error("Native Flipr cancellation confirmation differs from its full source Value.");
  const script = await resolveVenueScript(client, utxo, new Map(), input.network);
  if (script._tag !== "PlutusV1" || ScriptHash.toHex(ScriptHash.fromScript(script)) !== FLIPR_HASHES["flipr-v2"]) throw new Error("Native Flipr cancellation program changed.");
  if (!client.getCurrentTime) throw new Error("Native Flipr cancellation requires the authoritative chain clock.");
  const now = await client.getCurrentTime(), from = now / 1000n * 1000n, until = (now + 300_000n) / 1000n * 1000n;
  let builder = client.newTx().collectFrom({ inputs: [utxo], redeemer: settlement.redeemer }).attachScript({ script }).addSigner({ keyHash: KeyHash.fromHex(settlement.owner) });
  for (const output of settlement.outputs) builder = builder.payToAddress({ address: Address.fromBech32(output.address), assets: output.assets, autoMinUtxo: false });
  wallet.operationForeign = true; wallet.operationValidity = { from, until }; wallet.operationDatums = [settlement.witness]; wallet.operationOutputCount = settlement.outputs.length;
  wallet.operationLegacySettlement = { kind: "fill", source: utxo, datumHash: witness.hash, signer: settlement.owner, redeemer: settlement.redeemer };
  const built = await input.finish(client, builder, wallet, input.available.filter(utxo => ordinary(utxo, wallet))), tx = decodeDatumTransaction(built.cbor);
  if (TransactionHash.toHex(TransactionBody.toHash(tx.body)) !== built.hash) throw new Error("Native Flipr cancellation body hash changed.");
  await assertFinalFliprNativeRecoveryOperation(client, tx, wallet, { utxo, settlement, validity: { from, until } });
  return built;
}

export async function assertFinalFliprNativeRecoveryOperation(client: ChainClient, tx: Transaction.Transaction, wallet: BuildWallet, operation: FliprNativeRecoveryOperation): Promise<void> {
  const sourceId = id(operation.utxo), original = operation.settlement.source;
  if (wallet.feeQuote || wallet.operationServiceRequired !== false || wallet.expectedServiceLovelace !== 0n || tx.body.mint || tx.witnessSet.nativeScripts?.length || tx.body.referenceInputs?.length || tx.body.requiredSigners?.length !== 1 || KeyHash.toHex(tx.body.requiredSigners[0]!) !== operation.settlement.owner || tx.body.validityIntervalStart == null || tx.body.ttl == null || Time.slotToUnixTime(tx.body.validityIntervalStart, mainnet.slotConfig) !== operation.validity.from || Time.slotToUnixTime(tx.body.ttl, mainnet.slotConfig) !== operation.validity.until || [...tx.body.outputs, ...(tx.body.collateralReturn ? [tx.body.collateralReturn] : [])].some(output => output.address.networkId !== 1 || output.address.paymentCredential._tag !== "KeyHash" || output.datumOption || output.scriptRef)) throw new Error("Native Flipr cancellation must remain service-free with one owner and ordinary V1 outputs.");
  const refs = [...new Map([...tx.body.inputs, ...(tx.body.collateralInputs ?? [])].map(ref => [id(ref), ref])).values()], live = await client.getUtxosByOutRef(refs);
  if (new Set(tx.body.inputs.map(id)).size !== tx.body.inputs.length || live.length !== refs.length || new Set(live.map(id)).size !== refs.length || live.some(utxo => !refs.some(ref => id(ref) === id(utxo)))) throw new Error("Native Flipr cancellation input liveness changed.");
  const source = live.find(utxo => id(utxo) === sourceId);
  if (!source || !tx.body.inputs.some(ref => id(ref) === sourceId) || tx.body.collateralInputs?.some(ref => id(ref) === sourceId) || source.datumOption?._tag !== "DatumHash" || DatumHash.toHex(source.datumOption) !== original.datumHash || Address.toBech32(source.address) !== original.sourceAddress || source.scriptRef || !sameAssets(source.assets, operation.utxo.assets) || live.some(utxo => id(utxo) !== sourceId && !ordinary(utxo, wallet))) throw new Error("Native Flipr cancellation requires its unchanged source and ordinary owner-wallet funding.");
  if (!client.datumByHash || authenticateDatum((await client.datumByHash(original.datumHash)).cbor, original.datumHash).cbor !== original.datumCbor) throw new Error("Native Flipr cancellation original datum changed.");
  const expected = planFliprNativeRecoverySettlement({ utxo: source, witness: operation.settlement.witness, ownerAddress: operation.settlement.actorAddress, network: "mainnet", protocol: await client.getProtocolParameters() }), output = tx.body.outputs[0];
  if (!output || Address.toBech32(output.address) !== expected.actorAddress || !sameAssets(output.assets, expected.outputs[0]!.assets) || tx.body.outputs.slice(1).some(output => Address.toBech32(output.address) !== wallet.changeAddress || output.datumOption || output.scriptRef)) throw new Error("Native Flipr cancellation must return the complete source Value to its owner.");
  const redeemers = transactionRedeemers(tx), index = tx.body.inputs.findIndex(ref => id(ref) === sourceId), redeemer = redeemers[0]?.data;
  if (redeemers.length !== 1 || redeemers[0]!.tag !== "spend" || redeemers[0]!.index !== BigInt(index) || !(redeemer instanceof Data.Constr) || redeemer.index !== 1n || redeemer.fields.length !== 0) throw new Error("Native Flipr cancellation requires the exact C1 branch.");
  const scripts = tx.witnessSet.plutusV1Scripts ?? [], datums = datumWitnessPreimages(serializeDatumTransaction(tx));
  if (scripts.length !== 1 || ScriptHash.toHex(ScriptHash.fromScript(scripts[0]!)) !== FLIPR_HASHES["flipr-v2"] || tx.witnessSet.plutusV2Scripts?.length || tx.witnessSet.plutusV3Scripts?.length || datums.length !== 1 || datums[0] !== original.datumCbor) throw new Error("Native Flipr cancellation exact program or wire preimage changed.");
  const balance = new Map<string, bigint>(), add = (assets: Assets.Assets, sign: bigint) => { for (const unit of Assets.getUnits(assets)) balance.set(unit, (balance.get(unit) ?? 0n) + sign * Assets.getByUnit(assets, unit)); };
  for (const ref of tx.body.inputs) add(live.find(utxo => id(utxo) === id(ref))!.assets, 1n);
  for (const output of tx.body.outputs) add(output.assets, -1n);
  balance.set("lovelace", (balance.get("lovelace") ?? 0n) - tx.body.fee);
  if ([...balance.values()].some(quantity => quantity !== 0n)) throw new Error("Native Flipr cancellation does not conserve complete input/output Value.");
}

/** Reconstruct every native/ADA output from the live authenticated source.
 * The pinned V1 program omits buyer delivery and full escrow conservation. */
export async function assertFinalFliprNativeOperation(client: ChainClient, tx: Transaction.Transaction, wallet: BuildWallet, operation: FliprNativeOperation): Promise<void> {
  const sourceId = id(operation.utxo), original = operation.settlement.source, plan = operation.settlement.plan;
  const validOutput = (output: TxOut.TransactionOutput) => output.address.networkId === 1 && output.address.paymentCredential._tag === "KeyHash" && !output.scriptRef && (output.datumOption === undefined || output.datumOption._tag === "DatumHash" && Address.toBech32(output.address) === operation.serviceAddress && DatumHash.toHex(output.datumOption) === DatumHash.toHex(Data.toDatumHash(serviceTag())));
  if (wallet.operationLegacy || tx.body.referenceInputs?.length || tx.body.requiredSigners?.length !== 1 || KeyHash.toHex(tx.body.requiredSigners[0]!) !== plan.requiredSigner || tx.body.validityIntervalStart == null || tx.body.ttl == null || Time.slotToUnixTime(tx.body.validityIntervalStart, mainnet.slotConfig) !== operation.validity.from || Time.slotToUnixTime(tx.body.ttl, mainnet.slotConfig) !== operation.validity.until || [...tx.body.outputs, ...(tx.body.collateralReturn ? [tx.body.collateralReturn] : [])].some(output => !validOutput(output))) throw new Error("Flipr native final buyer, validity or V1 composition changed.");
  const refs = [...new Map([...tx.body.inputs, ...(tx.body.collateralInputs ?? [])].map(ref => [id(ref), ref])).values()], live = await client.getUtxosByOutRef(refs);
  if (new Set(tx.body.inputs.map(id)).size !== tx.body.inputs.length || live.length !== refs.length || new Set(live.map(id)).size !== refs.length || live.some(utxo => !refs.some(ref => id(ref) === id(utxo)))) throw new Error("Flipr native live input set changed before signing.");
  const source = live.find(utxo => id(utxo) === sourceId);
  if (!source || !tx.body.inputs.some(ref => id(ref) === sourceId) || tx.body.collateralInputs?.some(ref => id(ref) === sourceId) || source.datumOption?._tag !== "DatumHash" || DatumHash.toHex(source.datumOption) !== original.datumHash || Address.toBech32(source.address) !== original.sourceAddress || source.scriptRef || !sameAssets(source.assets, operation.utxo.assets) || live.some(utxo => id(utxo) !== sourceId && !ordinary(utxo, wallet))) throw new Error("Flipr native requires its unchanged source and ordinary connected-wallet funding/collateral.");
  if (!client.datumByHash || authenticateDatum((await client.datumByHash(original.datumHash)).cbor, original.datumHash).cbor !== original.datumCbor) throw new Error("Flipr native original datum preimage changed.");
  const expected = planFliprNativeSettlement({ utxo: source, witness: operation.settlement.witness, buyerAddress: wallet.changeAddress, network: "mainnet", protocol: await client.getProtocolParameters(), authorizationKey: operation.authorizationKey });
  const expectedOutputs: PlannedOutput[] = [...expected.outputs, expected.nftOutput!, ...(operation.serviceLovelace > 0n ? [{ address: operation.serviceAddress, assets: Assets.fromLovelace(operation.serviceLovelace), label: "Aggro service fee", hashDatum: DatumHash.toHex(Data.toDatumHash(serviceTag())) }] : [])];
  for (const [index, output] of expectedOutputs.entries()) {
    const actual = tx.body.outputs[index];
    if (!actual || Address.toBech32(actual.address) !== output.address || !sameAssets(actual.assets, output.assets) || (output.hashDatum ? actual.datumOption?._tag !== "DatumHash" || DatumHash.toHex(actual.datumOption) !== output.hashDatum : actual.datumOption !== undefined)) throw new Error("Flipr native final recipient, complete Value or escrow refund changed.");
  }
  if (tx.body.outputs.slice(expectedOutputs.length).some(output => Address.toBech32(output.address) !== wallet.changeAddress || output.datumOption || output.scriptRef)) throw new Error("Flipr native excess funding must return to ordinary active wallet change.");
  if (tx.body.outputs.filter(output => Address.toBech32(output.address) === operation.serviceAddress).length !== (operation.serviceLovelace > 0n ? 1 : 0)) throw new Error("Flipr native service fee differs from the exact quote.");
  const unit = plan.datum.policyId + plan.datum.assetName, delivery = tx.body.outputs[expected.outputs.length]!;
  if (tx.body.outputs.filter(output => Assets.getByUnit(output.assets, unit) !== 0n).length !== 1 || Assets.getByUnit(delivery.assets, unit) !== 1n || live.some(utxo => id(utxo) !== sourceId && Assets.getByUnit(utxo.assets, unit) !== 0n)) throw new Error("Flipr native source NFT must be delivered exactly once to the buyer.");
  assertLegacyFeeReceipt(tx, expected.plan.receipt!, delivery);
  const redeemers = transactionRedeemers(tx), index = tx.body.inputs.findIndex(ref => id(ref) === sourceId), redeemer = redeemers[0]?.data;
  if (redeemers.length !== 1 || redeemers[0]!.tag !== "spend" || redeemers[0]!.index !== BigInt(index) || !(redeemer instanceof Data.Constr) || redeemer.index !== 0n || redeemer.fields.length !== 0) throw new Error("Flipr native canonical spending redeemer changed.");
  const scripts = tx.witnessSet.plutusV1Scripts ?? [], datums = datumWitnessPreimages(serializeDatumTransaction(tx));
  if (scripts.length !== 1 || ScriptHash.toHex(ScriptHash.fromScript(scripts[0]!)) !== FLIPR_HASHES["flipr-v2"] || tx.witnessSet.plutusV2Scripts?.length || tx.witnessSet.plutusV3Scripts?.length || datums.length !== 1 || datums[0] !== original.datumCbor) throw new Error("Flipr native exact V1 program or original datum witness changed.");
  const balance = new Map<string, bigint>(), add = (assets: Assets.Assets, sign: bigint) => { for (const unit of Assets.getUnits(assets)) balance.set(unit, (balance.get(unit) ?? 0n) + sign * Assets.getByUnit(assets, unit)); };
  for (const ref of tx.body.inputs) add(live.find(utxo => id(utxo) === id(ref))!.assets, 1n);
  balance.set(expected.plan.receipt!.unit, (balance.get(expected.plan.receipt!.unit) ?? 0n) + 1n);
  for (const output of tx.body.outputs) add(output.assets, -1n);
  balance.set("lovelace", (balance.get("lovelace") ?? 0n) - tx.body.fee);
  if ([...balance.values()].some(quantity => quantity !== 0n)) throw new Error("Flipr native final body does not conserve complete input/output Value.");
}
