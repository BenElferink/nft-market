import { PageIntro } from "@/components/page-intro";
import Link from "next/link";
import { Compass } from "lucide-react";
import { EmptyState } from "@/components/ui/empty-state";
import { pageMetadata } from "@/lib/site";

export async function generateMetadata() {
  return pageMetadata({ title: "Not found" });
}

export default function NotFound() {
  return (
    <div className="animate-enter space-y-4">
      <PageIntro title="Not found" />
      <EmptyState icon={<Compass className="h-5 w-5" />} title="Page unavailable" action={<Link href="/collections" className="btn-primary px-4 py-2 text-sm">Explore collections</Link>}>
        That listing or collection is not in the catalog yet. Browse collections to continue exploring.
      </EmptyState>
    </div>
  );
}
