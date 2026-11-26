import { PageIntro } from "@/components/page-intro";
import { Suspense } from "react";
import { pageMetadata } from "@/lib/site";
import { AllCollectionsSection } from "../all-collections-section";
import { AllCollectionsSkeleton, TopCollectionsSkeleton } from "../collections-skeletons";
import { TopCollectionsSection } from "../top-collections-section";

export const dynamic = "force-dynamic";

export async function generateMetadata() {
  return pageMetadata({ title: "Collections", path: "/collections" });
}

export default async function CollectionsPage() {
  return (
    <div className="space-y-5">
      <PageIntro title="Collections" />
      <Suspense fallback={<TopCollectionsSkeleton />}>
        <TopCollectionsSection />
      </Suspense>
      <Suspense fallback={<AllCollectionsSkeleton />}>
        <AllCollectionsSection />
      </Suspense>
    </div>
  );
}
