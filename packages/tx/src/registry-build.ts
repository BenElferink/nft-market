import {
  Address, Assets, Data, InlineDatum, KeyHash, Mint, Script, ScriptRef, ScriptHash, Transaction, TransactionHash,
  TransactionInput, TxOut, type UTxO,
} from "@evolution-sdk/evolution";
import { SERVICE_ADDRESS } from "@aggro/types";
import type { ChainClient } from "./evolution.ts";
import { aggroServiceFee, feeQuoteServiceFee, type FeeQuote } from "./fees.ts";
import type { NetworkId } from "./network.ts";
import { finishTransaction, loadWalletUtxos, type BuildWallet, type BuiltTx } from "./build-tx.ts";
import { hexToBytes, bytesToHex } from "./hex.ts";
import { parseRegistryDatum, registryDatum, serviceTag, REGISTRY_THREAD_NAME, type RegistryDatumFields } from "./plutus-data.ts";
import { addressFromPaymentStake, aggroScripts, contractRelease, paymentKeyHashHex, registrySeed, stakeKeyHex, serviceAddressForNetwork } from "./scripts.ts";

export { REGISTRY_THREAD_NAME };
export type RegistryOutputReference = { txHash: string; index: number };

export type RegistryBuildAction =
  | { action: "initialize" }
  | { action: "publish"; policyId: string; royaltyBps: bigint; metadataHash: string; predecessor: RegistryOutputReference }
  | { action: "update"; policyId: string; royaltyBps: bigint; metadataHash: string }
  | { action: "transfer" | "claim"; policyId: string; newOwnerAddress: string };

const constr = (index: number, fields: Data.Data[]) => new Data.Constr({ index: BigInt(index), fields });
const option = (value: string | null | undefined): Data.Data => value == null ? constr(1, []) : constr(0, [hexToBytes(value)]);
const inline = (data: Data.Data) => new InlineDatum.InlineDatum({ data });

export function registryThreadDatum(nextPolicy: string | null): Data.Constr {
  return constr(0, [option(nextPolicy)]);
}

/** Undefined means malformed; null means the end of the sorted list. */
export function parseRegistryThreadDatum(data: Data.Data): string | null | undefined {
  if (!(data instanceof Data.Constr) || data.index !== 0n || data.fields.length !== 1) return undefined;
  const link = data.fields[0];
  if (!(link instanceof Data.Constr)) return undefined;
  if (link.index === 1n && link.fields.length === 0) return null;
  const next = link.fields[0];
  if (link.index === 0n && link.fields.length === 1 && next instanceof Uint8Array && next.length === 28) return bytesToHex(next);
  return undefined;
}

function inputRef(utxo: UTxO.UTxO): RegistryOutputReference {
  return { txHash: TransactionHash.toHex(utxo.transactionId), index: Number(utxo.index) };
}

function id(utxo: UTxO.UTxO): string {
  const ref = inputRef(utxo);
  return `${ref.txHash}#${ref.index}`;
}

function hash(value: string, bytes: number, label: string): string {
  if (!new RegExp(`^[a-fA-F0-9]{${bytes * 2}}$`).test(value)) throw new Error(`${label} must contain exactly ${bytes} bytes of hexadecimal.`);
  return value.toLowerCase();
}

function validateRoyalty(bps: bigint, metadata: string) {
  if (bps < 0n || bps > 2_500n) throw new Error("Royalty must be between 0 and 2500 basis points.");
  return hash(metadata, 32, "Metadata hash");
}

function datumOf(utxo: UTxO.UTxO): Data.Data {
  if (utxo.datumOption?._tag !== "InlineDatum") throw new Error("Registry input must have an inline datum.");
  return utxo.datumOption.data;
}

function requireRegistryInput(utxo: UTxO.UTxO, registryAddress: string, registryPolicy: string, name: string) {
  if (Address.toBech32(utxo.address) !== registryAddress || Assets.getByUnit(utxo.assets, registryPolicy + name) !== 1n) {
    throw new Error("Registry input is not a token-authenticated record at the configured registry address.");
  }
}

function signerAvailable(wallet: BuildWallet, key: string) {
  const found = [wallet.changeAddress, ...(wallet.addresses ?? [])].some((address) => paymentKeyHashHex(address) === key);
  if (!found) throw new Error("The connected operator wallet cannot sign for the required registry owner.");
}

function serviceAddress(network: NetworkId): string {
  return serviceAddressForNetwork(network);
}

async function lookupRef(client: ChainClient, ref: RegistryOutputReference): Promise<UTxO.UTxO> {
  const txHash = hash(ref.txHash, 32, "Predecessor transaction hash");
  if (!Number.isSafeInteger(ref.index) || ref.index < 0 || ref.index > 65535) throw new Error("Invalid predecessor output index.");
  const inputs = [new TransactionInput.TransactionInput({ transactionId: TransactionHash.fromHex(txHash), index: BigInt(ref.index) })];
  const rows = await client.getUtxosByOutRef(inputs);
  const hit = rows.find((row) => id(row) === `${txHash}#${ref.index}`);
  if (!hit) throw new Error("Registry predecessor is spent or missing. Refresh the registry and rebuild.");
  return hit;
}

