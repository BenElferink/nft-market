import type { PublicUTxO } from "@aggro/api";
import { marketOrderCan, marketProfileById, type Listing, type MarketOrderManifest } from "@aggro/types";
import { Address, Assets, CBOR, Data, KeyHash, ScriptHash, Transaction, TransactionHash, TransactionInput, TxOut } from "@evolution-sdk/evolution";
import { blake2b } from "@noble/hashes/blake2.js";
import { bytesToHex } from "./hex.ts";
import type { NetworkId } from "./network.ts";
import { cborForSemanticRead, transactionBodyBytes } from "./cbor-slices.ts";
import { decodeDatumTransaction } from "./datum-witness.ts";
import { assertMarketOrderManifest, marketOrderManifestKey } from "./market-order-manifest.ts";

export type StagedRecoveryProof = {
  txHash: string;
  sourceUtxo: { txHash: string; index: number };
  returnedUtxo: { txHash: string; index: number };
  unit: string;
  address: string;
  lovelace: string;
  assets: { unit: string; quantity: string }[];
};
export type StagedRecoveryWallet = { changeAddress: string; addresses: string[] };
/** Exact reviewed C8 body projection. Configuration authentication remains with
 * the browser builder and mandatory private validation before signing. */
export type StagedRecoveryReview = {
  kind: "tokenriot-c8";
  configurationRef: { txHash: string; index: number };
  cashier: { address: string; lovelace: string };
};
type RecoveryOptions = { cbor: string; hash: string; listing: Listing; wallet: StagedRecoveryWallet; network: NetworkId; recoveryReview?: StagedRecoveryReview };

const supportedProfiles = new Set(["jpg-legacy-buysell", "jpg-legacy-offers", "genesis-v1", "genesis-v2", "genesis-v3", "genesis-v4", "cnft-v1", "cnft-v2", "cnft-v3-direct", "flipr-v1", "flipr-v2", "jab-legacy", "tokenriot-market"]);
const hashPattern = /^[a-f0-9]{64}$/;
const unitPattern = /^[a-f0-9]{56}(?:[a-f0-9]{2}){0,32}$/;
const coinMaximum = 0xffffffffffffffffn;
// Output quantities are uint64 ledger Values; only mint deltas are signed.
const tokenMaximum = 0xffffffffffffffffn;
const maxRows = 5000;
const maxAssets = 256;
const maxCborHex = 65536;
function fail(message: string): never { throw new Error(message); }
function object(value: unknown): value is Record<string, unknown> { return value !== null && typeof value === "object" && !Array.isArray(value); }
function exactKeys(value: Record<string, unknown>, keys: readonly string[]): boolean { const actual = Object.keys(value); return actual.length === keys.length && actual.every(key => keys.includes(key)); }
function validRef(value: unknown): value is StagedRecoveryProof["sourceUtxo"] {
  return object(value) && exactKeys(value, ["txHash", "index"]) && typeof value.txHash === "string" && hashPattern.test(value.txHash) && typeof value.index === "number" && Number.isSafeInteger(value.index) && value.index >= 0 && value.index <= 65535;
}
function sameRef(a: StagedRecoveryProof["sourceUtxo"], b: StagedRecoveryProof["sourceUtxo"]): boolean { return a.txHash === b.txHash && a.index === b.index; }
function decimal(value: unknown, maximum: bigint, zero = false): value is string {
  return typeof value === "string" && value.length <= 20 && /^(?:0|[1-9][0-9]*)$/.test(value) && BigInt(value) >= (zero ? 0n : 1n) && BigInt(value) <= maximum;
}
function assetRows(value: unknown): StagedRecoveryProof["assets"] {
  if (!Array.isArray(value) || value.length > maxAssets) fail("Recovery assets exceed safe limits.");
  const units = new Set<string>();
  return value.map(item => {
    if (!object(item) || !exactKeys(item, ["unit", "quantity"]) || typeof item.unit !== "string" || !unitPattern.test(item.unit) || units.has(item.unit) || !decimal(item.quantity, tokenMaximum)) fail("Malformed or duplicate recovery asset.");
    units.add(item.unit);
    return { unit: item.unit, quantity: item.quantity };
  }).sort((a, b) => a.unit.localeCompare(b.unit));
}
function keyAddress(value: unknown, network: NetworkId): Address.Address {
  if (typeof value !== "string" || value.length > 200) fail("Malformed recovery wallet address.");
  let address: Address.Address;
  try { address = Address.fromBech32(value); } catch { return fail("Malformed recovery wallet address."); }
  if (Address.toBech32(address) !== value || address.networkId !== (network === "mainnet" ? 1 : 0) || address.paymentCredential._tag !== "KeyHash") fail("Recovery requires a payment-key address on this network.");
  return address;
}
function paymentKey(address: Address.Address): string {
  if (address.paymentCredential._tag !== "KeyHash") return fail("Recovery requires a payment-key address.");
  return KeyHash.toHex(address.paymentCredential);
}
function walletAddresses(wallet: StagedRecoveryWallet, network: NetworkId): Array<{ address: string; key: string }> {
  if (!object(wallet) || !Array.isArray(wallet.addresses) || wallet.addresses.length > maxRows || typeof wallet.changeAddress !== "string") fail("Recovery wallet addresses exceed safe limits.");
  return [...new Set([wallet.changeAddress, ...wallet.addresses])].map(address => ({ address, key: paymentKey(keyAddress(address, network)) }));
}

