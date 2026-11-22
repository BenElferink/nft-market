import { ProtocolDesk } from "@/components/protocol-desk";
import { UnavailableState } from "@/components/ui/unavailable-state";
import { loadProtocolPage } from "@/lib/protocol-loader";
import { pageMetadata } from "@/lib/site";

export const dynamic = "force-dynamic";

export async function generateMetadata() {
  return pageMetadata({
    title: "Protocol",
    description: "Live Cardano chain tip, supported marketplace venues with liquidity, Aggro service fees and the installed contract release.",
    path: "/protocol",
  });
}

export default async function ProtocolPage() {
  const data = await loadProtocolPage();
  if (!data) return <UnavailableState title="Protocol facts could not be loaded" />;
  return <ProtocolDesk overview={data.overview} release={data.config.release} loadedAt={data.loadedAt} />;
}
