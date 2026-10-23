import { CBOR, Data, Address, Assets, TransactionInput, TransactionHash, TxOut } from "@evolution-sdk/evolution";
import { blake2b } from "@noble/hashes/blake2.js";
import type { Listing, Offer } from "@aggro/types";
import evidence from "./tokenriot-mainnet.json";
import { bytesToHex, hexToBytes } from "../src/hex.ts";
import { parseTokenRiotValueOrder } from "../src/tokenriot-complete-value.ts";
import { addressFromPaymentStake } from "../src/scripts.ts";
import { tokenRiotPayToData } from "../src/tokenriot-market.ts";

export const actorKey = "11".repeat(28), makerKey = "22".repeat(28);
export const actor = addressFromPaymentStake(actorKey, null, "mainnet"), maker = addressFromPaymentStake(makerKey, null, "mainnet"), alternate = addressFromPaymentStake("99".repeat(28), null, "mainnet");
export const paymentPolicy = "ef".repeat(28);
export const unit = "ab".repeat(28), second = "cd".repeat(28) + "41";
const c = (index: number, fields: Data.Data[]) => new Data.Constr({ index: BigInt(index), fields });
export function completePair(wildcard = false, zeroPrice = false): { listing: Listing; offer: Offer } {
  const original = evidence.witnesses[1]!.input, decoded = Data.fromCBORHex(original.datumCbor);
  if (!(decoded instanceof Data.Constr)) throw new Error("original datum missing");
  const datum = Data.toCBORHex(c(0, decoded.fields.map((v,i)=>i===0 ? tokenRiotPayToData({ payment: actorKey, stake: "" }) : i===1 && zeroPrice ? c(0,[new Uint8Array(),new Uint8Array(),0n,0n]) : i===1 && wildcard ? c(0,[hexToBytes(paymentPolicy), new Uint8Array(),100n,1n]) : v)));
  const source = { txHash: original.txHash, index: original.index, address: original.address, lovelace: "4000000", assets: [{ unit, quantity: "17" }, { unit: second, quantity: "18446744073709551615" }], datumType: "inline" as const, datumCbor: datum, datumHash: bytesToHex(blake2b(hexToBytes(datum), { dkLen: 32 })) };
  const a = parseTokenRiotValueOrder(source);
  const listing: Listing = { id: "tr-complete-source", venue: "tokenriot", chain: "cardano", utxo: { txHash: source.txHash, index: source.index }, marketProfile: "tokenriot-market", marketAddress: source.address, marketOwnerKey: actorKey, marketOrder: a.manifest, seller: actor, priceLovelace: wildcard || zeroPrice ? "0" : "3868000", ...(zeroPrice?{recoveryOnly:true}:{}), ...(wildcard ? {nativePrice:{policyId:paymentPolicy,assetName:"",quantity:"100",anyToken:true}}:{}), asset: { unit, policyId: unit, assetName: "", quantity: "17" }, collectionPolicyId: unit, name: "Complete source", image: "" };
  const raw = Data.toCBORHex(c(2, [tokenRiotPayToData({ payment: makerKey, stake: "" }), c(0, [hexToBytes(source.txHash), BigInt(source.index)]), c(0, [1n]), c(0, [new Uint8Array(), new Uint8Array(), 0n, 0n])]));
  const offered = { ...source, txHash: "88".repeat(32), index: 0, lovelace: "6000000", assets: [{ unit: second, quantity: "5" }], datumCbor: raw, datumHash: bytesToHex(blake2b(hexToBytes(raw), { dkLen: 32 })) };
  const b = parseTokenRiotValueOrder(offered, source);
  const offer: Offer = { id: "tr-complete-offer", venue: "tokenriot", chain: "cardano", utxo: { txHash: offered.txHash, index: offered.index }, marketProfile: "tokenriot-market", marketAddress: source.address, marketOrder: b.manifest, kind: "asset", policyId: unit, assetName: "", amountLovelace: offered.lovelace, amountAssets: offered.assets, offeror: maker, targetListing: listing.utxo };
  return { listing, offer };
}
export function walletRow(address = actor, payments = false) {
  const assets = payments ? Assets.merge(Assets.fromHexStrings(paymentPolicy,"",60n,30000000n),Assets.fromHexStrings(paymentPolicy,"01",100n,0n)) : Assets.fromLovelace(30000000n);
  return CBOR.toCBORHex([CBOR.fromCBORHex(TransactionInput.toCBORHex(new TransactionInput.TransactionInput({ transactionId: TransactionHash.fromHex("99".repeat(32)), index: 0n }))), CBOR.fromCBORHex(TxOut.toCBORHex(new TxOut.TransactionOutput({ address: Address.fromBech32(address), assets })))]);
}

export function nativeWalletRow(units: readonly string[], address: string) {
 let assets=Assets.fromLovelace(30000000n);
 for(const unit of units) assets=Assets.merge(assets,Assets.fromHexStrings(unit.slice(0,56),unit.slice(56),100n,0n));
 return CBOR.toCBORHex([CBOR.fromCBORHex(TransactionInput.toCBORHex(new TransactionInput.TransactionInput({transactionId:TransactionHash.fromHex("99".repeat(32)),index:0n}))),CBOR.fromCBORHex(TxOut.toCBORHex(new TxOut.TransactionOutput({address:Address.fromBech32(address),assets})))]);
}
