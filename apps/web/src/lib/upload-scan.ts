import { MAX_BANNER_BYTES, MAX_LOGO_BYTES } from "@aggro/types";

const ALLOWED = new Set(["image/png", "image/jpeg", "image/webp", "image/gif"]);

export type UploadKind = "logo" | "banner" | "media";

export type ScannedUpload = {
  bytes: Uint8Array;
  contentType: string;
  filename: string;
};

function sniff(bytes: Uint8Array): string | null {
  if (bytes.length < 12) return null;
  if (bytes[0] === 0x89 && bytes[1] === 0x50 && bytes[2] === 0x4e && bytes[3] === 0x47) return "image/png";
  if (bytes[0] === 0xff && bytes[1] === 0xd8 && bytes[2] === 0xff) return "image/jpeg";
  if (bytes[0] === 0x47 && bytes[1] === 0x49 && bytes[2] === 0x46) return "image/gif";
  if (
    bytes[0] === 0x52 &&
    bytes[1] === 0x49 &&
    bytes[2] === 0x46 &&
    bytes[3] === 0x46 &&
    bytes[8] === 0x57 &&
    bytes[9] === 0x45 &&
    bytes[10] === 0x42 &&
    bytes[11] === 0x50
  ) {
    return "image/webp";
  }
  return null;
}

export function scanUpload(file: File, bytes: Uint8Array, kind: UploadKind): ScannedUpload {
  const max = kind === "banner" ? MAX_BANNER_BYTES : MAX_LOGO_BYTES;
  if (bytes.byteLength === 0) throw new Error("empty file");
  if (bytes.byteLength > max) {
    throw new Error(kind === "banner" ? "Banner must be 5 MB or smaller." : "Logo must be 1.5 MB or smaller.");
  }
  const sniffed = sniff(bytes);
  if (!sniffed || !ALLOWED.has(sniffed)) {
    throw new Error("Only PNG, JPEG, WebP, or GIF images are allowed.");
  }
  const declared = (file.type || sniffed).toLowerCase();
  if (declared && declared !== sniffed && declared !== "application/octet-stream") {
    throw new Error("File type does not match its contents.");
  }
  const filename = file.name.replace(/[^\w.\-]+/g, "_").slice(0, 80) || "upload";
  return { bytes, contentType: sniffed, filename };
}
