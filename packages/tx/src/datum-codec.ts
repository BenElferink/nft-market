import { Data } from "@evolution-sdk/evolution";
import { cborForSemanticRead, readCborSlices, type CborSlice } from "./cbor-slices.ts";
import { bytesToHex } from "./hex.ts";

// A self-delimiting application identity, including nested maps. The SDK's
// canonical map encoder sorts only by key length, so it cannot identify equal
// maps whose same-length entries arrive in different orders. This read-only
// identity never changes the Data value or its authenticated encoding.
function datumIdentity(data: Data.Data): string {
  if (typeof data === "bigint") return `i${data};`;
  if (data instanceof Uint8Array) return `b${bytesToHex(data)};`;
  if (data instanceof Data.Constr) return `c${data.index}[${data.fields.map(datumIdentity).join("")}]`;
  if (Array.isArray(data)) return `l[${data.map(datumIdentity).join("")}]`;
  if (data instanceof Map) {
    const pairs = [...data].map(([key, value]) => [datumIdentity(key), datumIdentity(value)] as const);
    pairs.sort(([a], [b]) => a < b ? -1 : a > b ? 1 : 0);
    return `m[${pairs.map(([key, value]) => key + value).join("")}]`;
  }
  throw new Error("Marketplace datum contains an unsupported semantic value.");
}

/** Decode a bounded, unambiguous Plutus value for semantic inspection only.
 * Original wire remains the datum hash/integrity/evaluation preimage. */
export function decodeDatumCbor(cbor: string): Data.Data {
  if (typeof cbor !== "string" || !/^(?:[a-f0-9]{2}){1,32768}$/i.test(cbor)) throw new Error("Malformed marketplace datum preimage.");
  const { bytes, root } = readCborSlices(cbor);
  const semantic = (item: CborSlice) => Data.fromCBORHex(cborForSemanticRead(bytesToHex(bytes.subarray(item.start, item.end))));
  function validate(item: CborSlice): void {
    if (item.major === 3 || item.major === 7) throw new Error("Marketplace datum contains non-Plutus CBOR.");
    if (item.major === 2 && item.argument !== null && item.argument > 64n) throw new Error("Marketplace datum bytes must use bounded Plutus chunks.");
    if (item.major === 6 && !(item.argument === 2n || item.argument === 3n || item.argument === 102n || item.argument !== null && (item.argument >= 121n && item.argument <= 127n || item.argument >= 1280n && item.argument <= 1400n))) throw new Error("Marketplace datum contains an unsupported Plutus tag.");
    if (item.major === 6) {
      const child = item.children[0]!;
      if (item.argument === 2n || item.argument === 3n) {
        if (child.major !== 2) throw new Error("Marketplace datum bignum requires bytes.");
      } else if (item.argument === 102n) {
        const [index, fields] = child.children;
        if (child.major !== 4 || child.children.length !== 2 || index?.major !== 0 || fields?.major !== 4) throw new Error("Marketplace datum constructor requires a uint64 index and fields array.");
      } else if (child.major !== 4) throw new Error("Marketplace datum constructor requires a fields array.");
    }
    for (const child of item.children) validate(child);
    if (item.major === 5) {
      const keys = new Set<string>();
      for (let index = 0; index < item.children.length; index += 2) {
        const key = datumIdentity(semantic(item.children[index]!));
        if (keys.has(key)) throw new Error("Marketplace datum contains duplicate semantic map keys.");
        keys.add(key);
      }
    }
  }
  validate(root);
  return semantic(root);
}
