import Link from "next/link";
import { loadCollections } from "@/lib/catalog-loaders";
import { CollectionExplorer } from "@/components/catalog-desks";

export async function AllCollectionsSection({ afterPolicyId }: { afterPolicyId?: string }) {
  const rows = await loadCollections(101, { afterPolicyId });
  const collections = rows.slice(0, 100);
  return <div className="space-y-4"><CollectionExplorer collections={collections} />
    <nav aria-label="Collections pages" className="flex justify-center gap-4">
      {afterPolicyId ? <Link className="btn-ghost px-4 py-2" href="/collections">First page</Link> : null}
      {rows.length > 100 ? <Link className="btn-ghost px-4 py-2" href={`/collections?after=${collections.at(-1)!.policyId}`}>Next</Link> : null}
    </nav>
  </div>;
}
