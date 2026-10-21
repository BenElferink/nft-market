import { createAPIClient, type PublicUTxO } from "@aggro/api";
import {
  Address, Assets, Data, DatumHash, Effect, InlineDatum, NativeScripts, PlutusV1, PlutusV2, PlutusV3,
  ProviderError, Redeemer, Transaction, TransactionHash, UTxO, Time, mainnet, preprod, preview,
} from "@evolution-sdk/evolution";
import type { Provider, ProviderEffect, ProtocolParameters } from "@evolution-sdk/evolution/sdk/provider/Provider";
import { makeTxBuilder, type ReadOnlyTransactionBuilder } from "@evolution-sdk/evolution/sdk/builders/TransactionBuilder";
import type { NetworkId } from "./network.ts";
import { hexToBytes } from "./hex.ts";
import { authenticateDatum, serializeDatumTransaction, withDatumWitnesses } from "./datum-witness.ts";

export type PublicAPI = ReturnType<typeof createAPIClient>;

// The SDK datum value does not expose its original wire preimage. Retain that
// public chain evidence without changing the UTxO or normalizing its CBOR.
const inlineDatumWire = new WeakMap<UTxO.UTxO, Readonly<{ cbor: string; hash?: string }>>();
export function rawInlineDatum(utxo: UTxO.UTxO): Readonly<{ cbor: string; hash?: string }> | undefined {
  return inlineDatumWire.get(utxo);
}

export function decodeUTxO(row: PublicUTxO): UTxO.UTxO {
  let assets = Assets.fromLovelace(BigInt(row.lovelace));
  for (const asset of row.assets) assets = Assets.merge(assets, Assets.fromHexStrings(asset.unit.slice(0, 56), asset.unit.slice(56), BigInt(asset.quantity), 0n));
  const script = row.referenceScript;
  const scriptRef = script ? script.language === "PlutusV3" ? new PlutusV3.PlutusV3({ bytes: hexToBytes(script.cbor) })
    : script.language === "PlutusV2" ? new PlutusV2.PlutusV2({ bytes: hexToBytes(script.cbor) })
    : script.language === "PlutusV1" ? new PlutusV1.PlutusV1({ bytes: hexToBytes(script.cbor) })
    : script.language === "Native" ? NativeScripts.fromCBORHex(script.cbor) : (() => { throw new Error("Unsupported reference script language."); })() : undefined;
  if (row.datumType === "inline" && typeof row.datum !== "string") throw new Error("Malformed inline chain datum.");
  const utxo = new UTxO.UTxO({ transactionId: TransactionHash.fromHex(row.txHash), index: BigInt(row.index), address: Address.fromBech32(row.address), assets,
    datumOption: row.datumType === "inline" ? new InlineDatum.InlineDatum({ data: Data.fromCBORHex(row.datum as string) }) : row.datumHash ? DatumHash.fromHex(row.datumHash) : undefined,
    scriptRef,
  });
  if (row.datumType === "inline" && typeof row.datum === "string") inlineDatumWire.set(utxo, Object.freeze({ cbor: row.datum, ...(row.datumHash ? { hash: row.datumHash } : {}) }));
  return utxo;
}

