import { Address, Assets, CBOR, Data, DatumHash, InlineDatum, KeyHash, Mint, PlutusV1, PrivateKey, Redeemer, Redeemers, ScriptHash, Time, Transaction, TransactionBody, TransactionHash, TransactionInput, TransactionWitnessSet, TxOut, UTxO, VKey, mainnet } from "@evolution-sdk/evolution";
import type { ProtocolParameters } from "@evolution-sdk/evolution/sdk/provider/Provider";
import { blake2b } from "@noble/hashes/blake2.js";
import { describe, expect, it } from "vitest";
import deployment from "../test-fixtures/jab-legacy-deployment.json";
import protocolFixture from "../test-fixtures/mainnet-protocol-2026-10-14.json";
import { authenticateDatum, datumWitnessPreimages, serializeDatumTransaction, withDatumWitnesses } from "./datum-witness.ts";
import { transactionBodyBytes } from "./cbor-slices.ts";
import type { ChainClient } from "./evolution.ts";
import { bytesToHex, hexToBytes } from "./hex.ts";
import { JAB_LEGACY_HASH, JAB_LEGACY_TREASURY_ADDRESS } from "./jab-legacy.ts";
import { assertFinalJabLegacyOperation, jabLegacyOperationFor, jabLegacyServiceTotal, type JabLegacyOperation } from "./jab-legacy-browser-flow.ts";
import { planJabLegacySettlement } from "./jab-legacy-settlement.ts";
import { jabAddressData, jabAddressFromBech32 } from "./jab-market.ts";
import type { BuildWallet } from "./build-tx.ts";
import { addressFromPaymentStake, scriptAddressFromHash } from "./scripts.ts";
import { assembleSignedCbor, signedTxFromCbor } from "./witness.ts";

