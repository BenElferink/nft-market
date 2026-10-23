import { Address, Assets, AssetName, Data, DatumHash, KeyHash, NativeScripts, PlutusV1, PolicyId, ScriptHash, Time, Transaction, TransactionHash, TransactionInput, mainnet, type UTxO } from "@evolution-sdk/evolution";
import { marketProfileByHash, marketProfileCan, type Listing, type Offer, type TxBuildSpec, type TxIntent } from "@aggro/types";
import { transactionValidityDeadline } from "./transaction-validity.ts";
import type { ChainClient } from "./evolution.ts";
import type { BuildWallet, BuiltTx, finishTransaction } from "./build-tx.ts";
import { authenticateDatum, datumWitnessPreimages, serializeDatumTransaction, transactionRedeemers } from "./datum-witness.ts";
import { CNFT_EXCHANGER_CONFIG, CNFT_HASHES, decodeCnftOrder, type CnftProfile, type CnftSource } from "./cnft-protocol.ts";
import { assertPreparedCnftTerms, cnftPresentation, cnftProfile, cnftSourceFromUtxo, planCnftSettlement, type CnftForeignOutput, type CnftSettlement } from "./cnft-settlement.ts";
import { legacyFeePolicy,legacyFeeReceipt, type LegacyFeeReceipt } from "./legacy-fee-authorization.ts";
import {approvedFeeAuthorizationKeys} from "./approved-release.ts";
import { contractRelease, paymentKeyHashHex, serviceAddressForNetwork } from "./scripts.ts";
import { resolveVenueScript } from "./venue-spend.ts";
import { bytesToHex, hexToBytes } from "./hex.ts";
import { serviceTag } from "./plutus-data.ts";
import type { NetworkId } from "./network.ts";

import { assertCnftValueReview } from "./cnft-value-order.ts";
import { cnftDirectCloseKey, cnftDirectCloseState } from "./cnft-direct-close.ts";

