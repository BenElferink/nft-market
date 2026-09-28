import type { ReactNode } from "react";
import { pageMetadata } from "@/lib/site";

export async function generateMetadata() {
  return {
    ...(await pageMetadata({ title: "Favorites", path: "/favorites" })),
    robots: { index: false, follow: true },
  };
}

export default function FavoritesLayout({ children }: { children: ReactNode }) {
  return children;
}
