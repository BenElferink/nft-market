"use client";

import { useEffect, useState } from "react";
import type { Listing } from "@aggro/types";
import { ListingExplorer } from "@/components/catalog-desks";

export function HomeLiveListings() {
  const [listings, setListings] = useState<Listing[] | null>(null);
  const [error, setError] = useState(false);

  useEffect(() => {
    let cancelled = false;
    fetch("/api/listings")
      .then((res) => {
        if (!res.ok) throw new Error("listings fetch failed");
        return res.json() as Promise<Listing[]>;
      })
      .then((rows) => {
        if (!cancelled) setListings(rows);
      })
      .catch(() => {
        if (!cancelled) setError(true);
      });
    return () => {
      cancelled = true;
    };
  }, []);

  if (error) {
    return (
      <section>
        <p className="text-sm text-muted">Live listings are temporarily unavailable.</p>
      </section>
    );
  }

  if (listings === null) {
    return (
      <section aria-busy="true" aria-label="Loading live listings">
        <div className="mb-4 h-7 w-40 animate-pulse rounded bg-muted/40" />
        <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3 xl:grid-cols-5">
          {Array.from({ length: 10 }, (_, i) => (
            <div key={i} className="aspect-[3/4] animate-pulse rounded-xl bg-muted/30" />
          ))}
        </div>
      </section>
    );
  }

  return (
    <section>
      <ListingExplorer
        listings={listings}
        showMigrate
        tools={false}
        title="Live listings"
        columns={{ min: 2, mid: 3, max: 5 }}
        height="42rem"
      />
    </section>
  );
}