export function parseStagedRecoveryReview(value: unknown): StagedRecoveryReview | undefined {
  if (value === undefined) return undefined;
  if (!object(value) || !exactKeys(value, ["kind", "configurationRef", "cashier"]) || value.kind !== "tokenriot-c8" || !validRef(value.configurationRef) || !object(value.cashier) || !exactKeys(value.cashier, ["address", "lovelace"]) || typeof value.cashier.address !== "string" || !decimal(value.cashier.lovelace, coinMaximum)) fail("Malformed staged C8 review.");
  keyAddress(value.cashier.address, "mainnet");
  return { kind: "tokenriot-c8", configurationRef: { ...value.configurationRef }, cashier: { address: value.cashier.address, lovelace: value.cashier.lovelace } };
}

function sourceManifest(listing: Listing): MarketOrderManifest | undefined {
  const manifest = listing.marketOrder;
  if (!manifest) return undefined;
  assertMarketOrderManifest(manifest);
  if (manifest.profile !== listing.marketProfile || manifest.source.address !== listing.marketAddress || !sameRef(manifest.source.ref, listing.utxo) || manifest.makerAuthority !== paymentKey(keyAddress(listing.seller, "mainnet")) || manifest.source.value.assets?.find(asset => asset.unit === listing.asset.unit)?.quantity !== "1") fail("Recovery complete source manifest differs from its original listing.");
  return manifest;
}

/** Inspect the original wire structure without normalizing historic datum CBOR.
 * Duplicate semantic map keys and ignored trailing data cannot become a proof. */
function boundedCbor(hex: string): CBOR.CBOR {
  if (typeof hex !== "string" || hex.length === 0 || hex.length > maxCborHex || hex.length % 2 || !/^[a-fA-F0-9]+$/.test(hex)) fail("Malformed or oversized recovery CBOR.");
  const captured = CBOR.fromCBORHexWithFormat(cborForSemanticRead(hex));
  let nodes = 0;
  function visit(value: CBOR.CBOR, format: CBOR.CBORFormat, depth: number): void {
    if (++nodes > 16000 || depth > 64) fail("Recovery CBOR exceeds safe structural limits.");
    if (Array.isArray(value)) {
      if (format._tag !== "array" || value.length !== format.children.length) fail("Malformed recovery CBOR array.");
      value.forEach((child, index) => visit(child, format.children[index]!, depth + 1));
    } else if (value instanceof Map) {
      if (format._tag !== "map" || value.size !== format.entries.length) fail("Duplicate recovery CBOR map keys.");
      const seen = new Set<string>();
      [...value].forEach(([key, child], index) => {
        const semanticKey = CBOR.toCBORHex(key, CBOR.CANONICAL_OPTIONS);
        if (seen.has(semanticKey)) fail("Duplicate recovery CBOR map keys.");
        seen.add(semanticKey);
        visit(key, format.entries[index]![0], depth + 1);
        visit(child, format.entries[index]![1], depth + 1);
      });
    } else if (CBOR.isTag(value)) {
      if (format._tag !== "tag") fail("Malformed recovery CBOR tag.");
      visit(value.value, format.child, depth + 1);
    }
  }
  visit(captured.value, captured.format, 0);
  return captured.value;
}