type Action = "buy" | "unlist" | "accept-offer" | "cancel-offer";
export type CnftOperation = { sources: Array<{ utxo: UTxO.UTxO; source: CnftSource; script: PlutusV1.PlutusV1 }>; settlement: CnftSettlement; actorAddress: string; outputs: CnftForeignOutput[]; receipt?: LegacyFeeReceipt; validity: { from: bigint; until: bigint } };
const id = (u: { transactionId: TransactionHash.TransactionHash; index: bigint }) => `${TransactionHash.toHex(u.transactionId)}#${u.index}`;
const sameAssets = (a: Assets.Assets, b: Assets.Assets) => Assets.getUnits(a).length === Assets.getUnits(b).length && Assets.getUnits(a).every(u => Assets.getByUnit(a,u) === Assets.getByUnit(b,u));
function ordinary(u: UTxO.UTxO, wallet: BuildWallet): boolean { return u.address.networkId === 1 && u.address.paymentCredential._tag === "KeyHash" && !u.datumOption && !u.scriptRef && [wallet.changeAddress,...(wallet.addresses ?? [])].includes(Address.toBech32(u.address)); }
function operands(spec: TxBuildSpec): { action: Action; order: Listing | Offer } | null {
  if (spec.action === "buy" || spec.action === "unlist") { if (!spec.listings.some(l => cnftProfile(l.marketProfile))) return null; if (spec.listings.length !== 1) throw new Error("CNFT requires a separate transaction for each source."); return {action:spec.action,order:spec.listings[0]!}; }
  if (spec.action === "accept-offer" || spec.action === "cancel-offer") { if (!cnftProfile(spec.offer.marketProfile)) return null; if (spec.action === "accept-offer" && spec.listing) throw new Error("CNFT existing offers require the selected ordinary wallet NFT."); return {action:spec.action,order:spec.offer}; }
  if (spec.action === "migrate" && cnftProfile(spec.listing.marketProfile)) throw new Error("CNFT migration requires owner recovery followed by a separate Aggro listing.");
  return null;
}
function profileOperandInvalid(spec:TxBuildSpec):boolean{
 const forbidden=["offers","listing","items","migrationOrder","auction","auctionAction","bids","selectedReceives","selectedPayments","selectedPaymentUnit","assetUnit","target","newPriceLovelace","amountLovelace","offeror",...(spec.action==="cancel-offer"?["listings"]:[])];
 return Object.entries(spec).some(([key,value])=>value!==undefined&&forbidden.includes(key));
}
export function isCnftBuild(spec: TxBuildSpec): boolean { const op=operands(spec);if("cnftAction" in spec&&spec.cnftAction&&(!op||op.order.marketProfile!=="cnft-v3-direct"))throw new Error("CNFT configured close requires its exact DirectSale source.");return op!==null; }
export async function sourceAt(client: ChainClient, ref: { txHash: string; index: number }, profile: CnftProfile, network: NetworkId) {
  if (!/^[a-f0-9]{64}$/.test(ref.txHash) || !Number.isSafeInteger(ref.index) || ref.index < 0 || ref.index > 65535) throw new Error("Invalid CNFT source output reference.");
  const rows = await client.getUtxosByOutRef([new TransactionInput.TransactionInput({transactionId:TransactionHash.fromHex(ref.txHash),index:BigInt(ref.index)})]);
  if (rows.length !== 1 || id(rows[0]!) !== `${ref.txHash}#${ref.index}`) throw new Error("CNFT source is no longer live.");
  const utxo = rows[0]!;
  if (utxo.datumOption?._tag !== "DatumHash" || utxo.scriptRef || !client.datumByHash) throw new Error("CNFT requires its original hash datum and attached V1 deployment.");
  const hash = DatumHash.toHex(utxo.datumOption), witness = authenticateDatum((await client.datumByHash(hash)).cbor,hash);
  const source = cnftSourceFromUtxo(utxo,witness,profile,network), script = await resolveVenueScript(client,utxo,new Map(),network);
  if (script._tag !== "PlutusV1" || ScriptHash.toHex(ScriptHash.fromScript(script)) !== CNFT_HASHES[profile]) throw new Error("CNFT deployment program mismatch.");
  return {utxo,source,script};
}
function pay(builder: ReturnType<ChainClient["newTx"]>, output: CnftForeignOutput) { return builder.payToAddress({address:Address.fromBech32(output.address),assets:output.assets,datum:output.hashDatum ? DatumHash.fromHex(output.hashDatum.hash) : undefined,autoMinUtxo:false}); }
export async function buildCnftOperation(input: { client: ChainClient; network: NetworkId; wallet: BuildWallet; available: UTxO.UTxO[]; intent: TxIntent; finish: typeof finishTransaction }): Promise<BuiltTx> {
  const spec = input.intent.build, op = spec && operands(spec); if (!spec || !op || input.network !== "mainnet" || !cnftProfile(op.order.marketProfile)) throw new Error("CNFT requires one exact mainnet source operation.");
  const {client,wallet} = input, {action,order} = op;
  const closeAction=spec.action==="unlist"||spec.action==="cancel-offer"?spec.cnftAction:undefined;
  if(closeAction&&((closeAction!=="close"&&closeAction!=="emergency-close")||profileOperandInvalid(spec)))throw new Error("CNFT configured close has unrelated operands.");
  const selectedReceives=spec.action==="buy"||spec.action==="accept-offer"?spec.selectedReceives:undefined;
  if((spec.action==="buy"||spec.action==="accept-offer")&&(spec.selectedPayments?.length||spec.action==="buy"&&spec.selectedPaymentUnit))throw new Error("CNFT fixed payout Values do not contain wildcard payment choices.");
  const profile = order.marketProfile; if (!cnftProfile(profile)) throw new Error("CNFT profile is missing.");
  const original = await sourceAt(client,order.utxo,profile,input.network), decoded = decodeCnftOrder(original.source);
  if(closeAction&&(profile!=="cnft-v3-direct"||cnftDirectCloseKey(order.cnftClose)!==cnftDirectCloseKey(cnftDirectCloseState(original.source))))throw new Error("CNFT configured close terms changed after review.");
  const catalog = marketProfileByHash(CNFT_HASHES[profile],"PlutusV1",input.network), capability = action === "accept-offer" ? "acceptOffer" : action === "cancel-offer" ? "cancelOffer" : action;
  if (!catalog || catalog.id !== profile || catalog.venue !== order.venue || !marketProfileCan(profile,capability) || order.marketAddress !== original.source.sourceAddress || ("marketOwnerKey" in order && order.marketOwnerKey !== undefined ? order.marketOwnerKey !== decoded.owner : "offeror" in order && paymentKeyHashHex(order.offeror) !== decoded.owner)) throw new Error("CNFT live deployment, owner or action differs from its approved profile.");
  if ("asset" in order ? decoded.kind !== "ask" || order.asset.unit !== decoded.unit || order.asset.policyId + order.asset.assetName !== decoded.unit || BigInt(order.priceLovelace) !== decoded.price : decoded.kind !== "asset" || order.kind !== "asset" || order.policyId + (order.assetName ?? "") !== decoded.unit || BigInt(order.amountLovelace) !== decoded.price) throw new Error("CNFT source target or amount changed after confirmation.");
  const nativePrice = "asset" in order ? order.priceAssets : order.amountAssets;
  const nativeRows = (rows: readonly {unit:string;quantity:string}[] | undefined) => JSON.stringify([...(rows ?? [])].sort((a,b) => a.unit.localeCompare(b.unit)));
  if (nativeRows(nativePrice) !== nativeRows(decoded.priceAssets)) throw new Error("CNFT complete native consideration changed after confirmation.");
  const cancelling = action === "unlist" || action === "cancel-offer";
  if (!!order.recoveryOnly !== !!decoded.recoveryOnly || decoded.recoveryOnly && !cancelling) throw new Error("CNFT recovery-only mode differs from its authenticated source.");
  let actorAddress = wallet.changeAddress, nftInput: UTxO.UTxO | undefined;
  if(closeAction==="emergency-close"){
    const authorized=[wallet.changeAddress,...(wallet.addresses??[])].find(a=>paymentKeyHashHex(a)===decoded.direct?.close?.emergencyKey);
    if(!authorized)throw new Error("This wallet does not control the configured CNFT emergency key.");actorAddress=authorized;
  }else if (cancelling&&!closeAction) {
    const ownerAddress = [wallet.changeAddress,...(wallet.addresses ?? [])].find(a => paymentKeyHashHex(a) === decoded.owner);
    if (!ownerAddress) throw new Error("This wallet does not control the original CNFT owner."); actorAddress = ownerAddress;
  } else if (action === "accept-offer" && selectedReceives === undefined) {
    if (spec.action !== "accept-offer" || spec.assetUnit && spec.assetUnit !== decoded.unit) throw new Error("CNFT offer target changed.");
    nftInput = input.available.find(u => ordinary(u,wallet) && Assets.getByUnit(u.assets,decoded.unit) === 1n);
    if (!nftInput) throw new Error("The selected CNFT offer NFT is not an ordinary connected-wallet input."); actorAddress = Address.toBech32(nftInput.address);
  }
  if (!client.getCurrentTime) throw new Error("CNFT requires the authoritative mainnet chain clock.");
  const now = await client.getCurrentTime(), quoteExpiry = transactionValidityDeadline(now, wallet.feeQuote, input.network);
  let until = quoteExpiry / 1000n * 1000n;
  const from = now / 1000n * 1000n;
  if (!cancelling && decoded.direct?.close?.timeout != null && until > decoded.direct.close.timeout) until = decoded.direct.close.timeout / 1000n * 1000n;
  if (until <= now) throw new Error("CNFT order or fee quote has expired.");
  let receipt: LegacyFeeReceipt | undefined;
  if (action === "buy") {
    const release = contractRelease(input.network), key = wallet.feeQuote?.feeAuthorizationKeyHash;
    if (!key || release.serviceFeeVersion !== "holder-v1" || key !== release.feeAuthorizationKeyHash || key === paymentKeyHashHex(actorAddress)) throw new Error("CNFT buy requires its pinned private fee authorization quote.");
    receipt = legacyFeeReceipt(key,order.utxo);
  } else if (wallet.feeQuote || wallet.operationServiceRequired !== false || wallet.expectedServiceLovelace !== 0n) throw new Error("CNFT existing offers and owner recovery must be service-free.");
  const sources = [original];
  if (decoded.exchanger) {
    const singleton = await client.getUtxoByUnit(CNFT_EXCHANGER_CONFIG.counterUnit);
    const counter = await sourceAt(client,{txHash:TransactionHash.toHex(singleton.transactionId),index:Number(singleton.index)},"cnft-v3-exchanger",input.network);
    if (id(counter.utxo) === id(original.utxo) || !sameAssets(singleton.assets,counter.utxo.assets) || Address.toBech32(singleton.address) !== counter.source.sourceAddress || Assets.getByUnit(counter.utxo.assets,CNFT_EXCHANGER_CONFIG.counterUnit) !== 1n) throw new Error("CNFT Exchanger counter singleton changed during resolution."); sources.push(counter);
  }
  const protocol = await client.getProtocolParameters(), settlement = planCnftSettlement({source:original.source,actorAddress,action,cnftAction:closeAction,protocol,selectedUnit:decoded.unit,selectedReceives,validFromMs:from,validToMs:until,receipt,counter:sources[1]?.source});
  if(!cancelling){const policies=approvedFeeAuthorizationKeys(input.network).map(legacyFeePolicy),assets=[...settlement.cnft.sourceTransfers.filter(p=>p.key===settlement.cnft.actor&&p.label.includes("delivered to taker")).flatMap(p=>p.value.assets),...decoded.direct?.payouts.flatMap(p=>p.value.assets)??[]];if(assets.some(a=>policies.some(p=>a.unit.startsWith(p))))throw new Error("CNFT cannot trade or price an order in fee authorization receipt assets.");}
  assertPreparedCnftTerms(order,settlement);
  assertCnftValueReview(order,original.source,settlement.cnft,actorAddress);
  if(closeAction){const key=(rows:TxIntent["payouts"])=>JSON.stringify(rows.map(p=>[p.address,p.label??"",p.side??"",p.lovelace,[...(p.assets??[])].sort((a,b)=>a.unit.localeCompare(b.unit))]));if(key(input.intent.payouts)!==key(cnftPresentation(settlement,original.source,action,wallet.changeAddress)))throw new Error("CNFT configured close confirmation changed.");}
  const outputs = [...settlement.outputs,...(settlement.nftOutput ? [settlement.nftOutput] : [])];
  if (action === "buy" && wallet.expectedServiceLovelace! > 0n) outputs.push({address:serviceAddressForNetwork(input.network),assets:Assets.fromLovelace(wallet.expectedServiceLovelace!),label:"Aggro service fee",hashDatum:{hash:DatumHash.toHex(Data.toDatumHash(serviceTag())),cbor:Data.toCBORHex(serviceTag()),data:serviceTag()}});
  // The service marker is an output tag; only protocol outputs need witnesses.
  const auxiliary = [...settlement.outputs,...(settlement.nftOutput ? [settlement.nftOutput] : [])].flatMap(o => o.hashDatum ? [o.hashDatum] : []);
  let builder = auxiliary.length ? client.newTxWithDatumWitnesses?.(auxiliary) : client.newTx();
  if (!builder) throw new Error("This provider cannot transport authenticated CNFT output datum preimages.");
  const attached = new Set<string>();
  for (const source of sources) { builder = builder.collectFrom({inputs:[source.utxo],redeemer:settlement.cnft.redeemer}); const hash = ScriptHash.toHex(ScriptHash.fromScript(source.script)); if (!attached.has(hash)) { builder = builder.attachScript({script:source.script}); attached.add(hash); } }
  for (const m of settlement.cnft.mint) { const script = new PlutusV1.PlutusV1({bytes:hexToBytes(m.cbor)}); if (ScriptHash.toHex(ScriptHash.fromScript(script)) !== m.policy) throw new Error("CNFT mint program identity changed."); builder = builder.attachScript({script}).mintAssets({assets:Assets.fromHexStrings(m.policy,m.name,m.quantity,0n),redeemer:m.redeemer}); }
  if (receipt) builder = builder.attachScript({script:receipt.script}).mintAssets({assets:Assets.fromHexStrings(receipt.policy,receipt.unit.slice(56),1n,0n)});
  for (const output of outputs) builder = pay(builder,output);
  builder = builder.addSigner({keyHash:KeyHash.fromHex(settlement.cnft.requiredSigner)});
  const spends = wallet.operationWalletSpends ??= new Map<string,Set<string>>();
  if (nftInput) { builder = builder.collectFrom({inputs:[nftInput]}); spends.set(id(nftInput),new Set([decoded.unit])); }
  // Collect native consideration explicitly. The SDK's ADA coin selection
  // cannot infer a token price; excess units remain ordinary wallet change.
  const funded = new Map<string,bigint>();
  if (nftInput) for (const unit of Assets.getUnits(nftInput.assets)) funded.set(unit,Assets.getByUnit(nftInput.assets,unit));
  for (const need of settlement.cnft.externalFunding.assets) {
    if (receipt && need.unit.startsWith(receipt.policy)) throw new Error("CNFT consideration cannot use private fee authorization receipts.");
    let have = funded.get(need.unit) ?? 0n;
    for (const candidate of input.available.filter(u => ordinary(u,wallet) && !spends.has(id(u)) && Assets.getByUnit(u.assets,need.unit) > 0n).sort((a,b) => id(a).localeCompare(id(b)))) {
      if (have >= BigInt(need.quantity)) break;
      builder = builder.collectFrom({inputs:[candidate]}); spends.set(id(candidate),new Set(settlement.cnft.externalFunding.assets.map(a => a.unit)));
      for (const unit of Assets.getUnits(candidate.assets)) funded.set(unit,(funded.get(unit) ?? 0n)+Assets.getByUnit(candidate.assets,unit));
      have = funded.get(need.unit) ?? 0n;
    }
    if (have < BigInt(need.quantity)) throw new Error("Connected wallet lacks the exact CNFT native consideration.");
  }
  if (settlement.cnft.requiresOwnerInput) {
    const candidates = input.available.filter(u => ordinary(u,wallet) && paymentKeyHashHex(Address.toBech32(u.address)) === decoded.owner && id(u) !== (nftInput && id(nftInput))).sort((a,b) => Assets.lovelaceOf(a.assets) > Assets.lovelaceOf(b.assets) ? -1 : 1);
    const ada = candidates.filter(u => Assets.getUnits(u.assets).every(unit => unit === "lovelace")), selected = ada.length > 1 ? ada[0] : candidates.find(u => Assets.getUnits(u.assets).some(unit => unit !== "lovelace")) ?? ada[0];
    if (!selected) throw new Error("CNFT cancellation requires an ordinary owner input and separate collateral."); builder = builder.collectFrom({inputs:[selected]}); spends.set(id(selected),new Set());
  }
  wallet.operationForeign = true; wallet.operationValidity = {from,until}; wallet.operationDatums = settlement.datums; wallet.operationOutputCount = outputs.length;
  const operation: CnftOperation = {sources,settlement,actorAddress,outputs,receipt,validity:{from,until}};
  wallet.operationLegacySettlement = {kind:action === "buy" ? "buy" : "fill",source:original.utxo,datumHash:original.source.datumHash,signer:settlement.cnft.requiredSigner,redeemer:settlement.cnft.redeemer,receipt,cnft:operation};
  return input.finish(client,builder,wallet,input.available);
}