const key = PrivateKey.fromHex("11".repeat(32)), actorKey = KeyHash.toHex(KeyHash.fromPrivateKey(key)), authority = "79".repeat(28);
const actor = addressFromPaymentStake(actorKey, "22".repeat(28), "mainnet"), seller = addressFromPaymentStake("44".repeat(28), "55".repeat(28), "mainnet"), service = addressFromPaymentStake("77".repeat(28), null, "mainnet");
const unit = "33".repeat(28) + "44", ancillary = "66".repeat(28) + "dead";
const protocol = { ...protocolFixture, keyDeposit: 0n, poolDeposit: 0n, drepDeposit: 0n, govActionDeposit: 0n, maxTxExMem: BigInt(protocolFixture.maxTxExMem), maxTxExSteps: BigInt(protocolFixture.maxTxExSteps), coinsPerUtxoByte: BigInt(protocolFixture.coinsPerUtxoByte) } satisfies ProtocolParameters;
const c = (index: bigint, fields: Data.Data[]) => new Data.Constr({ index, fields });
const inputRef = (hash: string) => new TransactionInput.TransactionInput({ transactionId: TransactionHash.fromHex(hash), index: 0n });
function environment(action: "buy" | "unlist" = "buy", nonstandard = false) {
  const address = jabAddressData(jabAddressFromBech32(action === "buy" ? seller : actor));
  const datum = c(0n, [nonstandard ? c(0n, [c(0n, [hexToBytes(actorKey)]), c(0n, [c(1n, [1n, 2n, 3n])])]) : address, nonstandard ? -1n : 100_000_000n, c(0n, [hexToBytes(nonstandard ? "01" : unit.slice(0, 56)), nonstandard ? new Uint8Array() : hexToBytes(unit.slice(56))]), nonstandard ? c(0n, [c(0n, [-100n, address])]) : c(1n, [])]);
  const short = Data.toCBORHex(datum), raw = "d8668200" + short.slice(4), hash = bytesToHex(blake2b(hexToBytes(raw), { dkLen: 32 })), witness = authenticateDatum(raw, hash);
  let value = Assets.fromHexStrings(unit.slice(0, 56), unit.slice(56), 1n, 2_000_000n);
  if (nonstandard) value = Assets.merge(value, Assets.fromHexStrings(ancillary.slice(0, 56), ancillary.slice(56), 17n, 0n));
  const utxo = new UTxO.UTxO({ ...inputRef("cc".repeat(32)), address: Address.fromBech32(scriptAddressFromHash(ScriptHash.fromHex(JAB_LEGACY_HASH), "mainnet")), assets: value, datumOption: DatumHash.fromHex(hash) });
  const funding = new UTxO.UTxO({ ...inputRef("aa".repeat(32)), address: Address.fromBech32(actor), assets: Assets.fromLovelace(1_000_000_000n) }), collateral = new UTxO.UTxO({ ...inputRef("bb".repeat(32)), address: Address.fromBech32(actor), assets: Assets.fromLovelace(50_000_000n) });
  const settlement = planJabLegacySettlement({ utxo, witness, network: "mainnet", actorAddress: actor, action, protocol, ...(action === "buy" ? { authorizationKey: authority } : {}) });
  const outputs = [...settlement.outputs, ...(settlement.nftOutput ? [settlement.nftOutput] : []), ...(action === "buy" ? [{ address: service, assets: Assets.fromLovelace(5_000_000n), label: "Aggro service fee" }] : [])];
  const now = 1_792_540_800_000n, validity = { from: now, until: now + 300_000n };
  const operation: JabLegacyOperation = { utxo, script: new PlutusV1.PlutusV1({ bytes: hexToBytes(deployment.cbor) }), settlement, actorAddress: actor, action, outputs, serviceAddress: service, serviceLovelace: action === "buy" ? 5_000_000n : 0n, validity };
  const sdkOutputs = outputs.map(output => new TxOut.TransactionOutput({ address: Address.fromBech32(output.address), assets: output.assets }));
  const change = Assets.lovelaceOf(utxo.assets) + Assets.lovelaceOf(funding.assets) - sdkOutputs.reduce((sum, output) => sum + Assets.lovelaceOf(output.assets), 0n) - 200_000n;
  sdkOutputs.push(new TxOut.TransactionOutput({ address: Address.fromBech32(actor), assets: Assets.fromLovelace(change) }));
  const mint = settlement.receipt ? Mint.fromCBORHex(CBOR.toCBORHex(new Map([[hexToBytes(settlement.receipt.policy), new Map([[hexToBytes(settlement.receipt.unit.slice(56)), 1n]])]]))) : undefined;
  const body = new TransactionBody.TransactionBody({ inputs: [inputRef("aa".repeat(32)), inputRef("cc".repeat(32))], collateralInputs: [inputRef("bb".repeat(32))], outputs: sdkOutputs, fee: 200_000n, requiredSigners: [KeyHash.fromHex(actorKey)], validityIntervalStart: Time.unixTimeToSlot(validity.from, mainnet.slotConfig), ttl: Time.unixTimeToSlot(validity.until, mainnet.slotConfig), ...(mint ? { mint } : {}) });
  const redeemers = Redeemers.makeRedeemerMap([new Redeemer.Redeemer({ tag: "spend", index: 1n, data: settlement.plan.redeemer, exUnits: new Redeemer.ExUnits({ mem: 10_000_000n, steps: 10_000_000_000n }) })]);
  const initial = new Transaction.Transaction({ body, witnessSet: new TransactionWitnessSet.TransactionWitnessSet({ plutusV1Scripts: [operation.script], redeemers, ...(settlement.receipt ? { nativeScripts: [settlement.receipt.script] } : {}) }), isValid: true, auxiliaryData: null });
  const tx = withDatumWitnesses(initial, [witness], protocol);
  const rows = [utxo, funding, collateral], client = { getProtocolParameters: async () => protocol, datumByHash: async () => ({ cbor: raw }), getUtxosByOutRef: async (refs: TransactionInput.TransactionInput[]) => rows.filter(row => refs.some(ref => TransactionHash.toHex(ref.transactionId) === TransactionHash.toHex(row.transactionId) && ref.index === row.index)) } as unknown as ChainClient;
  const wallet: BuildWallet = { changeAddress: actor, addresses: [actor], operationServiceRequired: action === "buy", expectedServiceLovelace: operation.serviceLovelace };
  const changeBody = (patch: Partial<TransactionBody.TransactionBody>) => withDatumWitnesses(new Transaction.Transaction({ ...tx, body: new TransactionBody.TransactionBody({ ...tx.body, ...patch }) }), [witness], protocol);
  return { tx, operation, wallet, client, rows, raw, witness, changeBody, settlement };
}

