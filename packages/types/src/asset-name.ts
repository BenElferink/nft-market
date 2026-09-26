import { cip67Label } from "./cip67.ts";

function hexToBytes(hex: string): Uint8Array | null {
  const raw = hex.trim().toLowerCase().replace(/^0x/, "");
  if (!raw || raw.length % 2 !== 0 || /[^0-9a-f]/.test(raw)) return null;
  const bytes = new Uint8Array(raw.length / 2);
  for (let i = 0; i < bytes.length; i += 1) {
    bytes[i] = Number.parseInt(raw.slice(i * 2, i * 2 + 2), 16);
  }
  return bytes;
}

function isPrintable(text: string): boolean {
  if (!text) return false;
  if (/[\u0000-\u0008\u000b\u000c\u000e-\u001f]/.test(text)) return false;
  return !text.includes("\uFFFD");
}

/** UTF-8 asset name. CIP-67 labels are stripped before decode. */
export function decodeAssetName(assetNameHex: string): string {
  const hex = assetNameHex.trim().toLowerCase();
  if (!hex) return "";
  const labeled = cip67Label(hex);
  const payload = labeled == null ? hex : hex.slice(8);
  if (!payload) return "";
  const bytes = hexToBytes(payload);
  if (!bytes) return assetNameHex.trim();
  try {
    const text = new TextDecoder("utf-8", { fatal: true }).decode(bytes);
    return isPrintable(text) ? text : payload;
  } catch {
    return payload;
  }
}

export function displayAssetName(assetNameHex: string, fallback = ""): string {
  return decodeAssetName(assetNameHex) || fallback || assetNameHex.trim();
}
