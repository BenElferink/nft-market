import { isIpfsMedia } from "@/lib/art";

/**
 * `thumb256`, `thumb512` and `still` are always a still first frame, so cards, grids and
 * banners never download an animation. `large` keeps a GIF animated (asset page only).
 */
export type AssetMediaVariant = "thumb256" | "thumb512" | "large" | "still" | "original";

const UNIT = /^[0-9a-f]+$/;

/** Absolute API URL for a catalogued asset image; signed provider URLs never reach the browser. */
export function apiMediaUrl(unit: string, variant: AssetMediaVariant): string {
  const origin = new URL(process.env.NEXT_PUBLIC_API_URL ?? "https://api.aggro.pro").origin;
  return `${origin}/ipfs/asset/${encodeURIComponent(unit.toLowerCase())}/${variant}`;
}

/**
 * Absolute API URL for one of a catalogued asset's files: `files[index]` of the
 * catalogue's files list. HTML documents use the directory form (`directory`,
 * trailing slash) so their relative sub-resources resolve under the same route;
 * audio and video use the bare file URL.
 */
export function apiFileUrl(unit: string, index: number, directory = false): string {
  if (!Number.isInteger(index) || index < 0 || index > 255) throw new RangeError("File index out of range");
  const origin = new URL(process.env.NEXT_PUBLIC_API_URL ?? "https://api.aggro.pro").origin;
  return `${origin}/ipfs/asset/${encodeURIComponent(unit.toLowerCase())}/files/${index}${directory ? "/" : ""}`;
}

/** True for a hex Cardano unit the API route can serve. */
/** A metadata `ipfs://` reference through the API's gateway. */
export function apiIpfsUrl(path: string): string {
  const origin = new URL(process.env.NEXT_PUBLIC_API_URL ?? "https://api.aggro.pro").origin;
  return `${origin}/ipfs/${path.split("/").map(encodeURIComponent).join("/")}`;
}

export function isAssetUnit(unit: string | undefined): unit is string {
  return typeof unit === "string" && UNIT.test(unit.toLowerCase()) && unit.length >= 56 && unit.length <= 120;
}

/** Card sources: 256 px default plus a 512 px candidate for dense displays. */
export function apiMediaCardSources(unit: string): { src: string; srcSet: string } {
  const small = apiMediaUrl(unit, "thumb256");
  return { src: small, srcSet: `${small} 256w, ${apiMediaUrl(unit, "thumb512")} 512w` };
}

/** Crawler images for an asset page: the API 512 px thumbnail when catalogued, else a non-IPFS https image. */
export function assetOgImages(listing: { image?: string; asset: { unit: string } }): string[] | undefined {
  if (!listing.image) return undefined;
  if (isAssetUnit(listing.asset.unit)) return [apiMediaUrl(listing.asset.unit, "thumb512")];
  // A crawler cannot fetch an ipfs:// content reference and there is no unit-less API URL.
  const image = listing.image.trim();
  return /^https:\/\//i.test(image) && !isIpfsMedia(image) ? [image] : undefined;
}
