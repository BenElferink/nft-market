import { notFound } from "next/navigation";
import type { Metadata } from "next";
import Link from "next/link";
import { loadCollectionPage, collectionPageNumber } from "@/lib/collection-desk-loader";
import { collectionHasNfts, collectionPath, resolveCollectionMedia, SITE_DESCRIPTION } from "@aggro/types";
import { CollectionDesk } from "@/components/collection-desk";
import { requireUrlChain } from "@/lib/chain-route";
import { pageMetadata } from "@/lib/site";

export async function generateMetadata({
  params,
  searchParams,
}: {
  params: Promise<{ chain: string; policy: string }>;
  searchParams: Promise<{ page?: string | string[] }>;
}): Promise<Metadata> {
  const { chain: chainSegment, policy } = await params;
  const chain = requireUrlChain(chainSegment);
  const page = collectionPageNumber((await searchParams).page);
  const { collection, latestMintImage } = await loadCollectionPage(policy, chain, page);
  if (!collection || !collectionHasNfts(collection)) return pageMetadata({ title: "Not found" });
  const media = resolveCollectionMedia(collection, latestMintImage);
  return await pageMetadata({
    title: collection.title,
    description: collection.description || SITE_DESCRIPTION,
    path: collectionPath(collection.policyId, chain),
    images: [media.banner || media.logo],
  });
}

export default async function CollectionPage({
  params,
  searchParams,
}: {
  params: Promise<{ chain: string; policy: string }>;
  searchParams: Promise<{ page?: string | string[] }>;
}) {
  const { chain: chainSegment, policy } = await params;
  const chain = requireUrlChain(chainSegment);
  const page = collectionPageNumber((await searchParams).page);
  const { collection, listings, offers, latestMintImage, events, hasMore } = await loadCollectionPage(policy, chain, page);
  if (!collection || !collectionHasNfts(collection)) notFound();
  return (
    <div className="space-y-4"><CollectionDesk
      collection={collection}
      listings={listings}
      offers={offers}
      events={events}
      latestMintImage={latestMintImage}
    />
      <nav aria-label="Collection pages" className="flex flex-wrap items-center justify-center gap-4">
        {page > 1 ? <Link className="btn-ghost px-4 py-2" href={`${collectionPath(policy, chain)}?page=${page - 1}`}>Previous</Link> : null}
        <span className="text-sm text-muted">Page {page}</span>
        {hasMore ? <Link className="btn-ghost px-4 py-2" href={`${collectionPath(policy, chain)}?page=${page + 1}`}>Next</Link> : null}
      </nav>
    </div>
  );
}