function exactContinuation(tx: Transaction.Transaction, input: UTxO.UTxO, nextDatum: Data.Data) {
  const expected = new TxOut.TransactionOutput({ address: input.address, assets: input.assets, datumOption: inline(nextDatum), scriptRef: input.scriptRef ? new ScriptRef.ScriptRef({ bytes: Script.toCBOR(input.scriptRef) }) : undefined });
  const encoded = TxOut.toCBORHex(expected);
  if (tx.body.outputs.filter((output) => TxOut.toCBORHex(output) === encoded).length !== 1) {
    throw new Error("Finished transaction changed the exact registry continuation.");
  }
}

function assertCreatedRecord(tx: Transaction.Transaction, registryAddress: string, policy: string, name: string, datum: Data.Data) {
  const unit = policy + name;
  const carrying = tx.body.outputs.filter((output) => Assets.getByUnit(output.assets, unit) > 0n);
  if (carrying.length !== 1 || Address.toBech32(carrying[0]!.address) !== registryAddress ||
    Assets.getByUnit(carrying[0]!.assets, unit) !== 1n || carrying[0]!.datumOption?._tag !== "InlineDatum" ||
    Data.toCBORHex(carrying[0]!.datumOption.data) !== Data.toCBORHex(datum)) {
    throw new Error("Finished transaction changed the new registry record.");
  }
  if (!tx.body.mint || Mint.getAssetsByPolicyHex(tx.body.mint, policy)?.size !== 1 || Mint.getByHex(tx.body.mint, policy, name) !== 1n) {
    throw new Error("Finished transaction changed the one-token registry mint.");
  }
}

