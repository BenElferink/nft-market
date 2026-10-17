import type { ReactNode } from "react";
import { pageMetadata } from "@/lib/site";

export async function generateMetadata() {
  return {
    ...(await pageMetadata({ title: "Discounts", path: "/discounts" })),
    robots: { index: false, follow: true },
  };
}

export default function DiscountsLayout({ children }: { children: ReactNode }) {
  return children;
}
