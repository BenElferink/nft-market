"use client";

import type { ReactNode } from "react";
import { HomeFeedFiltersProvider, type FeedRange } from "@/components/home-feed-filters";

export function HomePageFeeds({ children, initialRange }: { children: ReactNode; initialRange?: FeedRange }) {
  return <HomeFeedFiltersProvider initialRange={initialRange}>{children}</HomeFeedFiltersProvider>;
}
