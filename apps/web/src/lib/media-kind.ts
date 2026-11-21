import { mediaKey, type AssetMedia } from "@aggro/types";

export type MediaKind = "image" | "video" | "audio" | "model" | "html" | "unknown";

const IMAGE = new Set(["png", "jpg", "jpeg", "gif", "webp", "svg", "avif", "bmp", "tif", "tiff", "apng"]);
const VIDEO = new Set(["mp4", "webm", "mov", "m4v", "ogv", "ogg"]);
const AUDIO = new Set(["mp3", "wav", "flac", "m4a", "aac", "opus", "oga"]);
const MODEL = new Set(["glb", "gltf", "usdz"]);
const HTML = new Set(["html", "htm"]);

export function extensionOf(src: string): string {
  const trimmed = src.split("?")[0]?.split("#")[0] ?? "";
  const last = trimmed.split("/").pop() ?? "";
  const dot = last.lastIndexOf(".");
  if (dot < 0) return "";
  return last.slice(dot + 1).toLowerCase();
}

export function classifyMedia(src: string | undefined, mime?: string): MediaKind {
  const type = (mime ?? "").trim().toLowerCase();
  if (type.startsWith("image/")) return "image";
  if (type.startsWith("video/")) return "video";
  if (type.startsWith("audio/")) return "audio";
  if (type.includes("gltf") || type.includes("model")) return "model";
  if (type.includes("html")) return "html";

  const ext = extensionOf(src ?? "");
  if (IMAGE.has(ext)) return "image";
  if (VIDEO.has(ext)) return "video";
  if (AUDIO.has(ext)) return "audio";
  if (MODEL.has(ext)) return "model";
  if (HTML.has(ext)) return "html";
  // Preserve extensionless artwork when metadata omits MIME, but expose an
  // explicitly typed unsupported file as a downloadable file.
  return type ? "unknown" : src ? "image" : "unknown";
}

export function mediaKindLabel(kind: MediaKind): string {
  switch (kind) {
    case "video":
      return "Video";
    case "audio":
      return "Audio";
    case "model":
      return "3D";
    case "html":
      return "HTML";
    case "unknown":
      return "File";
    default:
      return "Image";
  }
}

export function listingFiles(listing: { image?: string; files?: AssetMedia[] }): AssetMedia[] {
  const seen = new Set<string>();
  const out: AssetMedia[] = [];
  for (const item of [{ src: listing.image ?? "" }, ...(listing.files ?? [])]) {
    const src = item.src?.trim();
    // Rows written before ipfs:// references hold gateway URLs: dedupe by canonical form.
    const key = mediaKey(src ?? "");
    if (!src || seen.has(key)) continue;
    seen.add(key);
    const next: AssetMedia = { src };
    if (item.mime) next.mime = item.mime;
    if (item.name) next.name = item.name;
    out.push(next);
  }
  return out;
}