/** Builds unsigned operator transactions. This never signs or submits. */
export async function buildUnsignedRegistryTx(opts: {
  operation: RegistryBuildAction;
  feeQuote?: FeeQuote;
  network: NetworkId;
  wallet: BuildWallet;
  client: ChainClient;
}): Promise<BuiltTx> {
  const { operation, network, client } = opts;
  const wallet: BuildWallet = { ...opts.wallet, operationWalletSpends: undefined, feeQuote: opts.feeQuote, expectedServiceAddress: contractRelease(network).serviceAddress, expectedServiceLovelace: undefined };
  const fee = opts.feeQuote ? feeQuoteServiceFee(opts.feeQuote, { assetCount: 1, network, releaseId: contractRelease(network).id, changeAddress: wallet.changeAddress, action: operation.action }) : aggroServiceFee(1);
  if (operation.action !== "initialize") wallet.expectedServiceLovelace = fee;
  if (operation.action === "initialize" && opts.feeQuote) throw new Error("Registry initialization is exempt from service fees.");
  const scripts = aggroScripts(network);
  const registryPolicy = ScriptHash.toHex(ScriptHash.fromScript(scripts.registry));
  const serviceKey = paymentKeyHashHex(SERVICE_ADDRESS);
  const available = await loadWalletUtxos(client, wallet);
  let builder = client.newTx().attachScript({ script: scripts.registry });

  if (operation.action === "initialize") {
    signerAvailable(wallet, serviceKey);
    const seed = registrySeed(network);
    const input = available.find((utxo) => id(utxo) === `${seed.txHash}#${seed.index}`);
    if (!input) throw new Error("The frozen one-shot seed must be unspent and held by the connected service wallet.");
    if (paymentKeyHashHex(Address.toBech32(input.address)) !== serviceKey) throw new Error("The one-shot seed is not held by the service payment key.");
    builder = builder.collectFrom({ inputs: [input] }).addSigner({ keyHash: KeyHash.fromHex(serviceKey) })
      .mintAssets({ assets: Assets.fromHexStrings(registryPolicy, REGISTRY_THREAD_NAME, 1n, 0n), redeemer: constr(0, []), label: "registry-initialize" })
      .payToAddress({ address: Address.fromBech32(scripts.registryAddress), assets: Assets.fromHexStrings(registryPolicy, REGISTRY_THREAD_NAME, 1n, 3_000_000n), datum: inline(registryThreadDatum(null)), autoMinUtxo: true });
    return finishTransaction(client, builder, wallet, available, (tx) => assertCreatedRecord(tx, scripts.registryAddress, registryPolicy, REGISTRY_THREAD_NAME, registryThreadDatum(null)));
  }

  const policyId = hash(operation.policyId, 28, "Collection policy");
  let input: UTxO.UTxO;
  let nextDatum: Data.Data;
  let redeemer: Data.Data;
  let signer: string;
  let createdDatum: Data.Data | undefined;

  if (operation.action === "publish") {
    signer = serviceKey;
    signerAvailable(wallet, signer);
    const metadataHash = validateRoyalty(operation.royaltyBps, operation.metadataHash);
    input = await lookupRef(client, operation.predecessor);
    const currentData = datumOf(input);
    const rootNext = parseRegistryThreadDatum(currentData);
    const current = parseRegistryDatum(currentData);
    let nextPolicy: string | null;
    if (rootNext !== undefined) {
      requireRegistryInput(input, scripts.registryAddress, registryPolicy, REGISTRY_THREAD_NAME);
      nextPolicy = rootNext;
      nextDatum = registryThreadDatum(policyId);
    } else if (current) {
      requireRegistryInput(input, scripts.registryAddress, registryPolicy, current.policyId);
      if (current.policyId >= policyId) throw new Error("Collection must sort strictly after its registry predecessor; duplicates cannot be published.");
      nextPolicy = current.nextPolicy ?? null;
      nextDatum = registryDatum({ ...current, nextPolicy: policyId });
    } else {
      throw new Error("Registry predecessor datum is malformed.");
    }
    if (nextPolicy != null && policyId >= nextPolicy) throw new Error("Collection must sort strictly before its predecessor's next policy; refresh the insertion point.");
    const published: RegistryDatumFields = {
      policyId, ownerVkh: serviceKey, royaltyBps: operation.royaltyBps, metadataHash,
      ownerStake: stakeKeyHex(contractRelease(network).serviceAddress), nextPolicy,
    };
    createdDatum = registryDatum(published);
    builder = builder.mintAssets({ assets: Assets.fromHexStrings(registryPolicy, policyId, 1n, 0n),
      redeemer: constr(1, [hexToBytes(policyId), operation.royaltyBps, hexToBytes(metadataHash), option(published.ownerStake)]), label: "registry-publish" })
      .payToAddress({ address: Address.fromBech32(scripts.registryAddress), assets: Assets.fromHexStrings(registryPolicy, policyId, 1n, 2_000_000n), datum: inline(registryDatum(published)), autoMinUtxo: true });
    redeemer = constr(3, [hexToBytes(policyId)]);
  } else {
    const rows = await client.getUtxosWithUnit(Address.fromBech32(scripts.registryAddress), registryPolicy + policyId);
    if (rows.length !== 1) throw new Error("Collection must have exactly one live registry record.");
    input = rows[0]!;
    requireRegistryInput(input, scripts.registryAddress, registryPolicy, policyId);
    const current = parseRegistryDatum(datumOf(input));
    if (!current || current.policyId !== policyId) throw new Error("Registry datum does not match this collection.");
    if (operation.action === "update") {
      signer = current.ownerVkh;
      const metadataHash = validateRoyalty(operation.royaltyBps, operation.metadataHash);
      nextDatum = registryDatum({ ...current, royaltyBps: operation.royaltyBps, metadataHash });
      redeemer = constr(0, [operation.royaltyBps, hexToBytes(metadataHash)]);
    } else {
      const newAddress = Address.fromBech32(operation.newOwnerAddress);
      if (newAddress.networkId !== (network === "mainnet" ? 1 : 0)) throw new Error("New owner's address is on the wrong network.");
      const newOwner = paymentKeyHashHex(operation.newOwnerAddress);
      const newStake = stakeKeyHex(operation.newOwnerAddress);
      if (newOwner === current.ownerVkh) throw new Error("Registry transfer must change the owner payment key.");
      if (operation.action === "claim" && current.ownerVkh !== serviceKey) throw new Error("Only a collection still owned by the service key can be claimed.");
      signer = operation.action === "claim" ? serviceKey : current.ownerVkh;
      nextDatum = registryDatum({ ...current, ownerVkh: newOwner, ownerStake: newStake });
      redeemer = constr(operation.action === "transfer" ? 1 : 2, [hexToBytes(newOwner), option(newStake)]);
    }
    signerAvailable(wallet, signer);
  }

  builder = builder.collectFrom({ inputs: [input], redeemer, label: `registry-${operation.action}` })
    .addSigner({ keyHash: KeyHash.fromHex(signer) })
    .payToAddress({ address: input.address, assets: input.assets, datum: inline(nextDatum), script: input.scriptRef, autoMinUtxo: false });
  if (fee > 0n) builder = builder.payToAddress({ address: Address.fromBech32(serviceAddress(network)), assets: Assets.fromLovelace(fee), datum: inline(serviceTag()), autoMinUtxo: false });
  return finishTransaction(client, builder, wallet, available, (tx) => {
    exactContinuation(tx, input, nextDatum);
    const service = tx.body.outputs.filter(output => output.datumOption?._tag === "InlineDatum" && Data.toCBORHex(output.datumOption.data) === Data.toCBORHex(serviceTag()));
    if (fee === 0n ? service.length !== 0 : service.length !== 1 || Address.toBech32(service[0]!.address) !== serviceAddress(network) || Assets.lovelaceOf(service[0]!.assets) !== fee) throw new Error("Finished transaction changed the quoted service fee.");
    if (createdDatum) assertCreatedRecord(tx, scripts.registryAddress, registryPolicy, policyId, createdDatum);
  });
}