function outputValue(output: TxOut.TransactionOutput): { lovelace: string; assets: StagedRecoveryProof["assets"] } {
  const lovelace = Assets.lovelaceOf(output.assets).toString();
  if (!decimal(lovelace, coinMaximum)) fail("Recovery output has invalid lovelace.");
  return { lovelace, assets: assetRows(Assets.getUnits(output.assets).filter(unit => unit !== "lovelace").map(unit => ({ unit, quantity: Assets.getByUnit(output.assets, unit).toString() }))) };
}

function knownOutputFields(value: CBOR.CBOR): void {
  if (value instanceof Map) {
    if (value.size < 2 || [...value.keys()].some(key => typeof key !== "bigint" || ![0n, 1n, 2n, 3n].includes(key))) fail("Recovery output contains unsupported fields.");
  } else if (!Array.isArray(value) || value.length < 2 || value.length > 3) fail("Malformed recovery output.");
}

/** Snapshot only an independently validated recovery transaction. This does not
 * replace the backend's source, datum, ownership, value, or signature checks.
 * On restoration, rederive this snapshot from the original CBOR and listing;
 * a persisted snapshot alone is not cryptographic evidence of recovery. */
export function deriveStagedRecoveryProof(options: RecoveryOptions): StagedRecoveryProof {
  const { cbor, hash, listing, wallet, network } = options;
  const recoveryReview = parseStagedRecoveryReview(options.recoveryReview);
  if (network !== "mainnet" || !hashPattern.test(hash) || !supportedProfiles.has(listing.marketProfile ?? "") || !marketOrderCan(listing, "unlist") || marketProfileById(listing.marketProfile!)?.migration !== "staged" || listing.chain !== undefined && listing.chain !== "cardano") fail("This listing has no verified staged recovery profile.");
  if (recoveryReview && listing.marketProfile !== "tokenriot-market") fail("A staged C8 review requires its exact Token Riot source.");
  if (!validRef(listing.utxo) || !unitPattern.test(listing.asset.unit) || listing.asset.policyId + listing.asset.assetName !== listing.asset.unit || listing.asset.quantity !== "1") fail("Staged recovery requires an exact quantity-one NFT source.");
  const known = walletAddresses(wallet, network), sellerKey = paymentKey(keyAddress(listing.seller, network));
  if (listing.marketOwnerKey !== undefined && listing.marketOwnerKey !== sellerKey) fail("Recovery listing owner differs from its seller payment key.");
  const ownerAddress = known.find(item => item.key === sellerKey)?.address;
  if (!ownerAddress) fail("This wallet does not control the recovery owner payment key.");
  const refundAddress = listing.marketProfile === "tokenriot-market" ? listing.seller : ownerAddress;
  const manifest = sourceManifest(listing);
  const raw = boundedCbor(cbor);
  if (!Array.isArray(raw) || raw.length !== 4 || !(raw[0] instanceof Map) || !(raw[1] instanceof Map)) fail("Malformed recovery transaction.");
  const allowedBodyKeys = new Set([0n, 1n, 2n, 3n, 7n, 8n, 11n, 13n, 14n, 15n, 16n, 17n]);
  if (recoveryReview) allowedBodyKeys.add(18n);
  if ([...raw[0].keys()].some(key => typeof key !== "bigint" || !allowedBodyKeys.has(key))) fail("Recovery transaction contains minting, references, governance, or unsupported body fields.");
  if ([...raw[1].keys()].some(key => typeof key !== "bigint" || ![0n, 1n, 2n, 3n, 4n, 5n, 6n, 7n].includes(key))) fail("Recovery transaction contains unsupported witness fields.");
  const wireOutputs = raw[0].get(1n);
  if (!Array.isArray(wireOutputs)) fail("Malformed recovery outputs.");
  wireOutputs.forEach(knownOutputFields);
  const wireCollateralReturn = raw[0].get(16n);
  if (wireCollateralReturn !== undefined) knownOutputFields(wireCollateralReturn);
  const actualHash = bytesToHex(blake2b(transactionBodyBytes(cbor), { dkLen: 32 }));
  if (actualHash !== hash || hash === listing.utxo.txHash) fail("Recovery transaction body hash does not match its original CBOR.");
  const tx = decodeDatumTransaction(cbor), body = tx.body;
  if (!tx.isValid || body.networkId !== undefined && body.networkId !== 1 || !body.inputs.length || body.inputs.length > maxRows || !body.outputs.length || body.outputs.length > 65536 || body.requiredSigners?.length !== 1 || KeyHash.toHex(body.requiredSigners[0]!) !== sellerKey || body.ttl === undefined || body.ttl <= (body.validityIntervalStart ?? 0n)) fail("Recovery requires a successful ordinary transaction and its single owner signer.");
  const inputRefs = body.inputs.map(input => ({ txHash: TransactionHash.toHex(input.transactionId), index: Number(input.index) }));
  if (inputRefs.some(ref => !validRef(ref)) || new Set(inputRefs.map(ref => `${ref.txHash}#${ref.index}`)).size !== inputRefs.length || inputRefs.filter(ref => sameRef(ref, listing.utxo)).length !== 1 || body.collateralInputs?.some(input => TransactionHash.toHex(input.transactionId) === listing.utxo.txHash && Number(input.index) === listing.utxo.index)) fail("Recovery must spend its exact source once as an ordinary input.");
  if (recoveryReview) {
    const references = body.referenceInputs?.map(input => ({ txHash: TransactionHash.toHex(input.transactionId), index: Number(input.index) })) ?? [];
    if (references.length !== 1 || !validRef(references[0]) || !sameRef(references[0], recoveryReview.configurationRef) || inputRefs.some(ref => sameRef(ref, recoveryReview.configurationRef)) || body.collateralInputs?.some(input => TransactionHash.toHex(input.transactionId) === recoveryReview.configurationRef.txHash && Number(input.index) === recoveryReview.configurationRef.index)) fail("Staged C8 recovery requires only its exact reviewed configuration reference.");
  }
  const profile = marketProfileById(listing.marketProfile!)!, witness = tx.witnessSet;
  const scripts = [...witness.plutusV1Scripts ?? [], ...witness.plutusV2Scripts ?? [], ...witness.plutusV3Scripts ?? []];
  const expectedScript = profile.language === "PlutusV1" ? witness.plutusV1Scripts : witness.plutusV2Scripts;
  if (scripts.length !== 1 || expectedScript?.length !== 1 || ScriptHash.toHex(ScriptHash.fromScript(scripts[0]!)) !== profile.paymentHash || witness.nativeScripts?.length || witness.bootstrapWitnesses?.length) fail("Recovery must contain only its pinned venue script.");
  const redeemers = witness.redeemers?._tag === "RedeemerArray" ? [...witness.redeemers.value] : [...witness.redeemers?.toArray() ?? []];
  const redeemer = redeemers[0], cancellation = recoveryReview ? 8n : ["jpg-legacy-buysell", "genesis-v1", "genesis-v2", "genesis-v3", "genesis-v4", "flipr-v1", "flipr-v2", "jab-legacy"].includes(profile.id) ? 1n : 0n;
  if (redeemers.length !== 1 || !redeemer || redeemer.tag !== "spend" || redeemer.index !== BigInt(inputRefs.findIndex(ref => sameRef(ref, listing.utxo))) || !(redeemer.data instanceof Data.Constr) || redeemer.data.index !== cancellation || redeemer.data.fields.length !== 0) fail("Recovery requires the exact single owner cancellation redeemer.");
  if (recoveryReview) {
    const cashier = body.outputs[1];
    if (!cashier || Address.toBech32(cashier.address) !== recoveryReview.cashier.address || cashier.datumOption || cashier.scriptRef || Assets.getUnits(cashier.assets).some(unit => unit !== "lovelace") || Assets.lovelaceOf(cashier.assets).toString() !== recoveryReview.cashier.lovelace) fail("Staged C8 cashier differs from its exact reviewed ADA output.");
  }
  const allOutputs = [...body.outputs, ...body.collateralReturn ? [body.collateralReturn] : []];
  if (allOutputs.some((output, index) => output.datumOption || output.scriptRef || !(recoveryReview && index === 1 && index < body.outputs.length) && !known.some(item => item.key === paymentKey(keyAddress(Address.toBech32(output.address), network))))) fail("Recovery outputs must remain ordinary outputs controlled by this wallet.");
  const carrying = body.outputs.map((output, index) => ({ output, index })).filter(({ output }) => Assets.getByUnit(output.assets, listing.asset.unit) !== 0n);
  if (carrying.length !== 1 || Assets.getByUnit(carrying[0]!.output.assets, listing.asset.unit) !== 1n || Address.toBech32(carrying[0]!.output.address) !== refundAddress) fail("Recovery must return the NFT once to the exact owner refund address.");
  const returned = carrying[0]!, value = outputValue(returned.output);
  if (recoveryReview && returned.index !== 0) fail("Staged C8 recovery must retain its ordered owner return.");
  if (manifest && (JSON.stringify(value.assets) !== JSON.stringify(assetRows(manifest.source.value.assets ?? [])) || BigInt(value.lovelace) < BigInt(manifest.source.value.lovelace))) fail("Recovery must return the complete original source Value to its owner.");
  return { txHash: hash, sourceUtxo: { ...listing.utxo }, returnedUtxo: { txHash: hash, index: returned.index }, unit: listing.asset.unit, address: refundAddress, ...value };
}

