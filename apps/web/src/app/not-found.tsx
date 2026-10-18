import Link from "next/link";
import { Compass } from "lucide-react";
import { EmptyState } from "@/components/ui/empty-state";
import { pageMetadata } from "@/lib/site";

export async function generateMetadata() {
  return pageMetadata({ title: "Not found" });
}

export default function NotFound() {
  return (
    <div className="animate-enter space-y-3 py-16">
      <p className="text-[11px] uppercase tracking-[0.24em] text-down">404</p>
      <h1 className="text-4xl font-semibold tracking-tight">Not found</h1>
      <EmptyState icon={<Compass className="h-5 w-5" />} title="Find something new" action={<Link href="/collections" className="btn-primary px-4 py-2 text-sm">Explore collections</Link>}>
        That listing or collection is not in the catalog yet. Browse collections to continue exploring.
      </EmptyState>
    </div>
  );
}
