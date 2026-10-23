import { Address, Assets, CBOR, Data, ScriptHash, TransactionHash, TransactionInput, TxOut } from "@evolution-sdk/evolution";
import { blake2b } from "@noble/hashes/blake2.js";
import type { Listing, Offer } from "@aggro/types";
import { addressFromPaymentStake, scriptAddressFromHash } from "../src/scripts.ts";
import { JPG_V2_HASH, plutusAddress } from "../src/jpg-market.ts";
import { parseJpgValueOffer } from "../src/jpg-value-offer.ts";
import { bytesToHex, hexToBytes } from "../src/hex.ts";
export const makerKey = "22".repeat(28), maker = addressFromPaymentStake(makerKey, null, "mainnet"), actor = addressFromPaymentStake("77".repeat(28), null, "mainnet"), alternate = addressFromPaymentStake("99".repeat(28), null, "mainnet"), policy = "aa".repeat(28), unit = policy;
const c = (...fields: Data.Data[]) => new Data.Constr({ index: 0n, fields });
export function offer(): Offer {
    const raw = Data.toCBORHex(c(hexToBytes(makerKey), [c(plutusAddress(maker), new Map<Data.Data, Data.Data>([[hexToBytes(policy), c(3n, new Map([[new Uint8Array(), 7n]]))], [new Uint8Array(), c(0n, new Map([[new Uint8Array(), 9000000n]]))]]))]));
    const order = parseJpgValueOffer({ sourceAddress: scriptAddressFromHash(ScriptHash.fromHex(JPG_V2_HASH), "mainnet"), sourceRef: { txHash: "88".repeat(32), index: 1 }, datumType: "hash", datumCbor: raw, datumHash: bytesToHex(blake2b(hexToBytes(raw), { dkLen: 32 })), inputAssets: [], inputLovelace: 100000000n, network: "mainnet" });
    return { id: "offer", utxo: order.manifest.source.ref, venue: "jpg-v2", chain: "cardano", kind: "asset", policyId: policy, assetName: "", amountLovelace: order.price.toString(), offeror: maker, marketProfile: "jpg-v2-swap", marketAddress: order.manifest.source.address, marketOrder: order.manifest };
}
export function walletRow(quantity: bigint, address = actor) { return CBOR.toCBORHex([CBOR.fromCBORHex(TransactionInput.toCBORHex(new TransactionInput.TransactionInput({ transactionId: TransactionHash.fromHex("99".repeat(32)), index: 0n }))), CBOR.fromCBORHex(TxOut.toCBORHex(new TxOut.TransactionOutput({ address: Address.fromBech32(address), assets: Assets.fromHexStrings(policy, "", quantity, 3000000n) })))]); }
export function valueListing(): Listing {
    const o = offer(), nft = "33".repeat(28) + "44", manifest = structuredClone(o.marketOrder!);
    manifest.source.value.assets = [{ unit: nft, quantity: "1" }];
    manifest.offered = [{ unit: nft, quantity: "1" }];
    return { id: "jpg-v2:" + manifest.source.ref.txHash + "#" + manifest.source.ref.index, venue: "jpg-v2", chain: "cardano", marketProfile: "jpg-v2-swap", marketAddress: manifest.source.address, marketOrder: manifest, marketOwnerKey: makerKey, seller: maker, utxo: manifest.source.ref, asset: { policyId: nft.slice(0, 56), assetName: nft.slice(56), unit: nft, quantity: "1" }, collectionPolicyId: nft.slice(0, 56), name: "Complete Value fixture", image: "", priceLovelace: "9000000", priceAssets: [{ unit, quantity: "7" }] };
}
