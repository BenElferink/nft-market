import { Address, Assets, CBOR, Data, ScriptHash, TransactionHash, TransactionInput, TxOut } from "@evolution-sdk/evolution";
import { blake2b } from "@noble/hashes/blake2.js";
import { describe, expect, it } from "vitest";
import { addressFromPaymentStake, scriptAddressFromHash } from "./scripts.ts";
import { JPG_V2_HASH, plutusAddress } from "./jpg-market.ts";
import { bytesToHex, hexToBytes } from "./hex.ts";
import { parseJpgValueOffer } from "./jpg-value-offer.ts";
import { marketOrderFundingStatus, marketOrderWalletValue } from "./market-order-wallet.ts";
import { valueOfferIntent } from "./value-offer-intent.ts";
import type { Offer } from "@aggro/types";
const policy = "aa".repeat(28), unit = policy, maker = addressFromPaymentStake("22".repeat(28), null, "mainnet"), actor = addressFromPaymentStake("77".repeat(28), null, "mainnet"), other = addressFromPaymentStake("99".repeat(28), null, "mainnet");
const c = (...fields: Data.Data[]) => new Data.Constr({ index: 0n, fields });
function encoded(index: number, quantity: bigint, address = actor) { return CBOR.toCBORHex([CBOR.fromCBORHex(TransactionInput.toCBORHex(new TransactionInput.TransactionInput({ transactionId: TransactionHash.fromHex("88".repeat(32)), index: BigInt(index) }))), CBOR.fromCBORHex(TxOut.toCBORHex(new TxOut.TransactionOutput({ address: Address.fromBech32(address), assets: Assets.fromHexStrings(policy, "", quantity, 3000000n) })))]); }
function offer(): Offer {
    const raw = Data.toCBORHex(c(hexToBytes("22".repeat(28)), [c(plutusAddress(maker), new Map<Data.Data, Data.Data>([[hexToBytes(policy), c(3n, new Map([[new Uint8Array(), 7n]]))], [new Uint8Array(), c(0n, new Map([[new Uint8Array(), 9000000n]]))]]))]));
    const order = parseJpgValueOffer({ sourceAddress: scriptAddressFromHash(ScriptHash.fromHex(JPG_V2_HASH), "mainnet"), sourceRef: { txHash: "88".repeat(32), index: 1 }, datumType: "hash", datumCbor: raw, datumHash: bytesToHex(blake2b(hexToBytes(raw), { dkLen: 32 })), inputAssets: [], inputLovelace: 100000000n, network: "mainnet" });
    return { id: "source", utxo: order.manifest.source.ref, venue: "jpg-v2", chain: "cardano", kind: "asset", policyId: policy, assetName: "", amountLovelace: order.price.toString(), offeror: maker, marketProfile: "jpg-v2-swap", marketAddress: order.manifest.source.address, marketOrder: order.manifest };
}
describe("complete market-order wallet funding", () => {
    it("retains uint64 quantities across ordinary connected HD inputs without NFT inference", () => {
        expect(marketOrderWalletValue([encoded(0, 0xffffffffffffffffn), encoded(1, 8n, other)], { changeAddress: actor, addresses: [other] })).toEqual({ lovelace: "6000000", assets: [{ unit, quantity: "18446744073709551623" }] });
        expect(marketOrderWalletValue([encoded(0, 9n, other)], { changeAddress: actor, addresses: [] }).assets).toEqual([]);
        expect(() => marketOrderWalletValue([encoded(0, 9n), encoded(0, 9n)], { changeAddress: actor, addresses: [] })).toThrow(/Duplicate/);
    });
    it("adds exact and wildcard requirements before enabling funding", () => {
        const order = offer().marketOrder!, choices = [{ payoutIndex: 0, policyId: policy, assets: [{ unit, quantity: "3" }] }];
        expect(marketOrderFundingStatus(order, choices, { lovelace: "3000000", assets: [{ unit, quantity: "9" }] }).ready).toBe(false);
        expect(marketOrderFundingStatus(order, choices, { lovelace: "3000000", assets: [{ unit, quantity: "10" }] }).ready).toBe(true);
        expect(marketOrderFundingStatus(order, [], { lovelace: "3000000", assets: [{ unit, quantity: "10" }] }).ready).toBe(false);
    });
    it("cancels complete source ADA and drafts all target quantities service free", () => {
        const o = offer(), selected = [{ payoutIndex: 0, policyId: policy, assets: [{ unit, quantity: "3" }] }], accept = valueOfferIntent(o, "accept-offer", actor, selected), cancel = valueOfferIntent(o, "cancel-offer", maker);
        expect(o.amountLovelace).toBe("100000000");
        expect(accept.payouts.find(p => p.label === "Seller")?.lovelace).toBe("91000000");
        expect(accept.aggroService).toBe(false);
        expect(accept.payouts.find(p => p.assets)?.assets).toEqual([{ unit, quantity: "10" }]);
        expect(cancel.payouts[0]!.lovelace).toBe("100000000");
        expect(cancel.aggroService).toBe(false);
        expect(() => valueOfferIntent(o, "cancel-offer", maker, selected)).toThrow(/Cancellation/);
    });
});
