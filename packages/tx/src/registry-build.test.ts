import {
  Address, AssetName, Assets, Data, InlineDatum, KeyHash, Mint, PolicyId, Script, ScriptRef,
  ScriptHash, Transaction, TransactionBody, TransactionHash, TransactionInput, TransactionWitnessSet, TxOut, UTxO,
} from "@evolution-sdk/evolution";
import { SERVICE_ADDRESS } from "@aggro/types";
import { describe, expect, it, vi } from "vitest";
import type { ChainClient } from "./evolution.ts";
import { aggroScripts, addressFromPaymentStake, paymentKeyHashHex, registrySeed } from "./scripts.ts";
import { registryDatum, parseRegistryDatum, PayRole } from "./plutus-data.ts";
import { buildUnsignedRegistryTx, parseRegistryThreadDatum, REGISTRY_THREAD_NAME, registryThreadDatum, type RegistryBuildAction } from "./registry-build.ts";

const policy = "aa".repeat(28), upper = "bb".repeat(28), lower = "99".repeat(28);
const metadata = "ff".repeat(32);
const newOwner = addressFromPaymentStake("22".repeat(28), "33".repeat(28), "mainnet");
const serviceKey = paymentKeyHashHex(SERVICE_ADDRESS);

function utxo(hash: string, address: string, assets: Assets.Assets, data?: Data.Data) {
  return new UTxO.UTxO({ transactionId: TransactionHash.fromHex(hash), index: 0n,
    address: Address.fromBech32(address), assets, datumOption: data ? new InlineDatum.InlineDatum({ data }) : undefined });
}

// Provider boundary fake; the actual SDK serializes the assembled outputs,
// mint and body for assertions. Aiken tests execute the paired validators.
function fixture(owner = serviceKey, rootNext: string | null = null) {
  const scripts = aggroScripts("mainnet"), registryPolicy = ScriptHash.toHex(ScriptHash.fromScript(scripts.registry));
  const seed = registrySeed("mainnet");
  const cash = utxo(seed.txHash, SERVICE_ADDRESS, Assets.fromLovelace(100_000_000n));
  const root = utxo("44".repeat(32), scripts.registryAddress, Assets.fromHexStrings(registryPolicy, REGISTRY_THREAD_NAME, 1n, 3_000_000n), registryThreadDatum(rootNext));
  const record = utxo("55".repeat(32), scripts.registryAddress, Assets.fromHexStrings(registryPolicy, policy, 1n, 3_000_000n), registryDatum({ policyId: policy, ownerVkh: owner, royaltyBps: 500n, metadataHash: metadata, ownerStake: "66".repeat(28), nextPolicy: upper }));
  const predecessor = utxo("66".repeat(32), scripts.registryAddress, Assets.fromHexStrings(registryPolicy, lower, 1n, 3_000_000n), registryDatum({ policyId: lower, ownerVkh: "77".repeat(28), royaltyBps: 750n, metadataHash: metadata, ownerStake: "88".repeat(28), nextPolicy: upper }));
  const refs = [root, record, predecessor];
  const spends: Array<{ inputs: UTxO.UTxO[]; redeemer?: Data.Data }> = [], mints: Array<{ assets: Assets.Assets; redeemer?: Data.Data }> = [];
  let mutateOutputs: ((outputs: TxOut.TransactionOutput[]) => TxOut.TransactionOutput[]) | undefined;
  const client = {
    getUtxos: vi.fn(async () => [cash]),
    getUtxosByOutRef: vi.fn(async (inputs: TransactionInput.TransactionInput[]) => refs.filter((row) => inputs.some((ref) => TransactionHash.toHex(ref.transactionId) === TransactionHash.toHex(row.transactionId) && ref.index === row.index))),
    getUtxosWithUnit: vi.fn(async () => [record]),
    getProtocolParameters: vi.fn(async () => ({ coinsPerUtxoByte: 4310n })),
    newTx: () => {
      const outputs: TxOut.TransactionOutput[] = [], inputs: UTxO.UTxO[] = [], signers: KeyHash.KeyHash[] = [];
      let mint = Mint.empty(), ttl: bigint | undefined;
      const builder = {
        attachScript: () => builder,
        addSigner: ({ keyHash }: { keyHash: KeyHash.KeyHash }) => { signers.push(keyHash); return builder; },
        collectFrom: (params: { inputs: UTxO.UTxO[]; redeemer?: Data.Data }) => { inputs.push(...params.inputs); spends.push(params); return builder; },
        mintAssets: (params: { assets: Assets.Assets; redeemer?: Data.Data }) => {
          mints.push(params);
          for (const unit of Assets.getUnits(params.assets).filter((unit) => unit !== "lovelace")) {
            mint = Mint.insert(mint, PolicyId.fromHex(unit.slice(0, 56)), AssetName.fromHex(unit.slice(56)), Assets.getByUnit(params.assets, unit) as Parameters<typeof Mint.insert>[3]);
          }
          return builder;
        },
        payToAddress: (params: { address: Address.Address; assets: Assets.Assets; datum?: InlineDatum.InlineDatum; script?: Script.Script }) => {
          outputs.push(new TxOut.TransactionOutput({ address: params.address, assets: params.assets, datumOption: params.datum, scriptRef: params.script ? new ScriptRef.ScriptRef({ bytes: Script.toCBOR(params.script) }) : undefined }));
          return builder;
        },
        setValidity: ({ to }: { to: bigint }) => { ttl = to / 1000n; return builder; },
        build: async () => ({ toTransaction: async () => new Transaction.Transaction({ body: new TransactionBody.TransactionBody({
          inputs: inputs.map((input) => new TransactionInput.TransactionInput({ transactionId: input.transactionId, index: input.index })),
          outputs: mutateOutputs ? mutateOutputs(outputs) : outputs, fee: 200_000n, ttl, requiredSigners: signers as [KeyHash.KeyHash, ...KeyHash.KeyHash[]], mint: Mint.isEmpty(mint) ? undefined : mint,
        }), witnessSet: new TransactionWitnessSet.TransactionWitnessSet({}), isValid: true, auxiliaryData: null }) }),
      };
      return builder;
    },
  };
  const build = (operation: RegistryBuildAction, changeAddress = SERVICE_ADDRESS) => buildUnsignedRegistryTx({ operation, network: "mainnet", client: client as unknown as ChainClient, wallet: { changeAddress, addresses: [changeAddress] } });
  return { build, client, refs, root, record, predecessor, cash, scripts, registryPolicy, spends, mints, mutate: (fn: typeof mutateOutputs) => { mutateOutputs = fn; } };
}

