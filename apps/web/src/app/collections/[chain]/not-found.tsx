import Link from "next/link";
import { Compass } from "lucide-react";
import { PageIntro } from "@/components/page-intro";
import { EmptyState } from "@/components/ui/empty-state";
import { formatSlot, mainnetSlotDate } from "@/lib/protocol";
import { loadCatalogueCoverage } from "@/lib/protocol-loader";
import { pageMetadata } from "@/lib/site";

export async function generateMetadata() {
  return pageMetadata({ title: "Not found" });
}

/**
 * Collection not-found (#318). The catalogue is built by walking the chain in order, so a real policy
 * first minted after the covered slot has no row yet: say how far indexing has reached instead of
 * implying it doesn't exist. The status stays 404 and noindex.
 */
export default async function CollectionNotFound() {
  const coverage = await loadCatalogueCoverage();
  const date = coverage?.network === "mainnet" ? mainnetSlotDate(coverage.coveredSlot) : null;
  const reach = coverage ? (date ? `mints through ${date}` : `slot ${formatSlot(coverage.coveredSlot)}`) : null;
  return (
    <div className="animate-enter space-y-4">
      <PageIntro title="Not found" />
      <EmptyState icon={<Compass className="h-5 w-5" />} title="Collection not in the catalog yet" action={<Link href="/collections" className="btn-primary px-4 py-2 text-sm">Explore collections</Link>}>
        {reach
          ? `Aggro indexes Cardano in chain order and has reached ${reach}. Collections first minted later appear as indexing reaches them. If the policy is older, check the ID.`
          : "That collection is not in the catalog yet. Browse collections to continue exploring."}
      </EmptyState>
    </div>
  );
}
