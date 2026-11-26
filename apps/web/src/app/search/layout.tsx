import type { ReactNode } from "react";
import { pageMetadata } from "@/lib/site";

export async function generateMetadata() {
  return {
    ...(await pageMetadata({ title: "Search", path: "/search" })),
    robots: { index: false, follow: true },
  };
}

export default function SearchLayout({ children }: { children: ReactNode }) {
  return children;
}
