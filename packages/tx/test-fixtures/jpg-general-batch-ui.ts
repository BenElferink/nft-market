import { Data, ScriptHash } from "@evolution-sdk/evolution";
import { blake2b } from "@noble/hashes/blake2.js";
import type { Listing } from "@aggro/types";
import { JPG_V2_HASH, plutusAddress } from "../src/jpg-market.ts";
import { parseJpgGeneralValue } from "../src/jpg-general-value.ts";
import { scriptAddressFromHash } from "../src/scripts.ts";
import { bytesToHex, hexToBytes } from "../src/hex.ts";
import { actor, maker, makerKey, unit } from "./value-offer-ui.ts";
export { actor, alternate, maker, unit, walletRow } from "./value-offer-ui.ts";
const c = (...fields: Data.Data[]) => new Data.Constr({ index: 0n, fields });

/** Existing sources only: two separate prices each request 7 exact + 3 wildcard
 * empty-name units and 9 ADA. No source is created, signed or submitted. */
export function jpgGeneralBatchUIFixture(): Listing[] {
  const sourceAddress = scriptAddressFromHash(ScriptHash.fromHex(JPG_V2_HASH), "mainnet");
  return [1, 2].map(index => {
    const raw = Data.toCBORHex(c(hexToBytes(makerKey), [c(plutusAddress(maker), new Map<Data.Data, Data.Data>([
      [hexToBytes(unit), c(3n, new Map([[new Uint8Array(), 7n]]))],
      [new Uint8Array(), c(0n, new Map([[new Uint8Array(), 9000000n]]))],
    ]))]));
    const target = "33".repeat(28) + "44", assets = [{ unit: target, quantity: "7" }, { unit: "ee".repeat(28), quantity: "18446744073709551615" }];
    const source = { sourceAddress, sourceRef: { txHash: "88".repeat(32), index }, datumType: "hash" as const, datumCbor: raw, datumHash: bytesToHex(blake2b(hexToBytes(raw), { dkLen: 32 })), inputLovelace: 4000000n, inputAssets: assets, network: "mainnet" as const };
    const order = parseJpgGeneralValue(source);
    return { id: order.manifest.orderId, utxo: source.sourceRef, venue: "jpg-v2", chain: "cardano", marketProfile: "jpg-v2-swap", marketAddress: sourceAddress, marketOwnerKey: makerKey, marketOrder: order.manifest, seller: maker, priceLovelace: "9000000", priceAssets: [{ unit, quantity: "7" }], asset: { unit: target, policyId: target.slice(0, 56), assetName: target.slice(56), quantity: "7" }, collectionPolicyId: target.slice(0, 56), name: `Complete source ${index}`, image: "" };
  });
}
export const jpgGeneralBatchUIBuyer = actor;
