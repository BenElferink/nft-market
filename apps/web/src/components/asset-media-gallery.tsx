"use client";

import { useState } from "react";
import { sameMediaRef, type Listing } from "@aggro/types";
import { MediaWell, NftMedia } from "@/components/nft-media";
import { listingFiles } from "@/lib/media-kind";

export function AssetMediaGallery({ listing }: { listing: Listing }) {
  const files = listingFiles(listing);
  const [index, setIndex] = useState(0);
  const active = files[Math.min(index, Math.max(files.length - 1, 0))];
  // The asset image variants serve the catalogue image only, never alternate files.
  const unitFor = (src?: string) => (sameMediaRef(src, listing.image) ? listing.asset.unit : undefined);
  // Files load through the API files route, addressed by the file's position in
  // the catalogue's own files list (not the display order, which prepends the
  // image). The main image field is often also files[0] (the indexer derives it
  // from the files list), so media that equals the image still gets a file ref
  // when it is in the files list; image kinds prefer the unit variants. Only a src
  // absent from the files list has no ref. An entry the indexer synthesized from
  // the image field (not on-chain file metadata) still gets a ref, and the route
  // answers 404 for it; the client cannot tell the two apart.
  const fileFor = (src?: string) => {
    if (!src) return undefined;
    const index = (listing.files ?? []).findIndex(file => sameMediaRef(file.src, src));
    return index >= 0 ? { unit: listing.asset.unit, index } : undefined;
  };
  const activeFile = fileFor(active?.src);

  return (
    <div className="min-w-0 w-full space-y-3" data-testid="asset-media-gallery">
      <div className="surface-panel overflow-hidden" data-testid="asset-media">
        <MediaWell className="bg-card">
          {active ? (
            <NftMedia
              seed={listing.asset.unit}
              name={active.name ?? listing.name}
              image={active.src}
              unit={unitFor(active.src)}
              file={activeFile}
              sizes="(max-width: 767px) 100vw, 50vw"
              priority
              mime={active.mime}
              fit="contain"
              controls
            />
          ) : (
            <NftMedia seed={listing.asset.unit} name={listing.name} image={listing.image} unit={listing.asset.unit} sizes="(max-width: 767px) 100vw, 50vw" priority fit="contain" controls />
          )}
        </MediaWell>
      </div>
      {files.length > 1 ? (
        // Horizontal overflow also clips vertically: the padding holds each thumb's ring
        // (4px) and focus outline (5px), and the negative margins keep the thumbs in place.
        <div className="-mx-1.5 -mt-1.5 -mb-0.5 flex scroll-px-1.5 gap-2 overflow-x-auto p-1.5" data-testid="asset-media-thumbs">
          {files.map((file, i) => {
            const selected = i === index;
            return (
              <button
                key={`${file.src}-${i}`}
                type="button"
                data-testid="asset-media-thumb"
                aria-label={file.name ?? (i === 0 ? listing.name : `File ${i + 1}`)}
                aria-pressed={selected}
                onClick={() => setIndex(i)}
                className={`w-16 shrink-0 overflow-hidden rounded-xl ring-offset-2 ring-offset-background ${
                  selected ? "ring-2 ring-accent" : "ring-1 ring-border"
                }`}
              >
                <MediaWell>
                  <NftMedia
                    seed={listing.asset.unit}
                    name={file.name ?? listing.name}
                    image={file.src}
                    unit={unitFor(file.src)}
                    file={fileFor(file.src)}
                    sizes="64px"
                    mime={file.mime}
                    fit="cover"
                    variant="thumb"
                  />
                </MediaWell>
              </button>
            );
          })}
        </div>
      ) : null}
    </div>
  );
}
