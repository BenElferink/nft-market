import { notFound, redirect } from "next/navigation";
import { chainFromSegment, walletPath } from "@aggro/types";
import { sanitizeAddress } from "@/lib/sanitize";

export const dynamic = "force-dynamic";

export default async function WalletChainOrLegacy({
  params,
}: {
  params: Promise<{ chain: string }>;
}) {
  const { chain: segment } = await params;
  if (chainFromSegment(segment)) notFound();
  const address = sanitizeAddress(decodeURIComponent(segment));
  if (!address) notFound();
  redirect(walletPath(address));
}
