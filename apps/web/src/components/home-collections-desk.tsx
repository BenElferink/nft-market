"use client";

import Link from "next/link";
import { useState } from "react";
import { collectionMediaLocked, collectionMediaRef, collectionPath, matchesChain } from "@aggro/types";
import { compactNumber } from "@aggro/tx";
import type { RankedCollection, SaleRangeDays } from "@/lib/catalog-types";
import { NftMedia } from "@/components/nft-media";
import { ChainFilter, useChainFilter } from "@/components/chain-filter";
import { CollectionQuotes } from "@/components/collection-quotes";
import { ChainBadge } from "@/components/venue-badge";

const RANGES = [
  { days: 1, label: "24h" },
  { days: 7, label: "7d" },
  { days: 30, label: "30d" },
] as const;

function rangePhrase(days: (typeof RANGES)[number]["days"]): string {
  if (days === 1) return "the last 24 hours";
  if (days === 7) return "the last 7 days";
  return "the last 30 days";
}

export function HomeCollectionsDesk({
  windows,
  mintImages = {},
}: {
  windows: Record<SaleRangeDays, RankedCollection[]>;
  mintImages?: Record<string, string>;
}) {
  const [range, setRange] = useState<SaleRangeDays>(1);
  const [chain, setChain] = useChainFilter();
  const rows = windows[range].filter((row) => matchesChain(row.collection.chain, chain));

  return (
    <section data-testid="collection-discovery" className="space-y-4">
      <div className="flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
        <div className="min-w-0">
          <div className="flex items-end justify-between gap-3 sm:justify-start">
            <h2 className="text-xl font-semibold tracking-tight">Top collections</h2>
            <Link href="/collections" className="text-sm text-muted hover:text-foreground sm:hidden">
              All
            </Link>
          </div>
          <p className="mt-1 max-w-lg text-sm text-muted">
            Top 10 by volume in {rangePhrase(range)}.
          </p>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <ChainFilter value={chain} onChange={setChain} />
          <div className="seg" role="radiogroup" aria-label="Collection volume range">
            {RANGES.map((item) => (
              <button
                key={item.days}
                type="button"
                role="radio"
                aria-checked={range === item.days}
                data-active={range === item.days}
                onClick={() => setRange(item.days)}
              >
                {item.label}
              </button>
            ))}
          </div>
          <Link href="/collections" className="hidden text-sm text-muted hover:text-foreground sm:inline">
            All
          </Link>
        </div>
      </div>

      {rows.length === 0 ? (
        <p className="text-sm text-muted">No collections sold in this range.</p>
      ) : (
        <ol data-testid="home-collections-list" className="glass divide-y divide-border overflow-hidden rounded-2xl">
          {rows.map((row, index) => (
            <li key={row.collection.policyId}>
              <Link
                href={collectionPath(row.collection.policyId, row.collection.chain)}
                data-testid="collection-row"
                className="flex items-center gap-3 px-4 py-3 transition-colors hover:bg-background/40"
              >
                <span
                  className={`w-6 shrink-0 text-xs tabular ${
                    index === 0 ? "text-accent" : index === 1 ? "text-cardano" : "text-muted"
                  }`}
                >
                  {index + 1}
                </span>
                <span className="relative h-10 w-10 shrink-0 overflow-hidden rounded-lg">
                  <NftMedia
                    seed={row.collection.policyId}
                    name={`${row.collection.title} logo`}
                    image={collectionMediaRef(row.collection.logo, mintImages[row.collection.policyId], {
                      mediaOwnerSet: collectionMediaLocked(row.collection),
                    })}
                    kind="logo"
                  />
                </span>
                <span className="min-w-0 flex-1">
                  <span className="block min-w-0 truncate text-sm font-medium">{row.collection.title}</span>
                  <span className="text-[11px] uppercase tracking-[0.12em] text-muted">
                    {compactNumber(row.salesCount)} {row.salesCount === 1 ? "sale" : "sales"}
                  </span>
                </span>
                <span className="flex shrink-0 items-center gap-2">
                  {chain ? null : <ChainBadge chain={row.collection.chain} />}
                  <span className="w-[min(100%,18rem)]">
                    <CollectionQuotes
                      collection={row.collection}
                      volumeLovelace={row.volumeLovelace}
                      showRoyalty={false}
                    />
                  </span>
                </span>
              </Link>
            </li>
          ))}
        </ol>
      )}
    </section>
  );
}