/** Capture only the prepared review that already passed browser and private
 * validation. Restoring it checks the original body, never today's config. */
export function stagedRecoveryReview(options: Omit<RecoveryOptions, "recoveryReview"> & { intent: unknown }): StagedRecoveryReview | undefined {
  boundedCbor(options.cbor);
  const tx = decodeDatumTransaction(options.cbor), redeemers = tx.witnessSet.redeemers?._tag === "RedeemerArray" ? [...tx.witnessSet.redeemers.value] : [...tx.witnessSet.redeemers?.toArray() ?? []];
  if (!redeemers.some(redeemer => redeemer.data instanceof Data.Constr && redeemer.data.index === 8n)) {
    deriveStagedRecoveryProof(options);
    return undefined;
  }
  const intent = options.intent;
  if (options.listing.marketProfile !== "tokenriot-market" || !object(intent) || intent.kind !== "unlist" || intent.venue !== "tokenriot" || intent.chain !== "cardano" || intent.aggroService !== false || !object(intent.build) || intent.build.action !== "unlist" || Object.entries(intent.build).some(([key, value]) => !["action", "listings"].includes(key) && value !== undefined) || !Array.isArray(intent.build.listings) || intent.build.listings.length !== 1 || !object(intent.build.listings[0])) fail("Staged C8 recovery requires its exact prepared single-source unlist.");
  const prepared = intent.build.listings[0], original = options.listing;
  if (!validRef(prepared.utxo) || !sameRef(prepared.utxo, original.utxo) || prepared.venue !== original.venue || prepared.marketProfile !== original.marketProfile || prepared.marketAddress !== original.marketAddress || prepared.seller !== original.seller || prepared.marketOwnerKey !== original.marketOwnerKey || !object(prepared.asset) || prepared.asset.unit !== original.asset.unit || prepared.asset.quantity !== "1" || prepared.asset.policyId !== original.asset.policyId || prepared.asset.assetName !== original.asset.assetName || prepared.collectionPolicyId !== original.collectionPolicyId || !object(prepared.marketOrder)) fail("Staged C8 prepared source differs from its original listing.");
  // The shared manifest validator checks all nested quantities and allocations;
  // malformed unknown input throws before it can become a projection receipt.
  const manifest = prepared.marketOrder as MarketOrderManifest;
  const proofListing = { ...original, marketOrder: manifest };
  sourceManifest(proofListing);
  if (manifest.refundAddress !== original.seller || manifest.offered.length !== 0 || manifest.walletFunding?.length || manifest.sourceAllocations?.length !== 1 || manifest.sourceAllocations[0]!.role !== "maker" || manifest.sourceAllocations[0]!.address !== original.seller || manifest.sourceAllocations[0]!.value.lovelace !== manifest.source.value.lovelace || JSON.stringify(assetRows(manifest.sourceAllocations[0]!.value.assets ?? [])) !== JSON.stringify(assetRows(manifest.source.value.assets ?? []))) fail("Staged C8 review must allocate its complete original Value to the owner.");
  if (original.marketOrder) {
    sourceManifest(original);
    const immutable = (value: MarketOrderManifest) => marketOrderManifestKey({ ...value, offered: [], sourceAllocations: undefined, walletFunding: undefined });
    if (immutable(manifest) !== immutable(original.marketOrder)) fail("Staged C8 original source or obligations changed during preparation.");
  }
  const terms = prepared.marketTerms;
  if (!object(terms) || terms.sellerLovelace !== "0" || terms.royaltyLovelace !== "0" || terms.nftDepositLovelace !== "0" || terms.escrowLovelace !== manifest.source.value.lovelace || terms.depositLovelace !== manifest.source.value.lovelace || !decimal(terms.venueFeeLovelace, coinMaximum, true) || !Array.isArray(terms.payouts) || terms.payouts.length !== 1 || !object(terms.payouts[0])) fail("Staged C8 review has conflicting recovery terms.");
  const fee = terms.payouts[0], references = tx.body.referenceInputs;
  if (fee.label !== "Venue fee" || typeof fee.address !== "string" || !decimal(fee.lovelace, coinMaximum) || assetRows(fee.assets ?? []).length !== 0 || BigInt(fee.lovelace) < BigInt(terms.venueFeeLovelace) || references?.length !== 1) fail("Staged C8 review requires one exact physical cashier payout and configuration reference.");
  const review = parseStagedRecoveryReview({ kind: "tokenriot-c8", configurationRef: { txHash: TransactionHash.toHex(references[0]!.transactionId), index: Number(references[0]!.index) }, cashier: { address: fee.address, lovelace: fee.lovelace } })!;
  const proof = deriveStagedRecoveryProof({ ...options, listing: proofListing, recoveryReview: review });
  if (!Array.isArray(intent.payouts) || intent.payouts.length < 2 || intent.payouts.length > 3 || !object(intent.payouts[0]) || !object(intent.payouts[1])) fail("Staged C8 ordered confirmation is incomplete.");
  const returned = intent.payouts[0], charged = intent.payouts[1];
  if (returned.label !== "Returned to you" || returned.side !== "info" || returned.address !== original.seller || returned.lovelace !== manifest.source.value.lovelace || JSON.stringify(assetRows(returned.assets ?? [])) !== JSON.stringify(assetRows(manifest.source.value.assets ?? [])) || charged.label !== "Venue fee" || charged.side !== "debit" || charged.address !== fee.address || charged.lovelace !== terms.venueFeeLovelace || assetRows(charged.assets ?? []).length !== 0) fail("Staged C8 ordered return or fee differs from its prepared terms.");
  const funding = BigInt(proof.lovelace) - BigInt(manifest.source.value.lovelace) + BigInt(fee.lovelace) - BigInt(terms.venueFeeLovelace), extra = intent.payouts[2];
  if (funding === 0n ? extra !== undefined : !object(extra) || extra.label !== "Additional output funding" || extra.side !== "debit" || extra.address !== options.wallet.changeAddress || extra.lovelace !== funding.toString() || assetRows(extra.assets ?? []).length !== 0) fail("Staged C8 current output funding differs from its prepared confirmation.");
  return review;
}

