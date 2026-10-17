import { Address, Assets, CBOR, TransactionHash, TransactionInput, TxOut } from "@evolution-sdk/evolution";
import { describe, expect, it } from "vitest";
import { discoverHolderHints } from "./holder-discovery.ts";
import { addressFromPaymentStake } from "./scripts.ts";
const policy = "aa".repeat(28), address = addressFromPaymentStake("11".repeat(28), null, "mainnet");
function encoded(index: number, quantity = 1n) { return CBOR.toCBORHex([CBOR.fromCBORHex(TransactionInput.toCBORHex(new TransactionInput.TransactionInput({ transactionId: TransactionHash.fromHex("bb".repeat(32)), index: BigInt(index) }))), CBOR.fromCBORHex(TxOut.toCBORHex(new TxOut.TransactionOutput({ address: Address.fromBech32(address), assets: Assets.fromHexStrings(policy, "01", quantity, 3_000_000n) })))]); }
describe("bounded CIP-30 discovery", () => {
  it("decodes ordinary quantity-one NFT hints, deduplicates and caps each policy", () => { expect(discoverHolderHints([encoded(0), encoded(0), encoded(1), encoded(2), encoded(3, 2n)], [policy])).toEqual([{ outRef: { txHash: "bb".repeat(32), index: 0 }, unit: policy + "01", address }, { outRef: { txHash: "bb".repeat(32), index: 1 }, unit: policy + "01", address }]); });
  it("rejects oversized or malformed untrusted wallet data before decoding", () => { expect(() => discoverHolderHints(["ff".repeat(32769)], [policy])).toThrow(/Malformed/); expect(() => discoverHolderHints(Array(5001).fill("00"), [policy])).toThrow(/limits/); expect(() => discoverHolderHints(["zz"], [policy])).toThrow(/Malformed/); expect(() => discoverHolderHints(["80"], [policy])).toThrow(/pair/); });
});
