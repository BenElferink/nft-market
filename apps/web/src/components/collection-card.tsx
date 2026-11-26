"use client";

import { publicAPI } from "@/lib/public-api";
import { useEffect, useRef, useState } from "react";
import Link from "next/link";
import type { CollectionRecord } from "@aggro/types";
import {
  collectionNeedsMintImage,
  collectionPath,
} from "@aggro/types";
import { CollectionQuotes } from "@/components/collection-quotes";
import { MediaWell, NftMedia } from "@/components/nft-media";
import { ChainBadge } from "@/components/venue-badge";
import { collectionArt } from "@/lib/collection-art";

export function CollectionCard({
  collection,
  latestMintImage,
  latestMintUnit,
  showChain = true,
}: {
  collection: CollectionRecord;
  latestMintImage?: string;
  /** Catalogue unit of `latestMintImage`, when the caller already looked it up. */
  latestMintUnit?: string;
  index?: number;
  showChain?: boolean;
}) {
  const [fetchedMint, setFetchedMint] = useState<{key:string; image:string; unit?:string} | null>(null);
  const nodeRef = useRef<HTMLDivElement>(null);
  const key = `${collection.chain ?? "cardano"}:${collection.policyId}`;
  const mintImage = latestMintImage?.trim() || collection.latestMintImage?.trim() || (fetchedMint?.key === key ? fetchedMint.image : "");
  const needsMint = !mintImage && collectionNeedsMintImage(collection);

  useEffect(() => {
    if (!needsMint) return;
    const node = nodeRef.current;
    if (!node || typeof IntersectionObserver === "undefined") return;
    let cancelled = false;
    const controller = new AbortController();
    const io = new IntersectionObserver(
      (entries) => {
        if (!entries.some((entry) => entry.isIntersecting)) return;
        io.disconnect();
        void publicAPI.mintImage({ path: { chain: collection.chain ?? "cardano", policy: collection.policyId }, signal: controller.signal })
          .then((body: { image?: string; unit?: string } | null) => {
            const image =
              typeof body?.image === "string" ? body.image.trim() : "";
            const unit = typeof body?.unit === "string" ? body.unit.trim() : "";
            if (image && !cancelled) setFetchedMint({key,image,...(unit ? {unit} : {})});
          })
          .catch(() => {});
      },
      { rootMargin: "240px" },
    );
    io.observe(node);
    return () => { cancelled = true; controller.abort(); io.disconnect(); };
  }, [needsMint, collection.policyId, collection.chain, key]);

  const mintUnit = latestMintUnit?.trim() || (fetchedMint?.key === key ? fetchedMint.unit : undefined);
  const { banner, logo } = collectionArt(collection, mintImage, mintUnit);
  return (
    <div ref={nodeRef} className="h-full">
      <Link
        href={collectionPath(collection.policyId, collection.chain)}
        className="collection-card card-hover group glass market-card flex h-full flex-col overflow-hidden rounded-2xl"
      >
        <MediaWell aspect="aspect-[16/10]">
          <NftMedia
            seed={`${collection.policyId}-banner`}
            name={collection.title}
            image={banner}
            sizes="(max-width: 639px) 50vw, (max-width: 1023px) 33vw, 25vw"
            kind="banner"
          />
          {showChain ? (
            <div className="absolute left-2 top-2 z-10">
              <ChainBadge chain={collection.chain} />
            </div>
          ) : null}
        </MediaWell>
        <div className="px-3 py-2.5">
          <div className="flex items-center gap-2">
            <div className="collection-card-logo relative h-8 w-8 shrink-0 overflow-hidden rounded-lg border border-border">
              <NftMedia
                seed={collection.policyId}
                name={`${collection.title} logo`}
                image={logo}
                sizes="32px"
                kind="logo"
              />
            </div>
            <h2 className="min-w-0 truncate text-sm font-semibold tracking-tight">
              {collection.title}
            </h2>
          </div>
          <div className="mt-2">
            <CollectionQuotes
              collection={collection}
              showAssets
              showRoyalty={false}
            />
          </div>
        </div>
      </Link>
    </div>
  );
}
