import {jabLegacySourceManifest} from "./jab-remaining-value.ts";
import { transactionValidityDeadline } from "./transaction-validity.ts";
import {marketOrderManifestKey} from "./market-order-manifest.ts";
import { Address, Assets, Data, DatumHash, KeyHash, PlutusV1, ScriptHash, Time, Transaction, TransactionHash, TransactionInput, TxOut, mainnet, type UTxO } from "@evolution-sdk/evolution";
import { marketProfileByHash, marketProfileCan, type Listing, type TxBuildSpec, type TxIntent } from "@aggro/types";
import type { ChainClient } from "./evolution.ts";
import type { BuildWallet, BuiltTx, finishTransaction } from "./build-tx.ts";
import { assertPreparedForeignTerms, type ForeignOutput } from "./foreign-settlement.ts";
import { authenticateDatum, datumWitnessPreimages, serializeDatumTransaction, transactionRedeemers } from "./datum-witness.ts";
import { JAB_LEGACY_HASH, parseJabLegacyRecoveryDatum } from "./jab-legacy.ts";
import { jabLegacySourceFromUtxo, planJabLegacySettlement, type JabLegacySettlement } from "./jab-legacy-settlement.ts";
import { assertLegacyFeeReceipt } from "./legacy-fee-authorization.ts";
import { contractRelease, paymentKeyHashHex } from "./scripts.ts";
import { resolveVenueScript } from "./venue-spend.ts";
import type { NetworkId } from "./network.ts";

export type JabLegacyOperation = { utxo: UTxO.UTxO; script: PlutusV1.PlutusV1; settlement: JabLegacySettlement; actorAddress: string; action: "buy" | "unlist"; outputs: ForeignOutput[]; serviceAddress: string; serviceLovelace: bigint; validity: { from: bigint; until: bigint } };
// Only this authenticated builder can create the special untagged-service
// context. A client-supplied profile/operation flag cannot select the exception.
const operations = new WeakMap<BuildWallet, JabLegacyOperation>();
export function jabLegacyOperationFor(wallet: BuildWallet): JabLegacyOperation | undefined { return operations.get(wallet); }
const id = (u: { transactionId: TransactionHash.TransactionHash; index: bigint }) => `${TransactionHash.toHex(u.transactionId)}#${u.index}`;
const sameAssets = (a: Assets.Assets, b: Assets.Assets) => Assets.getUnits(a).length === Assets.getUnits(b).length && Assets.getUnits(a).every(unit => Assets.getByUnit(a, unit) === Assets.getByUnit(b, unit));
function ordinary(utxo: UTxO.UTxO, wallet: BuildWallet): boolean {
  return utxo.address.networkId === 1 && utxo.address.paymentCredential._tag === "KeyHash" && !utxo.datumOption && !utxo.scriptRef && [wallet.changeAddress, ...(wallet.addresses ?? [])].includes(Address.toBech32(utxo.address));
}
function operands(spec: TxBuildSpec): { action: "buy" | "unlist"; order: Listing } | null {
  if ((spec.action === "buy" || spec.action === "unlist") && spec.listings.some(listing => listing.marketProfile === "jab-legacy")) {
    if (spec.listings.length !== 1) throw new Error("JOB legacy requires a separate transaction for each source.");
    return { action: spec.action, order: spec.listings[0]! };
  }
  if (spec.action === "migrate" && spec.listing.marketProfile === "jab-legacy") throw new Error("JOB legacy migration requires full-value owner recovery followed by a separate Aggro listing.");
  if ((spec.action === "accept-offer" || spec.action === "cancel-offer") && spec.offer.marketProfile === "jab-legacy") throw new Error("JOB legacy has no native offer branch.");
  return null;
}
export function isJabLegacyBuild(spec: TxBuildSpec): boolean { return operands(spec) !== null; }

/** A JOB-only fee output deliberately has no datum: the deployed program
 * rejects all key output datums. Source/name/native-policy binding is checked
 * independently; this output can never identify a generic market fee. */
export function jabLegacyServiceOutput(tx: Transaction.Transaction, operation: JabLegacyOperation): TxOut.TransactionOutput | undefined {
  const outputs = tx.body.outputs.filter(output => Address.toBech32(output.address) === operation.serviceAddress);
  if (operation.action !== "buy" || !operation.settlement.receipt || operation.serviceLovelace === 0n) {
    if (outputs.length) throw new Error("Service-free JOB legacy recovery cannot pay the service address.");
    return undefined;
  }
  if (outputs.length !== 1 || outputs[0]!.datumOption || outputs[0]!.scriptRef || outputs[0]!.address.paymentCredential._tag !== "KeyHash" || Assets.getUnits(outputs[0]!.assets).some(unit => unit !== "lovelace") || Assets.lovelaceOf(outputs[0]!.assets) !== operation.serviceLovelace) throw new Error("JOB legacy buy requires exactly its quoted untagged service output.");
  return outputs[0];
}
export function jabLegacyServiceTotal(tx: Transaction.Transaction, operation: JabLegacyOperation): bigint { const output = jabLegacyServiceOutput(tx, operation); return output ? Assets.lovelaceOf(output.assets) : 0n; }

