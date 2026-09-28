"use client";

import type { ReactNode } from "react";
import { HomeFeedFiltersProvider } from "@/components/home-feed-filters";

export function HomePageFeeds({ children }: { children: ReactNode }) {
  return <HomeFeedFiltersProvider>{children}</HomeFeedFiltersProvider>;
}
