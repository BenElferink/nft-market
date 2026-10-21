import { Address, Assets, Data, InlineDatum, KeyHash, Redeemer, Redeemers, Transaction, TransactionBody, TransactionHash, TransactionInput, TransactionWitnessSet, TxOut, UTxO } from "@evolution-sdk/evolution";
import type { ProtocolParameters } from "@evolution-sdk/evolution/sdk/provider/Provider";
import { describe, expect, it } from "vitest";
import fixtureProtocol from "../test-fixtures/mainnet-protocol-2026-10-14.json";
import { assertFinalTransactionLimits } from "./build-tx.ts";
import { assertEvaluationBudgets } from "./datum-witness.ts";
import { addressFromPaymentStake } from "./scripts.ts";

const protocol = { ...fixtureProtocol, keyDeposit: 0n, poolDeposit: 0n, drepDeposit: 0n, govActionDeposit: 0n, maxTxExMem: BigInt(fixtureProtocol.maxTxExMem), maxTxExSteps: BigInt(fixtureProtocol.maxTxExSteps), coinsPerUtxoByte: BigInt(fixtureProtocol.coinsPerUtxoByte) } satisfies ProtocolParameters;
const key = "11".repeat(28), collateralKey = "22".repeat(28), address = addressFromPaymentStake(key, undefined, "mainnet"), collateralAddress = addressFromPaymentStake(collateralKey, undefined, "mainnet");
function fixture() {
  const funding = new UTxO.UTxO({ transactionId: TransactionHash.fromHex("aa".repeat(32)), index: 0n, address: Address.fromBech32(address), assets: Assets.fromLovelace(10_000_000n) });
  const collateral = new UTxO.UTxO({ transactionId: TransactionHash.fromHex("bb".repeat(32)), index: 0n, address: Address.fromBech32(collateralAddress), assets: Assets.fromLovelace(5_000_000n) });
  const tx = new Transaction.Transaction({ body: new TransactionBody.TransactionBody({ inputs: [new TransactionInput.TransactionInput({ transactionId: funding.transactionId, index: 0n })], outputs: [new TxOut.TransactionOutput({ address: Address.fromBech32(address), assets: Assets.fromLovelace(9_500_000n) })], fee: 500_000n, ttl: 300n, requiredSigners: [KeyHash.fromHex(key)], collateralInputs: [new TransactionInput.TransactionInput({ transactionId: collateral.transactionId, index: 0n })], totalCollateral: 1_000_000n, collateralReturn: new TxOut.TransactionOutput({ address: Address.fromBech32(address), assets: Assets.fromLovelace(4_000_000n) }) }), witnessSet: new TransactionWitnessSet.TransactionWitnessSet({ redeemers: Redeemers.makeRedeemerMap([new Redeemer.Redeemer({ tag: "spend", index: 0n, data: new Data.Constr({ index: 0n, fields: [] }), exUnits: new Redeemer.ExUnits({ mem: 1000n, steps: 10_000n }) })]) }), isValid: true, auxiliaryData: null });
  const wallet = { changeAddress: address, addresses: [address, collateralAddress] };
  return { funding, collateral, tx, wallet, check: (changed = tx, limits = protocol) => assertFinalTransactionLimits(changed, limits, [funding, collateral], wallet) };
}
const body = (tx: Transaction.Transaction, changes: Partial<TransactionBody.TransactionBody>) => new Transaction.Transaction({ ...tx, body: new TransactionBody.TransactionBody({ ...tx.body, ...changes }) });

describe("final transaction limits before wallet review", () => {
  it("reserves funding, operation and collateral signatures in the measured signed size", () => {
    const f = fixture(); expect(() => f.check()).not.toThrow();
    const unsignedBytes = Transaction.toCBORHex(f.tx).length / 2;
    expect(() => f.check(f.tx, { ...protocol, maxTxSize: unsignedBytes + 100 })).toThrow(/reserved signatures.*size/);
    expect(() => f.check(f.tx, { ...protocol, maxTxSize: unsignedBytes + 210 })).not.toThrow();
  });
  it.each(["maxTxExMem", "maxTxExSteps", "minFeeA", "maxTxSize", "collateralPercentage", "maxCollateralInputs"] as const)("fails closed for unavailable %s", field => {
    const f = fixture(); expect(() => f.check(f.tx, { ...protocol, [field]: typeof protocol[field] === "bigint" ? 0n : 0 })).toThrow(/unavailable/);
  });
  it("rejects aggregate execution excess and a zero declared budget", () => {
    const f = fixture(); expect(() => f.check(f.tx, { ...protocol, maxTxExMem: 999n })).toThrow(/execution budget/);
    const original = f.tx.witnessSet.redeemers!.toArray()[0]!;
    const tx = new Transaction.Transaction({ ...f.tx, witnessSet: new TransactionWitnessSet.TransactionWitnessSet({ ...f.tx.witnessSet, redeemers: Redeemers.makeRedeemerMap([new Redeemer.Redeemer({ ...original, exUnits: new Redeemer.ExUnits({ mem: 0n, steps: 10_000n }) })]) }) });
    expect(() => f.check(tx)).toThrow(/execution budget/);
  });
  it("rejects missing, duplicate, wrong-index and underestimated final evaluation results", () => {
    const f = fixture(), evaluated = { redeemer_tag: "spend" as const, redeemer_index: 0, ex_units: new Redeemer.ExUnits({ mem: 1000n, steps: 10_000n }) };
    expect(() => assertEvaluationBudgets(f.tx, [evaluated])).not.toThrow();
    for (const result of [[], [evaluated, evaluated], [{ ...evaluated, redeemer_index: 1 }], [{ ...evaluated, ex_units: new Redeemer.ExUnits({ mem: 1001n, steps: 10_000n }) }]]) expect(() => assertEvaluationBudgets(f.tx, result)).toThrow();
  });
  it("checks the signed network fee and actual collateral rather than the draft", () => {
    const f = fixture();
    expect(() => f.check(f.tx, { ...protocol, minFeeA: 10_000 })).toThrow(/network fee/);
    expect(() => f.check(body(f.tx, { collateralInputs: undefined }))).toThrow(/collateral inputs/);
    expect(() => f.check(body(f.tx, { totalCollateral: 749_999n }))).toThrow(/collateral.*actual fee/);
    expect(() => f.check(body(f.tx, { collateralReturn: undefined }))).toThrow(/collateral return/);
    const returned = f.tx.body.collateralReturn!;
    expect(() => f.check(body(f.tx, { collateralReturn: new TxOut.TransactionOutput({ ...returned, datumOption: new InlineDatum.InlineDatum({ data: 0n }) }) }))).toThrow(/collateral return changed/);
    expect(() => f.check(body(f.tx, { collateralReturn: new TxOut.TransactionOutput({ ...returned, assets: Assets.fromLovelace(3_999_999n) }) }))).toThrow(/collateral return changed/);
    expect(() => assertFinalTransactionLimits(f.tx, protocol, [f.funding, f.collateral], { changeAddress: address })).toThrow(/not controlled/);
  });
});