function checkedProof(proof: StagedRecoveryProof, network: NetworkId, wallet: StagedRecoveryWallet): StagedRecoveryProof["assets"] {
  if (!object(proof) || !exactKeys(proof, ["txHash", "sourceUtxo", "returnedUtxo", "unit", "address", "lovelace", "assets"]) || typeof proof.txHash !== "string" || !hashPattern.test(proof.txHash) || !validRef(proof.sourceUtxo) || !validRef(proof.returnedUtxo) || proof.returnedUtxo.txHash !== proof.txHash || proof.sourceUtxo.txHash === proof.txHash || typeof proof.unit !== "string" || !unitPattern.test(proof.unit) || !decimal(proof.lovelace, coinMaximum)) fail("Malformed staged recovery proof.");
  const key = paymentKey(keyAddress(proof.address, network));
  if (network !== "mainnet" || !walletAddresses(wallet, network).some(item => item.key === key)) fail("This wallet does not control the recovered output.");
  const assets = assetRows(proof.assets);
  if (assets.find(asset => asset.unit === proof.unit)?.quantity !== "1") fail("Recovery proof must retain its exact quantity-one NFT.");
  return assets;
}

/** A confirmed transaction alone is insufficient. Require the original ordinary
 * output to remain live with its complete original value and owner address. */