export async function buildJabLegacyOperation(input: { client: ChainClient; network: NetworkId; wallet: BuildWallet; available: UTxO.UTxO[]; intent: TxIntent; finish: typeof finishTransaction }): Promise<BuiltTx> {
  const spec = input.intent.build, op = spec && operands(spec);
  if (!op || input.network !== "mainnet") throw new Error("JOB legacy requires one exact mainnet operation.");
  const { client, wallet } = input, { action, order } = op, ref = order.utxo;
  if (!/^[a-f0-9]{64}$/.test(ref.txHash) || !Number.isSafeInteger(ref.index) || ref.index < 0 || ref.index > 65535) throw new Error("Invalid JOB legacy source reference.");
  const rows = await client.getUtxosByOutRef([new TransactionInput.TransactionInput({ transactionId: TransactionHash.fromHex(ref.txHash), index: BigInt(ref.index) })]), utxo = rows[0];
  if (rows.length !== 1 || !utxo || id(utxo) !== `${ref.txHash}#${ref.index}` || utxo.datumOption?._tag !== "DatumHash" || !client.datumByHash) throw new Error("JOB legacy source or original datum is unavailable.");
  const hash = DatumHash.toHex(utxo.datumOption), witness = authenticateDatum((await client.datumByHash(hash)).cbor, hash), source = jabLegacySourceFromUtxo(utxo, witness, input.network), owner = parseJabLegacyRecoveryDatum(witness.data)?.owner;
  const catalog = marketProfileByHash(JAB_LEGACY_HASH, "PlutusV1", input.network);
  if (!owner || !catalog || catalog.id !== "jab-legacy" || catalog.venue !== order.venue || !marketProfileCan(catalog.id, action) || order.marketProfile !== catalog.id || order.marketAddress !== source.sourceAddress || order.marketOwnerKey !== owner) throw new Error("JOB legacy live deployment, owner or action differs from its approved profile.");
  if (order.asset.unit !== order.asset.policyId + order.asset.assetName || Assets.getByUnit(utxo.assets, order.asset.unit).toString() !== order.asset.quantity || Assets.getByUnit(utxo.assets, order.asset.unit) <= 0n) throw new Error("JOB legacy source asset differs from the reviewed listing.");
  let actorAddress = wallet.changeAddress;
  if (action === "unlist") {
    const address = [wallet.changeAddress, ...(wallet.addresses ?? [])].find(address => paymentKeyHashHex(address) === owner);
    if (!address) throw new Error("This wallet does not control the JOB legacy owner payment key.");
    actorAddress = address;
    if (wallet.feeQuote || wallet.operationServiceRequired !== false || wallet.expectedServiceLovelace !== 0n) throw new Error("JOB legacy owner recovery must be service-free.");
  }
  const release = contractRelease(input.network), authorization = action === "buy" ? wallet.feeQuote?.feeAuthorizationKeyHash : undefined;
  if (action === "buy" && (release.serviceFeeVersion !== "holder-v1" || !authorization || authorization !== release.feeAuthorizationKeyHash || wallet.operationServiceRequired !== true || wallet.expectedServiceAddress !== release.serviceAddress || wallet.expectedServiceLovelace === undefined || wallet.expectedServiceLovelace < 0n)) throw new Error("JOB legacy buy requires the pinned holder-v1 private quote.");
  const protocol = await client.getProtocolParameters(), settlement = planJabLegacySettlement({ utxo, witness, network: input.network, actorAddress, action, protocol, authorizationKey: authorization });
  if (action === "buy" && (order.asset.unit !== settlement.plan.datum.sale!.policyId + settlement.plan.datum.sale!.assetName || BigInt(order.priceLovelace) !== settlement.price)) throw new Error("JOB legacy purchase price or target changed after review.");
  if(action==="buy"&&"incidentalAssets" in settlement.plan&&settlement.plan.incidentalAssets.length){const manifest=jabLegacySourceManifest(utxo,witness.cbor,settlement.plan);if(!order.marketOrder||marketOrderManifestKey(order.marketOrder)!==marketOrderManifestKey(manifest))throw new Error("JOB legacy complete source/refund review changed.");}
  assertPreparedForeignTerms(order, settlement);
  const script = await resolveVenueScript(client, utxo, new Map(), input.network);
  if (script._tag !== "PlutusV1" || ScriptHash.toHex(ScriptHash.fromScript(script)) !== JAB_LEGACY_HASH) throw new Error("JOB legacy exact deployed V1 program is missing.");
  if (!client.getCurrentTime) throw new Error("JOB legacy requires the authoritative chain clock.");
  const now = await client.getCurrentTime(), expiry = transactionValidityDeadline(now, wallet.feeQuote, input.network);
  const from = now / 1000n * 1000n, until = expiry / 1000n * 1000n;
  if (until <= now) throw new Error("JOB legacy fee quote expired before construction.");
  const serviceAddress = release.serviceAddress, serviceLovelace = action === "buy" ? wallet.expectedServiceLovelace! : 0n;
  const outputs = [...settlement.outputs, ...(settlement.nftOutput ? [settlement.nftOutput] : [])];
  if (outputs.some(output => output.address === serviceAddress) || [wallet.changeAddress, ...(wallet.addresses ?? [])].includes(serviceAddress)) throw new Error("JOB legacy service address aliases a payout or wallet address.");
  if (serviceLovelace > 0n) outputs.push({ address: serviceAddress, assets: Assets.fromLovelace(serviceLovelace), label: "Aggro service fee" });
  let builder = client.newTx().collectFrom({ inputs: [utxo], redeemer: settlement.plan.redeemer }).attachScript({ script }).addSigner({ keyHash: KeyHash.fromHex(paymentKeyHashHex(actorAddress)) });
  if (settlement.receipt) builder = builder.attachScript({ script: settlement.receipt.script }).mintAssets({ assets: Assets.fromHexStrings(settlement.receipt.policy, settlement.receipt.unit.slice(56), 1n, 0n) });
  for (const output of outputs) builder = builder.payToAddress({ address: Address.fromBech32(output.address), assets: output.assets, autoMinUtxo: false });
  wallet.operationForeign = true; wallet.operationValidity = { from, until }; wallet.operationDatums = [witness]; wallet.operationOutputCount = outputs.length;
  wallet.operationLegacySettlement = { kind: action === "buy" ? "buy" : "fill", source: utxo, datumHash: hash, signer: paymentKeyHashHex(actorAddress), redeemer: settlement.plan.redeemer, ...(settlement.receipt ? { receipt: settlement.receipt } : {}) };
  const operation: JabLegacyOperation = { utxo, script, settlement, actorAddress, action, outputs, serviceAddress, serviceLovelace, validity: { from, until } };
  operations.set(wallet, operation);
  return input.finish(client, builder, wallet, input.available.filter(utxo => ordinary(utxo, wallet)));
}

