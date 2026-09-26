import { pageMetadata } from "@/lib/site";

export async function generateMetadata() {
  return pageMetadata({ title: "Not found" });
}

export default function NotFound() {
  return (
    <div className="animate-enter space-y-3 py-16">
      <p className="text-[11px] uppercase tracking-[0.24em] text-down">404</p>
      <h1 className="text-4xl font-semibold tracking-tight">Not found</h1>
      <p className="max-w-md text-muted">That listing or collection is not in the catalog yet.</p>
    </div>
  );
}
