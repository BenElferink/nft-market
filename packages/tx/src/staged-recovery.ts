import type { PublicUTxO } from "@aggro/api";
import { marketOrderCan, marketProfileById, type Listing } from "@aggro/types";
import { Address, Assets, CBOR, Data, KeyHash, ScriptHash, Transaction, TransactionHash, TransactionInput, TxOut } from "@evolution-sdk/evolution";
import { blake2b } from "@noble/hashes/blake2.js";
import { bytesToHex } from "./hex.ts";
import type { NetworkId } from "./network.ts";
import { cborForSemanticRead, transactionBodyBytes } from "./cbor-slices.ts";
import { decodeDatumTransaction } from "./datum-witness.ts";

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
export function deriveStagedRecoveryProof(options: { cbor: string; hash: string; listing: Listing; wallet: StagedRecoveryWallet; network: NetworkId }): StagedRecoveryProof {
  const { cbor, hash, listing, wallet, network } = options;
  if (network !== "mainnet" || !hashPattern.test(hash) || !supportedProfiles.has(listing.marketProfile ?? "") || !marketOrderCan(listing, "unlist") || marketProfileById(listing.marketProfile!)?.migration !== "staged" || listing.chain !== undefined && listing.chain !== "cardano") fail("This listing has no verified staged recovery profile.");
  if (!validRef(listing.utxo) || !unitPattern.test(listing.asset.unit) || listing.asset.policyId + listing.asset.assetName !== listing.asset.unit || listing.asset.quantity !== "1") fail("Staged recovery requires an exact quantity-one NFT source.");
  const known = walletAddresses(wallet, network), sellerKey = paymentKey(keyAddress(listing.seller, network));
  if (listing.marketOwnerKey !== undefined && listing.marketOwnerKey !== sellerKey) fail("Recovery listing owner differs from its seller payment key.");
  const ownerAddress = known.find(item => item.key === sellerKey)?.address;
  if (!ownerAddress) fail("This wallet does not control the recovery owner payment key.");
  const refundAddress = listing.marketProfile === "tokenriot-market" ? listing.seller : ownerAddress;
  const raw = boundedCbor(cbor);
  if (!Array.isArray(raw) || raw.length !== 4 || !(raw[0] instanceof Map) || !(raw[1] instanceof Map)) fail("Malformed recovery transaction.");
  const allowedBodyKeys = new Set([0n, 1n, 2n, 3n, 7n, 8n, 11n, 13n, 14n, 15n, 16n, 17n]);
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
  const profile = marketProfileById(listing.marketProfile!)!, witness = tx.witnessSet;
  const scripts = [...witness.plutusV1Scripts ?? [], ...witness.plutusV2Scripts ?? [], ...witness.plutusV3Scripts ?? []];
  const expectedScript = profile.language === "PlutusV1" ? witness.plutusV1Scripts : witness.plutusV2Scripts;
  if (scripts.length !== 1 || expectedScript?.length !== 1 || ScriptHash.toHex(ScriptHash.fromScript(scripts[0]!)) !== profile.paymentHash || witness.nativeScripts?.length || witness.bootstrapWitnesses?.length) fail("Recovery must contain only its pinned venue script.");
  const redeemers = witness.redeemers?._tag === "RedeemerArray" ? [...witness.redeemers.value] : [...witness.redeemers?.toArray() ?? []];
  const redeemer = redeemers[0], cancellation = ["jpg-legacy-buysell", "genesis-v1", "genesis-v2", "genesis-v3", "genesis-v4", "flipr-v1", "flipr-v2", "jab-legacy"].includes(profile.id) ? 1n : 0n;
  if (redeemers.length !== 1 || !redeemer || redeemer.tag !== "spend" || redeemer.index !== BigInt(inputRefs.findIndex(ref => sameRef(ref, listing.utxo))) || !(redeemer.data instanceof Data.Constr) || redeemer.data.index !== cancellation || redeemer.data.fields.length !== 0) fail("Recovery requires the exact single owner cancellation redeemer.");
  const allOutputs = [...body.outputs, ...body.collateralReturn ? [body.collateralReturn] : []];
  if (allOutputs.some(output => output.datumOption || output.scriptRef || !known.some(item => item.key === paymentKey(keyAddress(Address.toBech32(output.address), network))))) fail("Recovery outputs must remain ordinary outputs controlled by this wallet.");
  const carrying = body.outputs.map((output, index) => ({ output, index })).filter(({ output }) => Assets.getByUnit(output.assets, listing.asset.unit) !== 0n);
  if (carrying.length !== 1 || Assets.getByUnit(carrying[0]!.output.assets, listing.asset.unit) !== 1n || Address.toBech32(carrying[0]!.output.address) !== refundAddress) fail("Recovery must return the NFT once to the exact owner refund address.");
  const returned = carrying[0]!, value = outputValue(returned.output);
  return { txHash: hash, sourceUtxo: { ...listing.utxo }, returnedUtxo: { txHash: hash, index: returned.index }, unit: listing.asset.unit, address: refundAddress, ...value };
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
