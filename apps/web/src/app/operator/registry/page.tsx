import { RegistryOperator } from "@/components/registry-operator";
import { pageMetadata } from "@/lib/site";

export async function generateMetadata() {
  return { ...await pageMetadata({ title: "Registry operator" }), robots: { index: false, follow: false } };
}
export default async function RegistryPage({ searchParams }: { searchParams: Promise<{ policy?: string }> }) {
  const { policy } = await searchParams;
  return <RegistryOperator policy={typeof policy === "string" && /^[a-f0-9]{56}$/.test(policy) ? policy : ""} />;
}
