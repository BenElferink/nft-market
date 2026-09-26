"use client";

import { useEffect, useMemo, useRef, useState } from "react";
import Link from "next/link";
import { searchCatalog } from "@/lib/catalog-search";
import { useCatalogView } from "@/lib/catalog-view";

export function GlobalSearch({
  className = "relative min-w-0 flex-1 md:max-w-md",
}: {
  className?: string;
}) {
  const { listings, collections } = useCatalogView();
  const [query, setQuery] = useState("");
  const [open, setOpen] = useState(false);
  const rootRef = useRef<HTMLDivElement>(null);
  const hits = useMemo(
    () => searchCatalog({ listings, collections }, query),
    [listings, collections, query],
  );
  const show = open && query.trim().length > 0;

  useEffect(() => {
    const onDoc = (event: MouseEvent) => {
      if (!rootRef.current?.contains(event.target as Node)) setOpen(false);
    };
    document.addEventListener("mousedown", onDoc);
    return () => document.removeEventListener("mousedown", onDoc);
  }, []);

  return (
    <div ref={rootRef} className={className}>
      <input
        type="search"
        data-testid="global-search"
        className="search-field"
        placeholder="Search collections and assets"
        value={query}
        onChange={(event) => {
          setQuery(event.target.value);
          setOpen(true);
        }}
        onFocus={() => setOpen(true)}
        onKeyDown={(event) => {
          if (event.key === "Escape") {
            setOpen(false);
            (event.target as HTMLInputElement).blur();
          }
        }}
        aria-label="Search collections and assets"
        autoComplete="off"
      />
      {show ? (
        <ul
          data-testid="global-search-results"
          className="animate-pop absolute z-[70] mt-2 w-full overflow-hidden rounded-2xl border border-border bg-[var(--glass-strong)] py-1 shadow-lg"
        >
          {hits.length === 0 ? (
            <li className="px-4 py-3 text-sm text-muted">No matches.</li>
          ) : (
            hits.map((hit) => (
              <li key={`${hit.kind}:${hit.href}`}>
                <Link
                  href={hit.href}
                  className="flex items-center justify-between gap-3 px-4 py-2 text-sm hover:bg-background/50"
                  onClick={() => {
                    setOpen(false);
                    setQuery("");
                  }}
                >
                  <span className="truncate">{hit.title}</span>
                  <span className="shrink-0 text-[11px] uppercase tracking-[0.12em] text-muted">
                    {hit.kind === "collection" ? "Collection" : "Asset"}
                  </span>
                </Link>
              </li>
            ))
          )}
        </ul>
      ) : null}
    </div>
  );
}
