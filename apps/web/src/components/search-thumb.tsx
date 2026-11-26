import { MediaImage } from "@/components/media-image";
import { apiMediaUrl, isAssetUnit } from "@/lib/api-media";

/** Square search-row image loaded by catalogue unit (#262); a blank tile when the hit has none. */
export function SearchThumb({ unit, round = false }: { unit?: string; round?: boolean }) {
  const shape = round ? "rounded-full" : "rounded-lg";
  return (
    <span data-testid="search-thumb" className={`relative block h-10 w-10 shrink-0 overflow-hidden bg-background/60 ${shape}`} aria-hidden="true">
      {isAssetUnit(unit) ? <MediaImage src={apiMediaUrl(unit, "thumb256")} alt="" className="absolute inset-0 h-full w-full object-cover" /> : null}
    </span>
  );
}