export function assertStagedRecoveryOutput(proof: StagedRecoveryProof, rows: PublicUTxO[], network: NetworkId, wallet: StagedRecoveryWallet): void {
  const expectedAssets = checkedProof(proof, network, wallet);
  if (!Array.isArray(rows) || rows.length > maxRows) fail("Recovery output response exceeds safe limits.");
  const seen = new Set<string>();
  const carrying: PublicUTxO[] = [];
  for (const row of rows) {
    if (!object(row) || !validRef({ txHash: row.txHash, index: row.index }) || !decimal(row.lovelace, coinMaximum, true)) fail("Malformed recovery chain output.");
    const ref = `${row.txHash}#${row.index}`;
    if (seen.has(ref)) fail("Recovery output response contains duplicate references.");
    seen.add(ref);
    const assets = assetRows(row.assets);
    if (assets.some(asset => asset.unit === proof.unit)) carrying.push(row);
  }
  if (carrying.length !== 1) fail("The original recovered NFT output is missing, spent, or ambiguous.");
  const row = carrying[0]!;
  if (!sameRef(row, proof.returnedUtxo) || row.address !== proof.address || row.lovelace !== proof.lovelace || JSON.stringify(assetRows(row.assets)) !== JSON.stringify(expectedAssets) || row.datumType || row.datumHash || row.datum !== undefined && row.datum !== null || row.referenceScript) fail("The recovered output differs from its confirmed transaction. Refresh recovery before relisting.");
  keyAddress(row.address, network);
}

