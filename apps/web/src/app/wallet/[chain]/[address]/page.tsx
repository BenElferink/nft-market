import { notFound } from "next/navigation";
import type { Metadata } from "next";
import { loadCollections, loadWalletListings } from "@aggro/indexer";
import { chainFromAddress, walletPath } from "@aggro/types";
import { WalletDesk } from "@/components/wallet-desk";
import { onDesk, requireUrlChain } from "@/lib/chain-route";
import { sanitizeAddress } from "@/lib/sanitize";
import { shortAddr } from "@/lib/address";
import { pageMetadata } from "@/lib/site";

export const dynamic = "force-dynamic";

export async function generateMetadata({
  params,
}: {
  params: Promise<{ chain: string; address: string }>;
}): Promise<Metadata> {
  const { chain: chainSegment, address: raw } = await params;
  const chain = requireUrlChain(chainSegment);
  const address = sanitizeAddress(decodeURIComponent(raw));
  if (!address || chainFromAddress(address) !== chain) return pageMetadata({ title: "Not found" });
  const label = shortAddr(address);
  return await pageMetadata({
    title: label,
    description: `Listed and unlisted assets for ${label}.`,
    path: walletPath(address, chain),
  });
}

export default async function WalletPage({
  params,
}: {
  params: Promise<{ chain: string; address: string }>;
}) {
  const { chain: chainSegment, address: raw } = await params;
  const chain = requireUrlChain(chainSegment);
  const address = sanitizeAddress(decodeURIComponent(raw));
  if (!address || chainFromAddress(address) !== chain) notFound();
  const [listings, collections] = await Promise.all([loadWalletListings(address), loadCollections()]);
  return (
    <WalletDesk
      address={address}
      chain={chain}
      listings={listings.filter((item) => onDesk(item, chain))}
      collections={collections.filter((item) => onDesk(item, chain))}
    />
  );
}