describe("JOB legacy complete runtime settlement boundaries", () => {
  it.each([false, true])("returns the complete actual owner Value; nonstandard datum=%s", async nonstandard => {
    const f = environment("unlist", nonstandard);
    await expect(assertFinalJabLegacyOperation(f.client, f.tx, f.wallet, f.operation)).resolves.toBeUndefined();
    const output = f.tx.body.outputs[0]!;
    expect(Address.toBech32(output.address)).toBe(actor); expect(Assets.getByUnit(output.assets, unit)).toBe(1n);
    expect(Assets.getByUnit(output.assets, ancillary)).toBe(nonstandard ? 17n : 0n);
    expect(f.tx.body.mint).toBeUndefined(); expect(jabLegacyServiceTotal(f.tx, f.operation)).toBe(0n);
  });
  it("combines escrow/proceeds and binds the native receipt to the delivered source NFT", async () => {
    const f = environment();
    await expect(assertFinalJabLegacyOperation(f.client, f.tx, f.wallet, f.operation)).resolves.toBeUndefined();
    expect(f.settlement.seller).toBe(98_000_000n); expect(f.settlement.deposit).toBe(2_000_000n);
    expect(f.tx.body.outputs.filter(output => Address.toBech32(output.address) === seller)).toHaveLength(1);
    expect(Assets.lovelaceOf(f.tx.body.outputs[0]!.assets)).toBe(100_000_000n);
    expect(f.tx.body.outputs.filter(output => Address.toBech32(output.address) === JAB_LEGACY_TREASURY_ADDRESS)).toHaveLength(1);
    expect(f.tx.body.outputs.some(output => output.datumOption)).toBe(false);
    expect(jabLegacyServiceTotal(f.tx, f.operation)).toBe(5_000_000n);
    expect(jabLegacyOperationFor(f.wallet)).toBeUndefined(); // Public objects cannot create builder authority.
  });
  it.each(["seller shortfall", "duplicate seller", "changed full seller stake", "lost NFT", "wrong buyer", "receipt separated", "missing mint", "additional signer", "hash service datum", "inline service datum", "service underpayment", "unrelated transfer", "source collateral", "wrong branch", "lost recovery bundle"])("rejects final mutation: %s", async mutation => {
    const f = environment(mutation === "lost recovery bundle" ? "unlist" : "buy", mutation === "lost recovery bundle"), outputs = [...f.tx.body.outputs];
    let patch: Partial<TransactionBody.TransactionBody> = {};
    const deliveryIndex = f.settlement.outputs.length, serviceIndex = outputs.findIndex(output => Address.toBech32(output.address) === service);
    if (mutation === "seller shortfall") outputs[0] = new TxOut.TransactionOutput({ ...outputs[0]!, assets: Assets.merge(outputs[0]!.assets, Assets.fromLovelace(-1n)) });
    if (mutation === "duplicate seller") outputs.push(new TxOut.TransactionOutput({ address: Address.fromBech32(seller), assets: Assets.fromLovelace(1_000_000n) }));
    if (mutation === "changed full seller stake") outputs[0] = new TxOut.TransactionOutput({ ...outputs[0]!, address: Address.fromBech32(addressFromPaymentStake("44".repeat(28), "66".repeat(28), "mainnet")) });
    if (mutation === "lost NFT") outputs[deliveryIndex] = new TxOut.TransactionOutput({ ...outputs[deliveryIndex]!, assets: Assets.filter(outputs[deliveryIndex]!.assets, selected => selected.replace(".", "") !== unit) });
    if (mutation === "wrong buyer" || mutation === "unrelated transfer") { const index = mutation === "wrong buyer" ? deliveryIndex : outputs.length - 1; outputs[index] = new TxOut.TransactionOutput({ ...outputs[index]!, address: Address.fromBech32(seller) }); }
    if (mutation === "receipt separated") { const receipt = f.settlement.receipt!; outputs[deliveryIndex] = new TxOut.TransactionOutput({ ...outputs[deliveryIndex]!, assets: Assets.filter(outputs[deliveryIndex]!.assets, selected => selected.replace(".", "") !== receipt.unit) }); outputs.push(new TxOut.TransactionOutput({ address: Address.fromBech32(actor), assets: Assets.fromHexStrings(receipt.policy, receipt.unit.slice(56), 1n, 2_000_000n) })); }
    if (mutation === "missing mint") patch = { ...patch, mint: undefined };
    if (mutation === "additional signer") patch = { ...patch, requiredSigners: [KeyHash.fromHex(actorKey), KeyHash.fromHex(authority)] };
    if (mutation === "hash service datum") outputs[serviceIndex] = new TxOut.TransactionOutput({ ...outputs[serviceIndex]!, datumOption: DatumHash.fromHex("11".repeat(32)) });
    if (mutation === "inline service datum") outputs[serviceIndex] = new TxOut.TransactionOutput({ ...outputs[serviceIndex]!, datumOption: new InlineDatum.InlineDatum({ data: c(2n, []) }) });
    if (mutation === "service underpayment") outputs[serviceIndex] = new TxOut.TransactionOutput({ ...outputs[serviceIndex]!, assets: Assets.fromLovelace(4_999_999n) });
    if (mutation === "source collateral") patch = { ...patch, collateralInputs: [inputRef("cc".repeat(32))] };
    if (mutation === "lost recovery bundle") outputs[0] = new TxOut.TransactionOutput({ ...outputs[0]!, assets: Assets.merge(outputs[0]!.assets, Assets.fromHexStrings(ancillary.slice(0, 56), ancillary.slice(56), -1n, 0n)) });
    patch = { ...patch, outputs };
    let tx = f.changeBody(patch);
    if (mutation === "wrong branch") tx = withDatumWitnesses(new Transaction.Transaction({ ...tx, witnessSet: new TransactionWitnessSet.TransactionWitnessSet({ ...tx.witnessSet, redeemers: Redeemers.makeRedeemerMap([new Redeemer.Redeemer({ tag: "spend", index: 1n, data: c(1n, []), exUnits: new Redeemer.ExUnits({ mem: 10_000_000n, steps: 10_000_000_000n }) })]) }) }), [f.witness], protocol);
    await expect(assertFinalJabLegacyOperation(f.client, tx, f.wallet, f.operation)).rejects.toThrow();
  });
  it("rejects a changed live source, datum preimage or additional script funding", async () => {
    const f = environment();
    f.rows[0] = new UTxO.UTxO({ ...f.rows[0]!, assets: Assets.merge(f.rows[0]!.assets, Assets.fromLovelace(1n)) });
    await expect(assertFinalJabLegacyOperation(f.client, f.tx, f.wallet, f.operation)).rejects.toThrow(/unchanged source/);
    const g = environment();
    g.client.datumByHash = async () => ({ cbor: Data.toCBORHex(g.witness.data) });
    await expect(assertFinalJabLegacyOperation(g.client, g.tx, g.wallet, g.operation)).rejects.toThrow(/hash/);
    const h = environment();
    h.rows[1] = new UTxO.UTxO({ ...h.rows[1]!, address: h.operation.utxo.address });
    await expect(assertFinalJabLegacyOperation(h.client, h.tx, h.wallet, h.operation)).rejects.toThrow(/ordinary connected-wallet/);
  });
  it("preserves the general-constructor preimage and exact body through repeated synthetic wallet merges", () => {
    const f = environment("unlist", true), raw = serializeDatumTransaction(f.tx), bodyHash = TransactionBody.toHashFromBytes(transactionBodyBytes(raw));
    const extra = TransactionWitnessSet.toCBORHex(TransactionWitnessSet.fromVKeyWitnesses([new TransactionWitnessSet.VKeyWitness({ vkey: VKey.fromPrivateKey(key), signature: PrivateKey.sign(key, TransactionHash.toBytes(bodyHash)) })]));
    const signed = assembleSignedCbor(raw, extra), repeated = assembleSignedCbor(signed.cbor, extra);
    expect(transactionBodyBytes(signed.cbor)).toEqual(transactionBodyBytes(raw)); expect(repeated.cbor).toBe(signed.cbor);
    expect(datumWitnessPreimages(signed.cbor)).toEqual([f.raw]); expect(signedTxFromCbor(signed.cbor).hash).toBe(signed.hash);
  });
});
