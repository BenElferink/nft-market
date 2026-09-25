import { redirect } from "next/navigation";
import { collectionPath } from "@aggro/types";
import { requireUrlChain } from "@/lib/chain-route";

export const metadata = {
  robots: { index: false, follow: false },
};

export default async function CollectionSettingsPage({
  params,
}: {
  params: Promise<{ chain: string; policy: string }>;
}) {
  const { chain: chainSegment, policy } = await params;
  const chain = requireUrlChain(chainSegment);
  redirect(collectionPath(policy, chain));
}