/** Public SDK interfaces only. No authenticated provider, signing key or synthetic chain input. */
export function makePublicProvider(api: PublicAPI): Provider {
  const promises: Omit<Provider, "effect"> = {
    async getProtocolParameters() {
      const row = await api.protocol();
      return { ...row, keyDeposit: BigInt(row.keyDeposit), poolDeposit: BigInt(row.poolDeposit), drepDeposit: BigInt(row.drepDeposit), govActionDeposit: BigInt(row.govActionDeposit), maxTxExMem: BigInt(row.maxTxExMem), maxTxExSteps: BigInt(row.maxTxExSteps), coinsPerUtxoByte: BigInt(row.coinsPerUtxoByte) } as ProtocolParameters;
    },
    async getUtxos(address) {
      if (!(address instanceof Address.Address)) throw new Error("Public transaction queries require a complete address.");
      return (await api.utxos({ body: { address: Address.toBech32(address) } })).map(decodeUTxO);
    },
    async getUtxosWithUnit(address, unit) {
      if (!(address instanceof Address.Address)) throw new Error("Public transaction queries require a complete address.");
      return (await api.utxos({ body: { unit } })).filter(row => row.address === Address.toBech32(address) && row.assets.some(asset => asset.unit===unit && BigInt(asset.quantity)>0n)).map(decodeUTxO);
    },
    async getUtxoByUnit(unit) {
      const rows = await api.utxos({ body: { unit } });
      if (rows.length !== 1) throw new Error("Asset output is missing or ambiguous.");
      return decodeUTxO(rows[0]!);
    },
    async getUtxosByOutRef(inputs) {
      return (await api.utxos({ body: { refs: inputs.map(input => ({ txHash: TransactionHash.toHex(input.transactionId), index: Number(input.index) })) } })).map(decodeUTxO);
    },
    async getDelegation() { throw new Error("Delegation is outside marketplace transaction construction."); },
    async getDatum(hash) { const expected = DatumHash.toHex(hash); return authenticateDatum((await api.datum({ path: { hash: expected } })).cbor, expected).data; },
    async awaitTx(hash, interval = 3000, timeout = 120000) {
      const deadline = Date.now() + Math.min(Math.max(timeout, 0), 300000);
      do {
        if ((await api.transactionStatus({ path: { hash: TransactionHash.toHex(hash) } })).confirmed) return true;
        const remaining = deadline - Date.now();
        if (remaining <= 0) break;
        await new Promise(resolve => setTimeout(resolve, Math.min(Math.max(interval, 500), remaining)));
      } while (Date.now() < deadline);
      return false;
    },
    async submitTx() { throw new Error("Submit unsigned CBOR and key witnesses through validated marketplace submission."); },
    async evaluateTx(tx, additional) {
      if (additional?.length) throw new Error("Synthetic UTxOs are forbidden on the public API.");
      // Evolution 0.5.13 has no hash-datum witness resolution. Resolve actual
      // chain inputs here; never replace the spent output with an inline datum.
      const rows = tx.body.inputs.length && tx.witnessSet.redeemers?.size ? await api.utxos({ body: { refs: tx.body.inputs.map(input => ({ txHash: TransactionHash.toHex(input.transactionId), index: Number(input.index) })) } }) : [];
      const datums = await Promise.all(rows.filter(row => row.datumType === "hash" && Address.fromBech32(row.address).paymentCredential._tag === "ScriptHash" && tx.body.inputs.some(input => TransactionHash.toHex(input.transactionId) === row.txHash && input.index === BigInt(row.index))).map(async row => {
        if (!row.datumHash) throw new Error("Chain hash-datum output is missing its datum hash.");
        return authenticateDatum((await api.datum({ path: { hash: row.datumHash } })).cbor, row.datumHash);
      }));
      const evaluated = datums.length ? withDatumWitnesses(tx, datums, await promises.getProtocolParameters()) : tx;
      return (await api.evaluate({ body: { cbor: serializeDatumTransaction(evaluated) } })).map(row => ({
        redeemer_tag: row.tag as Redeemer.RedeemerTag, redeemer_index: row.index,
        ex_units: new Redeemer.ExUnits({ mem: BigInt(row.memory), steps: BigInt(row.cpu) }),
      }));
    },
  };
  const effect = Object.fromEntries(Object.entries(promises).map(([name, method]) => [name, (...args: unknown[]) => Effect.tryPromise({
    try: () => (method as (...args: unknown[]) => Promise<unknown>)(...args),
    catch: cause => new ProviderError({ cause, message: cause instanceof Error ? cause.message : "Public chain API failed." }),
  })])) as unknown as ProviderEffect;
  return { ...promises, effect };
}

export type PublicChainClient = Provider & { newTx: () => ReadOnlyTransactionBuilder; scriptByHash: (hash: string) => ReturnType<PublicAPI["script"]>; datumByHash?: (hash: string) => ReturnType<PublicAPI["datum"]>; getUtxosForAddresses?: (addresses: string[]) => Promise<UTxO.UTxO[]>; getCurrentTime?: () => Promise<bigint> };
export function makePublicChainClient(api: PublicAPI, network: NetworkId): PublicChainClient {
  const provider = makePublicProvider(api);
  const chain = network === "mainnet" ? mainnet : network === "preprod" ? preprod : preview;
  return { ...provider,
    getCurrentTime: async () => {
      const context = await api.chainContext();
      if (context.network!==network || !/^[0-9]+$/.test(context.unixTimeMs) || !/^[0-9]+$/.test(context.slot) || !/^[0-9]+$/.test(context.blockSlot)) throw new Error("Invalid authoritative chain clock.");
      const time = BigInt(context.unixTimeMs),slot=BigInt(context.slot),block=BigInt(context.blockSlot);
      if (Time.unixTimeToSlot(time,chain.slotConfig)!==slot || block>slot+30n || slot-block>900n) throw new Error("Chain clock and provider tip disagree.");
      return time;
    },
    getUtxosForAddresses: async addresses => (await api.utxos({ body: { addresses } })).map(decodeUTxO), newTx: () => makeTxBuilder({ provider, chain }), scriptByHash: hash => api.script({ path: { hash } }), datumByHash: hash => api.datum({ path: { hash } }) };
}
