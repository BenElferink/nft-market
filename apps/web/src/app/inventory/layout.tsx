import type { ReactNode } from "react";
import { pageMetadata } from "@/lib/site";

export async function generateMetadata() {
  return {
    ...(await pageMetadata({ title: "Inventory", path: "/inventory" })),
    robots: { index: false, follow: true },
  };
}

export default function InventoryLayout({ children }: { children: ReactNode }) {
  return children;
}
