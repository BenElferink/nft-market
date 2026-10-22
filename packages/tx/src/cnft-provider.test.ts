import { Address, Assets, Data, DatumHash, Effect, PlutusV1, Redeemer, Redeemers, Transaction, TransactionBody, TransactionWitnessSet, TxOut } from "@evolution-sdk/evolution";
import { blake2b } from "@noble/hashes/blake2.js";
import { describe, expect, it, vi } from "vitest";
import { authenticateDatum, datumWitnessPreimages, decodeDatumTransaction, serializeDatumTransaction, withDatumWitnesses } from "./datum-witness.ts";
import { bytesToHex, hexToBytes } from "./hex.ts";
import { makePublicProvider, type PublicAPI } from "./public-provider.ts";
import { addressFromPaymentStake } from "./scripts.ts";

const address = Address.fromBech32(addressFromPaymentStake("11".repeat(28), null, "mainnet"));
const preimage = "d8799b000000000000000100";
const datum = authenticateDatum(preimage, bytesToHex(blake2b(hexToBytes(preimage), { dkLen: 32 })));
function fixture(bound = true) {
  const api = { utxos: vi.fn(async () => []), datum: vi.fn(), protocol: vi.fn(async () => ({ minFeeA: 44, minFeeB: 155381, maxTxSize: 16384, maxValSize: 5000, keyDeposit: "2000000", poolDeposit: "500000000", drepDeposit: "500000000", govActionDeposit: "100000000000", priceMem: 0.0577, priceStep: 0.0000721, maxTxExMem: "14000000", maxTxExSteps: "10000000000", coinsPerUtxoByte: "4310", collateralPercentage: 150, maxCollateralInputs: 3, minFeeRefScriptCostPerByte: 15, costModels: { PlutusV1: { "0": 1 }, PlutusV2: { "0": 2 }, PlutusV3: { "0": 3 } } })), evaluate: vi.fn(async (_: {body:{cbor:string}}) => [{tag:"spend",index:0,memory:"1",cpu:"1"}]) };
  const tx = new Transaction.Transaction({ body: new TransactionBody.TransactionBody({ inputs: [], outputs: [new TxOut.TransactionOutput({address,assets:Assets.fromLovelace(2_000_000n),datumOption: bound ? DatumHash.fromHex(datum.hash) : undefined})], fee: 10n, ttl: 100n }), witnessSet: new TransactionWitnessSet.TransactionWitnessSet({plutusV1Scripts:[new PlutusV1.PlutusV1({bytes:hexToBytes("4100")})],redeemers:Redeemers.makeRedeemerMap([new Redeemer.Redeemer({tag:"spend",index:0n,data:0n,exUnits:new Redeemer.ExUnits({mem:1n,steps:1n})})])}), isValid:true,auxiliaryData:null });
  return {api,tx,provider:makePublicProvider(api as unknown as PublicAPI,[datum])};
}
describe("authenticated hash-output datum transport", () => {
  it("adds only output-bound original preimages in Promise and Effect draft evaluation", async () => {
    const {api,tx,provider} = fixture();
    await provider.evaluateTx(tx); await Effect.runPromise(provider.effect.evaluateTx(tx));
    expect(datumWitnessPreimages(api.evaluate.mock.calls[0]![0].body.cbor)).toEqual([preimage]);
    expect(api.datum).not.toHaveBeenCalled();
    expect(tx.witnessSet.plutusData).toBeUndefined();
  });
  it("retains original output preimages during final evaluation with the ordinary provider", async () => {
    const {api,tx,provider} = fixture();
    const final = withDatumWitnesses(tx,[datum],await provider.getProtocolParameters());
    await makePublicProvider(api as unknown as PublicAPI).evaluateTx(decodeDatumTransaction(serializeDatumTransaction(final)));
    expect(datumWitnessPreimages(api.evaluate.mock.calls[0]![0].body.cbor)).toEqual([preimage]);
  });
  it("rejects unbound supplied or embedded datums and bounded transports", async () => {
    const {api,tx,provider} = fixture(false);
    await expect(provider.evaluateTx(tx)).rejects.toThrow(/matching transaction hash output/);
    const embedded = withDatumWitnesses(tx,[datum],await provider.getProtocolParameters());
    await expect(makePublicProvider(api as unknown as PublicAPI).evaluateTx(embedded)).rejects.toThrow(/not bound/);
    expect(() => makePublicProvider(api as unknown as PublicAPI, Array.from({length:33},()=>datum))).toThrow(/bounded/);
    expect(api.evaluate).not.toHaveBeenCalled();
  });
});