/** Verify the final balanced body against authenticated source authority. */
export async function assertFinalCnftOperation(client: ChainClient, tx: Transaction.Transaction, wallet: BuildWallet, operation: CnftOperation): Promise<void> {
  const p = operation.settlement.cnft;
  if (wallet.operationLegacy || tx.body.referenceInputs?.length || tx.body.requiredSigners?.length !== 1 || KeyHash.toHex(tx.body.requiredSigners[0]!) !== p.requiredSigner || tx.body.validityIntervalStart == null || tx.body.ttl == null || Time.slotToUnixTime(tx.body.validityIntervalStart,mainnet.slotConfig) !== operation.validity.from || Time.slotToUnixTime(tx.body.ttl,mainnet.slotConfig) !== operation.validity.until || [...tx.body.outputs,...(tx.body.collateralReturn ? [tx.body.collateralReturn] : [])].some(o => o.scriptRef || o.datumOption?._tag === "InlineDatum")) throw new Error("CNFT final actor, validity or V1 input/output composition changed.");
  const refs = [...new Map([...tx.body.inputs,...(tx.body.collateralInputs ?? [])].map(r => [id(r),r])).values()], live = await client.getUtxosByOutRef(refs);
  if (live.length !== refs.length || new Set(live.map(id)).size !== refs.length || live.some(u => !refs.some(r => id(r) === id(u)))) throw new Error("CNFT input liveness changed before signing.");
  const sourceIds = new Set(operation.sources.map(s => id(s.utxo)));
  for (const original of operation.sources) {
    const current = live.find(u => id(u) === id(original.utxo));
    if (!current || !tx.body.inputs.some(r => id(r) === id(current)) || tx.body.collateralInputs?.some(r => id(r) === id(current)) || current.datumOption?._tag !== "DatumHash" || DatumHash.toHex(current.datumOption) !== original.source.datumHash || Address.toBech32(current.address) !== original.source.sourceAddress || current.scriptRef || !sameAssets(current.assets,original.utxo.assets)) throw new Error("CNFT authenticated source Value or datum changed before signing.");
    if (!client.datumByHash || authenticateDatum((await client.datumByHash(original.source.datumHash)).cbor,original.source.datumHash).cbor !== original.source.datumCbor) throw new Error("CNFT original source preimage changed.");
  }
  if (live.some(u => !sourceIds.has(id(u)) && !ordinary(u,wallet)) || p.requiresSingleScriptInput && operation.sources.length !== 1 || p.requiresOwnerInput && !live.some(u => !sourceIds.has(id(u)) && tx.body.inputs.some(r => id(r) === id(u)) && paymentKeyHashHex(Address.toBech32(u.address)) === p.owner)) throw new Error("CNFT requires its exact source set and ordinary connected-wallet funding/collateral.");
  for (let i=0;i<operation.outputs.length;i++) { const expected = operation.outputs[i]!, actual = tx.body.outputs[i]; if (!actual || Address.toBech32(actual.address) !== expected.address || !sameAssets(actual.assets,expected.assets) || (expected.hashDatum ? actual.datumOption?._tag !== "DatumHash" || DatumHash.toHex(actual.datumOption) !== expected.hashDatum.hash : actual.datumOption !== undefined)) throw new Error("CNFT final ordered recipient, full Value or hash datum changed."); }
  if (tx.body.outputs.slice(operation.outputs.length).some(output => Address.toBech32(output.address) !== wallet.changeAddress || output.datumOption || output.scriptRef)) throw new Error("CNFT surplus funding must return to ordinary active wallet change.");
  const mintEntries = new Map<string,bigint>(p.mint.map(m => [m.policy+m.name,m.quantity])); if (operation.receipt) mintEntries.set(operation.receipt.unit,1n);
  const actualMint = new Map<string,bigint>(); for (const [policy,names] of tx.body.mint?.map ?? []) for (const [name,q] of names) actualMint.set(PolicyId.toHex(policy)+AssetName.toHex(name),q);
  if (actualMint.size !== mintEntries.size || [...mintEntries].some(([unit,q]) => actualMint.get(unit) !== q)) throw new Error("CNFT final mint differs from the exact authenticated requirements.");
  const policies = [...new Set([...mintEntries.keys()].map(u => u.slice(0,56)))].sort(), redeemers = transactionRedeemers(tx), expectedRedeemers = operation.sources.length + p.mint.length;
  if (redeemers.length !== expectedRedeemers) throw new Error("CNFT final redeemer set changed.");
  for (const source of operation.sources) { const index = tx.body.inputs.findIndex(r => id(r) === id(source.utxo)); if (redeemers.filter(r => r.tag === "spend" && r.index === BigInt(index) && Data.equals(r.data,p.redeemer)).length !== 1) throw new Error("CNFT final spending redeemer changed."); }
  for (const m of p.mint) if (redeemers.filter(r => r.tag === "mint" && r.index === BigInt(policies.indexOf(m.policy)) && Data.equals(r.data,m.redeemer)).length !== 1) throw new Error("CNFT final mint redeemer or policy index changed.");
  const expectedPrograms = new Map(operation.sources.map(s => [ScriptHash.toHex(ScriptHash.fromScript(s.script)),bytesToHex(s.script.bytes)])); for (const m of p.mint) expectedPrograms.set(m.policy,m.cbor);
  const scripts = tx.witnessSet.plutusV1Scripts ?? []; if (tx.witnessSet.plutusV2Scripts?.length || tx.witnessSet.plutusV3Scripts?.length || scripts.length !== expectedPrograms.size || new Set(scripts.map(s => ScriptHash.toHex(ScriptHash.fromScript(s)))).size !== scripts.length || scripts.some(s => expectedPrograms.get(ScriptHash.toHex(ScriptHash.fromScript(s))) !== bytesToHex(s.bytes))) throw new Error("CNFT final deployed spending/mint program set changed.");
  const expectedDatums = new Set(operation.settlement.datums.map(d => d.cbor)), datums = datumWitnessPreimages(serializeDatumTransaction(tx)); if (datums.length !== expectedDatums.size || datums.some(d => !expectedDatums.has(d))) throw new Error("CNFT final source or auxiliary datum preimages changed.");
  for (const output of [...tx.body.outputs,...(tx.body.collateralReturn ? [tx.body.collateralReturn] : [])]) for (const policy of p.forbiddenOutputPolicies) if (Assets.getUnits(output.assets).some(unit => unit.startsWith(policy))) throw new Error("CNFT cancelled witness policy remains in an output.");
  const native = tx.witnessSet.nativeScripts ?? [];
  if (operation.receipt) { const receipt = operation.receipt, delivery = operation.settlement.nftOutput, script = receipt.script.script;
    if (native.length !== 1 || NativeScripts.toCBORHex(native[0]!) !== receipt.cbor || ScriptHash.toHex(ScriptHash.fromScript(native[0]!)) !== receipt.policy || script._tag !== "ScriptPubKey" || tx.body.requiredSigners.some(k => KeyHash.toHex(k) === bytesToHex(script.keyHash)) || !delivery) throw new Error("CNFT private native fee authorization changed.");
    const carrying = tx.body.outputs.filter(o => Assets.getByUnit(o.assets,receipt.unit) !== 0n); if (carrying.length !== 1 || Assets.getByUnit(carrying[0]!.assets,receipt.unit) !== 1n || Address.toBech32(carrying[0]!.address) !== delivery.address || !sameAssets(carrying[0]!.assets,delivery.assets)) throw new Error("CNFT authorization receipt must remain with the purchased NFT.");
  } else if (native.length) throw new Error("CNFT recovery/fill cannot add a native mint policy.");
  // All ordinary funding, source residuals and burns conserve every unit.
  const balance = new Map<string,bigint>(), add = (a: Assets.Assets,sign:bigint) => { for(const unit of Assets.getUnits(a)) balance.set(unit,(balance.get(unit) ?? 0n)+sign*Assets.getByUnit(a,unit)); };
  for (const ref of tx.body.inputs) add(live.find(u => id(u) === id(ref))!.assets,1n); for (const [unit,q] of actualMint) balance.set(unit,(balance.get(unit) ?? 0n)+q); for (const out of tx.body.outputs) add(out.assets,-1n); balance.set("lovelace",(balance.get("lovelace") ?? 0n)-tx.body.fee);
  if ([...balance.values()].some(q => q !== 0n)) throw new Error("CNFT final body does not conserve complete input/output Value.");
}

export { sourceAt as resolveCnftSource };
