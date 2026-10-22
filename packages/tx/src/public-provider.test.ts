import { Address, Assets, Data, DatumHash, Effect, NativeScripts, Redeemer, Redeemers, Transaction, TransactionBody, TransactionHash, TransactionInput, TransactionWitnessSet } from "@evolution-sdk/evolution";
import { afterEach, describe, expect, it, vi } from "vitest";
import { blake2b } from "@noble/hashes/blake2.js";
import { bytesToHex, hexToBytes } from "./hex.ts";
import type { PublicUTxO } from "@aggro/api";
import { decodeUTxO, makePublicProvider, rawInlineDatum, type PublicAPI } from "./public-provider.ts";
import { addressFromPaymentStake } from "./scripts.ts";

const wallet = addressFromPaymentStake("11".repeat(28), "22".repeat(28), "mainnet");
const unit = "ab".repeat(28) + "41";
const datumHash = DatumHash.toHex(Data.toDatumHash(1n));
const row: PublicUTxO = { txHash: "aa".repeat(32), index: 2, address: wallet, lovelace: "9007199254740993", assets: [{ unit, quantity: "9007199254740993" }], datum: "01", datumType: "inline", datumHash, referenceScript: { cbor: "4100", language: "PlutusV3" } };
function apiFixture() {
  const api = {
    utxos: vi.fn(async () => [row]),
    protocol: vi.fn(async () => ({ minFeeA: 44, minFeeB: 155381, maxTxSize: 16384, maxValSize: 5000, keyDeposit: "2000000", poolDeposit: "500000000", drepDeposit: "500000000", govActionDeposit: "100000000000", priceMem: 0.0577, priceStep: 0.0000721, maxTxExMem: "14000000", maxTxExSteps: "10000000000", coinsPerUtxoByte: "4310", collateralPercentage: 150, maxCollateralInputs: 3, minFeeRefScriptCostPerByte: 15, costModels: { PlutusV1: { "0": 1 }, PlutusV2: { "0": 2 }, PlutusV3: { "0": 3 } } })),
    datum: vi.fn(async () => ({ cbor: "01" })),
    evaluate: vi.fn(async () => [{ tag: "spend", index: 0, memory: "9007199254740993", cpu: "10000000000" }]),
    transactionStatus: vi.fn(async () => ({ confirmed: false })),
  };
  return { api, provider: makePublicProvider(api as unknown as PublicAPI) };
}
function transaction() { return new Transaction.Transaction({ body: new TransactionBody.TransactionBody({ inputs: [], outputs: [], fee: 10n, ttl: 100n }), witnessSet: TransactionWitnessSet.empty(), isValid: true, auxiliaryData: null }); }
afterEach(() => vi.useRealTimers());
describe("public Promise and Effect Cardano provider", () => {
  it("preserves exact chain integers, inline datum and raw single-CBOR script bytes", () => {
    const decoded = decodeUTxO(row);
    expect(Assets.lovelaceOf(decoded.assets)).toBe(9007199254740993n);
    expect(Assets.getByUnit(decoded.assets, unit)).toBe(9007199254740993n);
    expect(decoded.datumOption?._tag).toBe("InlineDatum");
    expect(decoded.datumOption?._tag === "InlineDatum" && Data.toCBORHex(decoded.datumOption.data)).toBe("01");
    expect(decoded.scriptRef?._tag).toBe("PlutusV3");
    expect(decoded.scriptRef?._tag === "PlutusV3" && [...decoded.scriptRef.bytes]).toEqual([0x41, 0x00]);
    const hashed = decodeUTxO({ ...row, datumType: "hash" });
    expect(hashed.datumOption?._tag).toBe("DatumHash");
    expect(hashed.datumOption?._tag === "DatumHash" && DatumHash.toHex(hashed.datumOption)).toBe(datumHash);
    expect(() => decodeUTxO({ ...row, datum: undefined })).toThrow(/inline chain datum/);
  });
  it("preserves reference script bytes across all supported ledger languages", () => {
    for (const language of ["PlutusV1", "PlutusV2", "PlutusV3"] as const) {
      const result = decodeUTxO({ ...row, referenceScript: { language, cbor: "4100" } });
      expect(result.scriptRef?._tag).toBe(language);
      const script = result.scriptRef;
      if (script?._tag === "PlutusV1" || script?._tag === "PlutusV2" || script?._tag === "PlutusV3") expect([...script.bytes]).toEqual([0x41, 0x00]);
    }
    const cbor = "8200581c" + "11".repeat(28);
    const result = decodeUTxO({ ...row, referenceScript: { language: "Native", cbor } });
    expect(result.scriptRef?._tag).toBe("NativeScript");
    if (result.scriptRef?._tag === "NativeScript") expect(NativeScripts.toCBORHex(result.scriptRef)).toBe(cbor);
  });
  it("maps address, asset and output reference requests through both public interfaces", async () => {
    const { api, provider } = apiFixture();
    const address = Address.fromBech32(wallet);
    const input = new TransactionInput.TransactionInput({ transactionId: TransactionHash.fromHex(row.txHash), index: 2n });
    expect(await provider.getUtxos(address)).toHaveLength(1);
    expect(await Effect.runPromise(provider.effect.getUtxos(address))).toHaveLength(1);
    expect(api.utxos).toHaveBeenLastCalledWith({ body: { address: wallet } });
    expect(await provider.getUtxosWithUnit(address, unit)).toHaveLength(1);
    expect(await Effect.runPromise(provider.effect.getUtxosWithUnit(address, "ef".repeat(28) + "41"))).toEqual([]);
    expect(await provider.getUtxoByUnit(unit)).toBeDefined();
    expect(await Effect.runPromise(provider.effect.getUtxoByUnit(unit))).toBeDefined();
    expect(api.utxos).toHaveBeenLastCalledWith({ body: { unit } });
    expect(await provider.getUtxosByOutRef([input])).toHaveLength(1);
    expect(await Effect.runPromise(provider.effect.getUtxosByOutRef([input]))).toHaveLength(1);
    expect(api.utxos).toHaveBeenLastCalledWith({ body: { refs: [{ txHash: row.txHash, index: 2 }] } });
  });
  it("maps protocol bigint fields and datum bytes without precision loss", async () => {
    const { api, provider } = apiFixture();
    for (const protocol of [await provider.getProtocolParameters(), await Effect.runPromise(provider.effect.getProtocolParameters())]) {
      expect(protocol.maxTxExSteps).toBe(10000000000n); expect(protocol.govActionDeposit).toBe(100000000000n); expect(protocol.coinsPerUtxoByte).toBe(4310n); expect(protocol.costModels.PlutusV3["0"]).toBe(3);
    }
    expect(Data.toCBORHex(await provider.getDatum(DatumHash.fromHex(datumHash)))).toBe("01");
    expect(Data.toCBORHex(await Effect.runPromise(provider.effect.getDatum(DatumHash.fromHex(datumHash))))).toBe("01");
    expect(api.datum).toHaveBeenLastCalledWith({ path: { hash: datumHash } });
  });
  it("evaluates only actual transaction CBOR and rejects public synthetic inputs before any request", async () => {
    const { api, provider } = apiFixture(); const tx = transaction();
    for (const evaluations of [await provider.evaluateTx(tx), await Effect.runPromise(provider.effect.evaluateTx(tx))]) { expect(evaluations[0]?.ex_units.mem).toBe(9007199254740993n); expect(evaluations[0]?.redeemer_tag).toBe("spend"); }
    expect(api.evaluate).toHaveBeenLastCalledWith({ body: { cbor: Transaction.toCBORHex(tx) } });
    api.evaluate.mockClear(); await expect(provider.evaluateTx(tx, [decodeUTxO(row)])).rejects.toThrow(/Synthetic/); await expect(Effect.runPromise(provider.effect.evaluateTx(tx, [decodeUTxO(row)]))).rejects.toThrow(/Synthetic/); expect(api.evaluate).not.toHaveBeenCalled();
    await expect(provider.submitTx(tx)).rejects.toThrow(/validated marketplace submission/);
  });
  it("leaves unrelated hash datums on wallet funding inputs outside the evaluated witness set", async () => {
    const { api, provider } = apiFixture();
    api.utxos.mockResolvedValue([{ ...row, datumType: "hash" }]);
    const initial = transaction();
    const tx = new Transaction.Transaction({ ...initial,
      body: new TransactionBody.TransactionBody({ ...initial.body, inputs: [new TransactionInput.TransactionInput({ transactionId: TransactionHash.fromHex(row.txHash), index: BigInt(row.index) })] }),
      witnessSet: new TransactionWitnessSet.TransactionWitnessSet({ redeemers: Redeemers.makeRedeemerMap([new Redeemer.Redeemer({ tag: "mint", index: 0n, data: 0n, exUnits: new Redeemer.ExUnits({ mem: 1n, steps: 1n }) })]) }),
    });
    await provider.evaluateTx(tx);
    expect(api.datum).not.toHaveBeenCalled();
    expect(api.evaluate).toHaveBeenCalledWith({ body: { cbor: Transaction.toCBORHex(tx) } });
  });
  it("rejects missing/ambiguous units and retains provider errors in Effect", async () => {
    const { api, provider } = apiFixture(); api.utxos.mockResolvedValueOnce([]).mockResolvedValueOnce([row, row]);
    await expect(provider.getUtxoByUnit(unit)).rejects.toThrow(/missing or ambiguous/); await expect(Effect.runPromise(provider.effect.getUtxoByUnit(unit))).rejects.toThrow(/missing or ambiguous/);
    api.protocol.mockRejectedValueOnce(new Error("fixture outage")); expect(await Effect.runPromise(Effect.either(provider.effect.getProtocolParameters()))).toMatchObject({ _tag: "Left", left: { _tag: "ProviderError", message: "fixture outage" } });
  });
  it("honors confirmation polling success and exhausted deadlines", async () => {
    vi.useFakeTimers(); const { api, provider } = apiFixture(); const hash = TransactionHash.fromHex(row.txHash);
    api.transactionStatus.mockResolvedValueOnce({ confirmed: false }).mockResolvedValueOnce({ confirmed: true }); const confirmed = provider.awaitTx(hash, 1, 1000); await vi.advanceTimersByTimeAsync(500); expect(await confirmed).toBe(true); expect(api.transactionStatus).toHaveBeenCalledTimes(2);
    api.transactionStatus.mockClear(); expect(await Effect.runPromise(provider.effect.awaitTx(hash, 500, 0))).toBe(false); expect(api.transactionStatus).toHaveBeenCalledTimes(1);
  });
});


describe("inline provider datum uses bounded semantic decoding", () => {
  it.each(["5b000000000000000100", "9b000000000000000100", "bb00000000000000010001", "5f5b000000000000000100ff", "d8799b000000000000000100"])("retains original inline wire and optional verified hash for %s", raw => {
    const hash = bytesToHex(blake2b(hexToBytes(raw), { dkLen: 32 }));
    for (const expectedHash of [hash, undefined]) {
      const output = decodeUTxO({ ...row, datum: raw, datumHash: expectedHash });
      expect(output.datumOption?._tag).toBe("InlineDatum");
      expect(rawInlineDatum(output)).toEqual({ cbor: raw, ...(expectedHash ? { hash: expectedHash } : {}) });
    }
    expect(() => decodeUTxO({ ...row, datum: raw, datumHash: "00".repeat(32) })).toThrow(/hash does not match/);
  });
  it.each(["5bffffffffffffffff", "9b000000000000000200", "bb00000000000000020001180002", "a25b00000000000000010001410002", "d8795b0000000000000000"])("rejects invalid inline CBOR before provider use", raw => {
    expect(() => decodeUTxO({ ...row, datum: raw, datumHash: undefined })).toThrow();
  });
});
