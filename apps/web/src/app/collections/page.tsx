import { Suspense } from "react";
import { pageMetadata } from "@/lib/site";
import { AllCollectionsSection } from "./all-collections-section";
import { AllCollectionsSkeleton, TopCollectionsSkeleton } from "./collections-skeletons";
import { TopCollectionsSection } from "./top-collections-section";

export const dynamic = "force-dynamic";

export async function generateMetadata() {
  return pageMetadata({ title: "Collections", path: "/collections" });
}

export default async function CollectionsPage({ searchParams }: { searchParams: Promise<{ after?: string }> }) {
  const raw = (await searchParams).after;
  const afterPolicyId = raw && /^[0-9a-f]{56}$/.test(raw) ? raw : undefined;
  return (
    <div className="space-y-8">
      <Suspense fallback={<TopCollectionsSkeleton />}>
        <TopCollectionsSection />
      </Suspense>
      <Suspense fallback={<AllCollectionsSkeleton />}>
        <AllCollectionsSection afterPolicyId={afterPolicyId} />
      </Suspense>
    </div>
  );
}
