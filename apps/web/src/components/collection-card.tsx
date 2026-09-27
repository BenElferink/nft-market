import Link from "next/link";
import type { CollectionRecord } from "@aggro/types";
import { collectionMediaRef, collectionPath } from "@aggro/types";
import { CollectionQuotes } from "@/components/collection-quotes";
import { MediaWell, NftMedia } from "@/components/nft-media";
import { ChainBadge } from "@/components/venue-badge";

export function CollectionCard({
  collection,
  latestMintImage,
  showChain = true,
}: {
  collection: CollectionRecord;
  latestMintImage?: string;
  index?: number;
  showChain?: boolean;
}) {
  const banner = collectionMediaRef(collection.banner, latestMintImage);
  const logo = collectionMediaRef(collection.logo, latestMintImage);
  return (
    <Link
      href={collectionPath(collection.policyId, collection.chain)}
      className="card-hover group glass flex h-full flex-col overflow-hidden rounded-2xl"
    >
      <MediaWell aspect="aspect-[16/10]">
        <NftMedia
          seed={`${collection.policyId}-banner`}
          name={collection.title}
          image={banner}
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
          <div className="relative h-8 w-8 shrink-0 overflow-hidden rounded-lg border border-border">
            <NftMedia
              seed={collection.policyId}
              name={`${collection.title} logo`}
              image={logo}
              kind="logo"
            />
          </div>
          <h2 className="min-w-0 truncate text-sm font-semibold tracking-tight">
            {collection.title}
          </h2>
        </div>
        <div className="mt-2">
          <CollectionQuotes collection={collection} />
        </div>
      </div>
    </Link>
  );
}