/** Fresh CIP-30 holdings provide a second liveness check. They never replace the
 * authoritative node outref read or authorize a replacement wallet transaction. */
export function verifyStagedWalletOutput(proof: StagedRecoveryProof, cborUtxos: readonly string[], network: NetworkId, wallet: StagedRecoveryWallet): void {
  checkedProof(proof, network, wallet);
  if (!Array.isArray(cborUtxos) || cborUtxos.length > maxRows) fail("Recovery wallet UTxOs exceed safe limits.");
  let bytes = 0;
  const rows: PublicUTxO[] = cborUtxos.map(hex => {
    if (typeof hex !== "string" || (bytes += hex.length / 2) > 4_000_000) fail("Recovery wallet UTxOs exceed safe limits.");
    const pair = boundedCbor(hex);
    if (!Array.isArray(pair) || pair.length !== 2) fail("Malformed recovery wallet UTxO pair.");
    knownOutputFields(pair[1]!);
    const input = TransactionInput.fromCBORBytes(CBOR.toCBORBytes(pair[0]!)), output = TxOut.fromCBORBytes(CBOR.toCBORBytes(pair[1]!));
    const value = outputValue(output);
    return { txHash: TransactionHash.toHex(input.transactionId), index: Number(input.index), address: Address.toBech32(output.address), ...value, ...(output.datumOption ? { datumType: "hash" as const } : {}), ...(output.scriptRef ? { referenceScript: { language: "Native" as const, cbor: "" } } : {}) };
  });
  assertStagedRecoveryOutput(proof, rows, network, wallet);
}