/** The program's permissive cancellation and absent buyer binding do not
 * authorize asset loss: reconstruct and check the final balanced body. */
export async function assertFinalJabLegacyOperation(client: ChainClient, tx: Transaction.Transaction, wallet: BuildWallet, operation: JabLegacyOperation): Promise<void> {
  const sourceId = id(operation.utxo), source = operation.settlement.source;
  if (wallet.operationLegacy || tx.body.referenceInputs?.length || tx.body.requiredSigners?.length !== 1 || KeyHash.toHex(tx.body.requiredSigners[0]!) !== paymentKeyHashHex(operation.actorAddress) || tx.body.validityIntervalStart == null || tx.body.ttl == null || Time.slotToUnixTime(tx.body.validityIntervalStart, mainnet.slotConfig) !== operation.validity.from || Time.slotToUnixTime(tx.body.ttl, mainnet.slotConfig) !== operation.validity.until || [...tx.body.outputs, ...(tx.body.collateralReturn ? [tx.body.collateralReturn] : [])].some(output => output.datumOption || output.scriptRef || output.address.networkId !== 1 || output.address.paymentCredential._tag !== "KeyHash")) throw new Error("JOB legacy final signer, validity or datum-free V1 composition changed.");
  const refs = [...new Map([...tx.body.inputs, ...(tx.body.collateralInputs ?? [])].map(ref => [id(ref), ref])).values()], live = await client.getUtxosByOutRef(refs);
  if (new Set(tx.body.inputs.map(id)).size !== tx.body.inputs.length || live.length !== refs.length || new Set(live.map(id)).size !== refs.length || live.some(utxo => !refs.some(ref => id(ref) === id(utxo)))) throw new Error("JOB legacy live input set changed before signing.");
  const current = live.find(utxo => id(utxo) === sourceId);
  if (!current || !tx.body.inputs.some(ref => id(ref) === sourceId) || tx.body.collateralInputs?.some(ref => id(ref) === sourceId) || current.datumOption?._tag !== "DatumHash" || DatumHash.toHex(current.datumOption) !== source.datumHash || Address.toBech32(current.address) !== source.sourceAddress || current.scriptRef || !sameAssets(current.assets, operation.utxo.assets) || live.some(utxo => id(utxo) !== sourceId && !ordinary(utxo, wallet))) throw new Error("JOB legacy requires its unchanged source and ordinary connected-wallet funding/collateral.");
  if (!client.datumByHash || authenticateDatum((await client.datumByHash(source.datumHash)).cbor, source.datumHash).cbor !== source.datumCbor) throw new Error("JOB legacy original source datum preimage changed.");
  const expected = planJabLegacySettlement({ utxo: current, witness: operation.settlement.witness, network: "mainnet", actorAddress: operation.actorAddress, action: operation.action, protocol: await client.getProtocolParameters(), authorizationKey: operation.settlement.receipt?.script.script._tag === "ScriptPubKey" ? Array.from(operation.settlement.receipt.script.script.keyHash, b => b.toString(16).padStart(2, "0")).join("") : undefined });
  const outputs = [...expected.outputs, ...(expected.nftOutput ? [expected.nftOutput] : [])];
  for (let index = 0; index < outputs.length; index++) {
    const actual = tx.body.outputs[index]!, output = outputs[index]!;
    if (!actual || Address.toBech32(actual.address) !== output.address || !sameAssets(actual.assets, output.assets)) throw new Error("JOB legacy final recipient or full source/payout Value changed.");
    if (operation.action === "buy" && output.label !== "ADA with your NFT" && tx.body.outputs.filter(other => Address.toBech32(other.address) === output.address).length !== 1) throw new Error("JOB legacy requires exactly one output per full payout address.");
  }
  jabLegacyServiceOutput(tx, operation);
  const payoutCount = outputs.length + (operation.serviceLovelace > 0n ? 1 : 0), walletAddresses = new Set([wallet.changeAddress, ...(wallet.addresses ?? [])]);
  if (tx.body.outputs.slice(payoutCount).some(output => !walletAddresses.has(Address.toBech32(output.address)))) throw new Error("JOB legacy residual funding must return to the connected wallet.");
  const redeemers = transactionRedeemers(tx), index = tx.body.inputs.findIndex(ref => id(ref) === sourceId), redeemer = redeemers[0]?.data;
  if (redeemers.length !== 1 || redeemers[0]!.tag !== "spend" || redeemers[0]!.index !== BigInt(index) || !(redeemer instanceof Data.Constr) || redeemer.index !== expected.plan.redeemer.index || redeemer.fields.length !== 0) throw new Error("JOB legacy canonical spending redeemer changed.");
  const scripts = tx.witnessSet.plutusV1Scripts ?? [], datums = datumWitnessPreimages(serializeDatumTransaction(tx));
  if (scripts.length !== 1 || ScriptHash.toHex(ScriptHash.fromScript(scripts[0]!)) !== JAB_LEGACY_HASH || tx.witnessSet.plutusV2Scripts?.length || tx.witnessSet.plutusV3Scripts?.length || datums.length !== 1 || datums[0] !== source.datumCbor) throw new Error("JOB legacy exact V1 program or original datum witness changed.");
  if (expected.receipt) {
    const delivery = tx.body.outputs[expected.outputs.length]!;
    assertLegacyFeeReceipt(tx, expected.receipt, delivery);
    const unit = expected.plan.datum.sale!.policyId + expected.plan.datum.sale!.assetName;
    if (tx.body.outputs.filter(output => Assets.getByUnit(output.assets, unit) !== 0n).length !== 1 || Assets.getByUnit(delivery.assets, unit) !== 1n || live.some(utxo => id(utxo) !== sourceId && Assets.getByUnit(utxo.assets, unit) !== 0n)) throw new Error("JOB legacy source NFT must be delivered exactly once to the buyer.");
  } else if (tx.body.mint || tx.witnessSet.nativeScripts?.length || operation.serviceLovelace !== 0n || wallet.feeQuote || wallet.operationServiceRequired !== false) throw new Error("JOB legacy recovery cannot mint or charge an Aggro service fee.");
  const balance = new Map<string, bigint>(), add = (assets: Assets.Assets, sign: bigint) => { for (const unit of Assets.getUnits(assets)) balance.set(unit, (balance.get(unit) ?? 0n) + sign * Assets.getByUnit(assets, unit)); };
  for (const ref of tx.body.inputs) add(live.find(utxo => id(utxo) === id(ref))!.assets, 1n);
  if (expected.receipt) balance.set(expected.receipt.unit, (balance.get(expected.receipt.unit) ?? 0n) + 1n);
  for (const output of tx.body.outputs) add(output.assets, -1n);
  balance.set("lovelace", (balance.get("lovelace") ?? 0n) - tx.body.fee);
  if ([...balance.values()].some(quantity => quantity !== 0n)) throw new Error("JOB legacy final body does not conserve complete input/output Value.");
}
