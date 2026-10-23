import { Address, Assets, CBOR, Data, KeyHash, PlutusV2, Redeemer, Redeemers, ScriptHash, Transaction, TransactionBody, TransactionHash, TransactionInput, TransactionWitnessSet, TxOut } from "@evolution-sdk/evolution";
import { blake2b } from "@noble/hashes/blake2.js";
import { marketProfileById, type Listing, type MarketOrderManifest, type TxIntent } from "@aggro/types";
import type { PublicUTxO } from "@aggro/api";
import tokenRiot from "./tokenriot-mainnet.json";
import { addressFromPaymentStake, scriptAddressFromHash } from "../src/scripts";
import { bytesToHex, hexToBytes } from "../src/hex";
import { transactionBodyBytes } from "../src/cbor-slices";
import { deriveStagedRecoveryProof, type StagedRecoveryReview } from "../src/staged-recovery";

/** Synthetic projection fixture for controller state transitions. Actual pinned
 * program/private validation is covered in tokenriot-remaining integration. */
export function stagedC8UI() {
  const key = "11".repeat(28), address = addressFromPaymentStake(key, "77".repeat(28), "mainnet"), cashier = addressFromPaymentStake("33".repeat(28), null, "mainnet");
  const unit = "aa".repeat(28) + "41", incidental = "bb".repeat(28), source = { txHash: "cc".repeat(32), index: 3 }, configurationRef = { txHash: "dd".repeat(32), index: 2 };
  const wallet = { changeAddress: address, addresses: [address] };
  const profile = marketProfileById("tokenriot-market")!;
  const marketAddress = scriptAddressFromHash(ScriptHash.fromHex(profile.paymentHash), "mainnet");
  const value = { lovelace: "3000000", assets: [{ unit, quantity: "1" }, { unit: incidental, quantity: "7" }] };
  const manifest: MarketOrderManifest = { version: 1, orderId: `tokenriot-market:${source.txHash}#${source.index}`, network: "mainnet", profile: "tokenriot-market", source: { ref: source, address: marketAddress, datumHash: "ee".repeat(32), value }, makerAuthority: key, refundAddress: address, offered: value.assets, obligations: [{ payoutIndex: 0, address, exact: { lovelace: "100000000" } }] };
  const listing: Listing = { id: manifest.orderId, venue: "tokenriot", chain: "cardano", marketProfile: profile.id, marketAddress, marketOwnerKey: key, marketOrder: manifest, utxo: source, seller: address, asset: { unit, policyId: unit.slice(0, 56), assetName: unit.slice(56), quantity: "1" }, collectionPolicyId: unit.slice(0, 56), priceLovelace: "100000000", name: "Locked recovery NFT", image: "" };
  const output = new TxOut.TransactionOutput({ address: Address.fromBech32(address), assets: Assets.merge(Assets.fromHexStrings(unit.slice(0, 56), unit.slice(56), 1n, 3_000_000n), Assets.fromHexStrings(incidental, "", 7n, 0n)) });
  const input = new TransactionInput.TransactionInput({ transactionId: TransactionHash.fromHex(source.txHash), index: BigInt(source.index) });
  const tx = new Transaction.Transaction({ body: new TransactionBody.TransactionBody({ inputs: [input], outputs: [output, new TxOut.TransactionOutput({ address: Address.fromBech32(cashier), assets: Assets.fromLovelace(1_000_000n) })], fee: 500_000n, ttl: 10000n, requiredSigners: [KeyHash.fromHex(key)], referenceInputs: [new TransactionInput.TransactionInput({ transactionId: TransactionHash.fromHex(configurationRef.txHash), index: BigInt(configurationRef.index) })] }), witnessSet: new TransactionWitnessSet.TransactionWitnessSet({ plutusV2Scripts: [new PlutusV2.PlutusV2({ bytes: hexToBytes(tokenRiot.programs.market.cbor) })], redeemers: Redeemers.makeRedeemerMap([new Redeemer.Redeemer({ tag: "spend", index: 0n, data: new Data.Constr({ index: 8n, fields: [] }), exUnits: new Redeemer.ExUnits({ mem: 1000n, steps: 10000n }) })]) }), isValid: true, auxiliaryData: null });
  const prepared = { ...structuredClone(manifest), offered: [], sourceAllocations: [{ role: "maker" as const, address, value: structuredClone(value) }] };
  const intent: TxIntent = { kind: "unlist", venue: "tokenriot", chain: "cardano", aggroService: false, description: "Reviewed locked recovery", notes: [], build: { action: "unlist", listings: [{ ...listing, marketOrder: prepared, marketTerms: { payouts: [{ address: cashier, lovelace: "1000000", label: "Venue fee" }], sellerLovelace: "0", royaltyLovelace: "0", venueFeeLovelace: "1", depositLovelace: "3000000", escrowLovelace: "3000000", nftDepositLovelace: "0" } }] }, payouts: [{ address, lovelace: value.lovelace, assets: value.assets, label: "Returned to you", side: "info" }, { address: cashier, lovelace: "1", label: "Venue fee", side: "debit" }, { address, lovelace: "999999", label: "Additional output funding", side: "debit" }] };
  const cbor = Transaction.toCBORHex(tx), hash = bytesToHex(blake2b(transactionBodyBytes(cbor), { dkLen: 32 }));
  const recoveryReview: StagedRecoveryReview = { kind: "tokenriot-c8", configurationRef, cashier: { address: cashier, lovelace: "1000000" } };
  const proof = deriveStagedRecoveryProof({ cbor, hash, listing, wallet, network: "mainnet", recoveryReview });
  const nodeOutput: PublicUTxO = { ...proof.returnedUtxo, address, lovelace: proof.lovelace, assets: proof.assets };
  const ownedCbor = CBOR.toCBORHex([CBOR.fromCBORHex(TransactionInput.toCBORHex(new TransactionInput.TransactionInput({ transactionId: TransactionHash.fromHex(hash), index: 0n }))), CBOR.fromCBORHex(TxOut.toCBORHex(output))]);
  return { listing, intent, address, recovery: { cbor, hash, wallet }, recoveryReview, nodeOutput, ownedCbor };
}
