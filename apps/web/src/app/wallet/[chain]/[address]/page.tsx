import { notFound, redirect } from "next/navigation";
import type { Metadata } from "next";
import { loadCollectionsByPolicyIds, loadWalletListings } from "@/lib/catalog-loaders";
import { chainFromAddress, walletPath, type ChainId } from "@aggro/types";
import { WalletDesk } from "@/components/wallet-desk";
import { onDesk, requireUrlChain } from "@/lib/chain-route";
import { sanitizeAddress } from "@/lib/sanitize";
import { shortAddr } from "@/lib/address";
import { pageMetadata } from "@/lib/site";
import { cardanoBech32ToHex, enterpriseAddressFrom, stakeAddressFrom } from "@/lib/cardano-address";

import { readAppNetwork } from "@aggro/tx";

export const dynamic = "force-dynamic";

function walletRouteAddress(raw: string, chain: ChainId): string | null {
  let decoded: string;
  try { decoded = decodeURIComponent(raw); } catch { return null; }
  const address = sanitizeAddress(decoded);
  if (!address || chainFromAddress(address) !== chain) return null;
  if (chain !== "cardano") return address;
  if (decoded !== address) return null;
  try {
    const hex = cardanoBech32ToHex(address), header = Number.parseInt(hex.slice(0, 2), 16), kind = header >> 4;
    if ((header & 15) !== (readAppNetwork() === "mainnet" ? 1 : 0)) return null;
    if (kind === 14) return hex.length === 58 && stakeAddressFrom(address) ? address.toLowerCase() : null;
    if (![0, 2, 4, 6].includes(kind) || !enterpriseAddressFrom(address)) return null;
    if (kind === 6 ? hex.length !== 58 : kind !== 4 && hex.length !== 114) return null;
    if (kind === 4) {
      // Validate only the existing pointer bytes. A pointer is never resolved
      // into an invented stake key or used as transaction authority here.
      let offset = 58;
      for (const [limit, groups] of [[0xffffffff, 5], [0xffff, 3], [0xffff, 3]] as const) {
        let value = 0, count = 0, byte = 0;
        do {
          if (offset >= hex.length || ++count > groups) return null;
          byte = Number.parseInt(hex.slice(offset, offset + 2), 16); offset += 2;
          if (count === 1 && byte === 0x80) return null;
          value = value * 128 + (byte & 0x7f);
          if (value > limit) return null;
        } while (byte & 0x80);
      }
      if (offset !== hex.length) return null;
    }
    return address.toLowerCase();
  } catch { return null; }
}

export async function generateMetadata({
  params,
}: {
  params: Promise<{ chain: string; address: string }>;
}): Promise<Metadata> {
  const { chain: chainSegment, address: raw } = await params;
  const chain = requireUrlChain(chainSegment);
  const address = walletRouteAddress(raw, chain);
  if (!address) return pageMetadata({ title: "Not found" });
  const stake = chain === "cardano" ? stakeAddressFrom(address) : null;
  const canonicalAddress = stake ?? address;
  const label = shortAddr(canonicalAddress);
  return await pageMetadata({
    title: label,
    description: `Listed and unlisted assets for ${label}.`,
    path: walletPath(canonicalAddress, chain),
  });
}

export default async function WalletPage({
  params,
}: {
  params: Promise<{ chain: string; address: string }>;
}) {
  const { chain: chainSegment, address: raw } = await params;
  const chain = requireUrlChain(chainSegment);
  const address = walletRouteAddress(raw, chain);
  if (!address) notFound();
  const stake = chain === "cardano" ? stakeAddressFrom(address) : null;
  if (chain === "cardano" && stake && stake.toLowerCase() !== address.toLowerCase()) {
    redirect(walletPath(stake, chain));
  }
  const listings = (await loadWalletListings(stake ?? address)).filter((item) => onDesk(item, chain));
  const collections = await loadCollectionsByPolicyIds(listings.map((item) => item.collectionPolicyId));
  return (
    <WalletDesk
      address={stake ?? address}
      chain={chain}
      listings={listings}
      collections={collections.filter((item) => onDesk(item, chain))}
    />
  );
}
