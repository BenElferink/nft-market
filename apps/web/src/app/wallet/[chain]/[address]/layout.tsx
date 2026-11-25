import type { ReactNode } from "react";
import { notFound, redirect } from "next/navigation";
import { walletPath } from "@aggro/types";
import { requireUrlChain } from "@/lib/chain-route";
import { stakeAddressFrom } from "@/lib/cardano-address";
import { walletRouteAddress } from "@/lib/wallet-route";

/** Validates and canonicalises the address above the loading boundary, so a bad one is a real 404 and a payment address a real redirect. */
export default async function WalletLayout({
  children,
  params,
}: {
  children: ReactNode;
  params: Promise<{ chain: string; address: string }>;
}) {
  const { chain: chainSegment, address: raw } = await params;
  const chain = requireUrlChain(chainSegment);
  const address = walletRouteAddress(raw, chain);
  if (!address) notFound();
  const stake = chain === "cardano" ? stakeAddressFrom(address) : null;
  if (stake && stake.toLowerCase() !== address.toLowerCase()) redirect(walletPath(stake, chain));
  return children;
}
