import type { LegacyAsset as Asset } from "./legacy-market.ts";

/** A named NFT is the merchandise. All other authenticated raw source units
 * remain maker escrow, even when a unit is also used for native payment. */
export function fliprSourceRefundAssets(source: readonly Asset[], namedUnit: string): Asset[] {
  if (!source.length || source.length > 64 || !/^[a-f0-9]{56}(?:[a-f0-9]{2}){0,32}$/.test(namedUnit) || ["000643b0", "0014df10", "001bc280"].some(prefix => namedUnit.slice(56).startsWith(prefix))) throw new Error("Flipr buy requires exactly its datum NFT.");
  const seen = new Set<string>();
  let found = false;
  const refund: Asset[] = [];
  for (const asset of source) {
    if (!/^[a-f0-9]{56}(?:[a-f0-9]{2}){0,32}$/.test(asset.unit) || !/^[1-9][0-9]{0,19}$/.test(asset.quantity) || BigInt(asset.quantity) > 0xffffffffffffffffn || seen.has(asset.unit)) throw new Error("Invalid complete Flipr source asset quantity or identity.");
    seen.add(asset.unit);
    if (asset.unit === namedUnit) {
      if (asset.quantity !== "1") throw new Error("Flipr buy requires exactly one datum NFT.");
      found = true;
    } else refund.push({ ...asset });
  }
  if (!found) throw new Error("Flipr buy requires exactly its datum NFT.");
  return refund.sort((a,b) => a.unit.localeCompare(b.unit));
}
