import { Data } from "@evolution-sdk/evolution";
import { bytesToHex } from "./hex.ts";

function bytesToUtf8(bytes: Uint8Array): string {
  try {
    return new TextDecoder("utf-8", { fatal: false }).decode(bytes);
  } catch {
    return "";
  }
}

function keyOf(node: Data.Data): string {
  if (typeof node === "bigint") return node.toString();
  if (node instanceof Uint8Array) return bytesToUtf8(node) || bytesToHex(node);
  return "";
}

function dataToJson(node: Data.Data): unknown {
  if (typeof node === "bigint") return node.toString();
  if (node instanceof Uint8Array) {
    const text = bytesToUtf8(node);
    if (text && /^[\x20-\x7e\n\r\t]*$/u.test(text)) return text;
    return bytesToHex(node);
  }
  if (Array.isArray(node)) return node.map(dataToJson);
  if (node instanceof Map) {
    const out: Record<string, unknown> = {};
    for (const [key, value] of node) {
      const name = keyOf(key);
      if (name) out[name] = dataToJson(value);
    }
    return out;
  }
  if (node instanceof Data.Constr) {
    if (node.fields.length >= 1) return dataToJson(node.fields[0]!);
    return null;
  }
  return null;
}

/** CIP-68 reference-NFT datum (Constr 0 [metadata map, version]) → CIP-25-shaped record. */
export function metadataRecordFromDatumCbor(cborHex: string): Record<string, unknown> | null {
  const trimmed = cborHex.trim();
  if (!trimmed) return null;
  try {
    const json = dataToJson(Data.fromCBORHex(trimmed));
    if (!json || typeof json !== "object" || Array.isArray(json)) return null;
    return json as Record<string, unknown>;
  } catch {
    return null;
  }
}
