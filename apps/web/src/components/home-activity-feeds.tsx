"use client";

import type { Sale } from "@aggro/types";
import { HomeLiveListings } from "@/components/home-live-listings";
import { HomeRecentSales } from "@/components/home-recent-sales";
import styles from "./market-feed.module.css";

export function HomeActivityFeeds({
  sales,
  asOf,
}: {
  sales: Sale[];
  asOf: number;
}) {
  return (
    <div className={styles.feeds} data-testid="home-activity-feeds">
      <HomeLiveListings />
      <HomeRecentSales sales={sales} asOf={asOf} />
    </div>
  );
}