function inlineData(output: TxOut.TransactionOutput): Data.Data {
  if (output.datumOption?._tag !== "InlineDatum") throw new Error("Missing inline datum");
  return output.datumOption.data;
}

function collectionOutput(tx: Transaction.Transaction, registryPolicy: string) {
  return tx.body.outputs.find((output) => Assets.getByUnit(output.assets, registryPolicy + policy) === 1n)!;
}

const publication = (txHash: string): RegistryBuildAction => ({ action: "publish", policyId: policy, metadataHash: metadata, royaltyBps: 500n, predecessor: { txHash, index: 0 } });

describe("unsigned linked registry operator transactions", () => {
  it("initializes one thread by consuming the frozen service-wallet seed", async () => {
    const f = fixture();
    const tx = Transaction.fromCBORHex((await f.build({ action: "initialize" })).cbor);
    expect(tx.body.inputs.some((input) => TransactionHash.toHex(input.transactionId) === registrySeed("mainnet").txHash)).toBe(true);
    expect(Mint.getByHex(tx.body.mint!, f.registryPolicy, REGISTRY_THREAD_NAME)).toBe(1n);
    expect(parseRegistryThreadDatum(inlineData(tx.body.outputs[0]!))).toBeNull();
    expect(tx.body.requiredSigners?.map((key) => KeyHash.toHex(key))).toContain(serviceKey);
    expect(tx.body.ttl).toBeDefined();
    expect(tx.witnessSet.vkeyWitnesses).toBeUndefined();
  }, 20_000);

  it("rejects a missing one-shot seed or a wallet without the service key", async () => {
    const f = fixture();
    f.client.getUtxos.mockResolvedValueOnce([new UTxO.UTxO({ ...f.cash, transactionId: TransactionHash.fromHex("ee".repeat(32)) })]);
    await expect(f.build({ action: "initialize" })).rejects.toThrow(/seed must be unspent/);
    await expect(f.build({ action: "initialize" }, newOwner)).rejects.toThrow(/cannot sign/);
  });

  it("publishes between the root and its successor and pays one tagged service fee", async () => {
    const f = fixture(serviceKey, upper);
    const tx = Transaction.fromCBORHex((await f.build(publication(TransactionHash.toHex(f.root.transactionId)))).cbor);
    const record = parseRegistryDatum(inlineData(collectionOutput(tx, f.registryPolicy)))!;
    expect(record.nextPolicy).toBe(upper);
    expect(record.ownerVkh).toBe(serviceKey);
    expect(record.ownerStake).toBeTruthy();
    expect(Mint.getByHex(tx.body.mint!, f.registryPolicy, policy)).toBe(1n);
    const root = tx.body.outputs.find((output) => Assets.getByUnit(output.assets, f.registryPolicy + REGISTRY_THREAD_NAME) === 1n)!;
    expect(parseRegistryThreadDatum(inlineData(root))).toBe(policy);
    expect(Assets.lovelaceOf(root.assets)).toBe(Assets.lovelaceOf(f.root.assets));
    const fee = tx.body.outputs.find((output) => { const data = inlineData(output); return data instanceof Data.Constr && data.fields[1] instanceof Data.Constr && data.fields[1].index === BigInt(PayRole.Service); })!;
    expect(Assets.lovelaceOf(fee.assets)).toBe(2_000_000n);
    expect((inlineData(fee) as Data.Constr).fields[0]).toEqual(new Data.Constr({index:0n,fields:[new Uint8Array(32).fill(0x44),0n]}));
    expect((f.spends[0]!.redeemer as Data.Constr).index).toBe(3n);
    expect((f.mints[0]!.redeemer as Data.Constr).index).toBe(1n);
  });

  it("inserts after an owned collection without changing its owner or royalty fields", async () => {
    const f = fixture();
    const tx = Transaction.fromCBORHex((await f.build(publication(TransactionHash.toHex(f.predecessor.transactionId)))).cbor);
    const continuation = tx.body.outputs.find((output) => Assets.getByUnit(output.assets, f.registryPolicy + lower) === 1n)!;
    const prior = parseRegistryDatum(f.predecessor.datumOption!._tag === "InlineDatum" ? f.predecessor.datumOption!.data : 0n)!;
    expect(parseRegistryDatum(inlineData(continuation))).toEqual({ ...prior, nextPolicy: policy });
    expect(parseRegistryDatum(inlineData(collectionOutput(tx, f.registryPolicy)))!.nextPolicy).toBe(upper);
  });

  it("rejects duplicate and out-of-order publication instead of skipping the predecessor", async () => {
    const duplicate = fixture(serviceKey, policy);
    await expect(duplicate.build(publication(TransactionHash.toHex(duplicate.root.transactionId)))).rejects.toThrow(/strictly before/);
    const f = fixture();
    await expect(f.build(publication(TransactionHash.toHex(f.record.transactionId)))).rejects.toThrow(/strictly after/);
    await expect(f.build(publication("ee".repeat(32)))).rejects.toThrow(/spent or missing/);
  });

  it("refuses a forged tokenless predecessor and invalid metadata or royalties", async () => {
    const f = fixture();
    f.refs[0] = new UTxO.UTxO({ ...f.root, assets: Assets.fromLovelace(3_000_000n) });
    await expect(f.build(publication(TransactionHash.toHex(f.root.transactionId)))).rejects.toThrow(/token-authenticated/);
    await expect(f.build({ ...publication(TransactionHash.toHex(f.root.transactionId)), action: "publish", policyId: policy, predecessor: { txHash: TransactionHash.toHex(f.root.transactionId), index: 0 }, royaltyBps: 10_001n, metadataHash: metadata })).rejects.toThrow(/basis points/);
  });

  it("updates only the owner-signed royalty and metadata while retaining the next link", async () => {
    const f = fixture();
    const tx = Transaction.fromCBORHex((await f.build({ action: "update", policyId: policy, royaltyBps: 250n, metadataHash: "01".repeat(32) })).cbor);
    expect(parseRegistryDatum(inlineData(collectionOutput(tx, f.registryPolicy)))).toMatchObject({ ownerVkh: serviceKey, royaltyBps: 250n, ownerStake: "66".repeat(28), nextPolicy: upper });
    expect(tx.body.mint).toBeUndefined();
    expect((f.spends[0]!.redeemer as Data.Constr).index).toBe(0n);
  });

  it("transfers and claims the new owner's payment and stake together", async () => {
    for (const action of ["transfer", "claim"] as const) {
      const f = fixture();
      const tx = Transaction.fromCBORHex((await f.build({ action, policyId: policy, newOwnerAddress: newOwner })).cbor);
      expect(parseRegistryDatum(inlineData(collectionOutput(tx, f.registryPolicy)))).toMatchObject({ ownerVkh: "22".repeat(28), ownerStake: "33".repeat(28), nextPolicy: upper });
      expect((f.spends[0]!.redeemer as Data.Constr).index).toBe(action === "transfer" ? 1n : 2n);
    }
  });

  it("requires the current owner, refuses a claimed record, and rejects another network", async () => {
    const f = fixture("77".repeat(28));
    await expect(f.build({ action: "update", policyId: policy, royaltyBps: 250n, metadataHash: metadata })).rejects.toThrow(/cannot sign/);
    await expect(f.build({ action: "claim", policyId: policy, newOwnerAddress: newOwner })).rejects.toThrow(/still owned by the service/);
    const g = fixture();
    await expect(g.build({ action: "transfer", policyId: policy, newOwnerAddress: addressFromPaymentStake("22".repeat(28), null, "preprod") })).rejects.toThrow(/wrong network/);
  });

  it("checks the finished continuation and refuses a balancer changing its locked value", async () => {
    const f = fixture();
    f.mutate((outputs) => outputs.map((output) => Assets.getByUnit(output.assets, f.registryPolicy + policy) === 1n ? new TxOut.TransactionOutput({ ...output, assets: Assets.withLovelace(output.assets, 4_000_000n) }) : output));
    await expect(f.build({ action: "update", policyId: policy, royaltyBps: 250n, metadataHash: metadata })).rejects.toThrow(/exact registry continuation/);
  });
});
