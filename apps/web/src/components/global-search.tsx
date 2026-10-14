"use client";

import { publicAPI } from "@/lib/public-api";
import { useEffect, useMemo, useRef, useState } from "react";
import Link from "next/link";
import { Search } from "lucide-react";
import { mergeSearchHits, searchCatalog, type SearchHit } from "@/lib/catalog-search";
import { useCatalogView } from "@/lib/catalog-view";

export function GlobalSearch({
  className = "relative min-w-0 flex-1 md:max-w-md",
}: {
  className?: string;
}) {
  const { listings, collections } = useCatalogView();
  const [query, setQuery] = useState("");
  const [open, setOpen] = useState(false);
  const [remote, setRemote] = useState<SearchHit[]>([]);
  const [remoteQuery, setRemoteQuery] = useState("");
  const [pending, setPending] = useState(false);
  const [failed, setFailed] = useState(false);
  const rootRef = useRef<HTMLDivElement>(null);
  const local = useMemo(
    () => searchCatalog({ listings, collections }, query),
    [listings, collections, query],
  );
  const hits = mergeSearchHits(remoteQuery === query.trim() ? remote : [], local);
  const show = open && query.trim().length > 0;
  const waiting = pending || remoteQuery !== query.trim();

  useEffect(() => {
    const onDoc = (event: MouseEvent) => {
      if (!rootRef.current?.contains(event.target as Node)) setOpen(false);
    };
    document.addEventListener("mousedown", onDoc);
    return () => document.removeEventListener("mousedown", onDoc);
  }, []);

  useEffect(() => {
    const needle = query.trim();
    if (!needle) return;
    const ac = new AbortController();
    const timer = window.setTimeout(() => {
      setPending(true);
      setFailed(false);
      void publicAPI.search({ query: { q: needle }, signal: ac.signal })
        .then((body: SearchHit[]) => {
          if (ac.signal.aborted) return;
          if (!Array.isArray(body)) throw new Error("search");
          setRemote(body);
          setRemoteQuery(needle);
          setFailed(false);
        })
        .catch((error: unknown) => {
          if (ac.signal.aborted || (error instanceof DOMException && error.name === "AbortError")) return;
          setRemote([]);
          setRemoteQuery(needle);
          setFailed(true);
        })
        .finally(() => {
          if (!ac.signal.aborted) setPending(false);
        });
    }, 200);
    return () => {
      window.clearTimeout(timer);
      ac.abort();
    };
  }, [query]);

  return (
    <div ref={rootRef} className={className}>
      <div className="relative">
        <Search
          className="pointer-events-none absolute left-3.5 top-1/2 h-4 w-4 -translate-y-1/2"
          style={{ color: "var(--foreground)" }}
          aria-hidden="true"
        />

        <input
          type="search"
          data-testid="global-search"
          className="search-field pl-10"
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
      </div>
      {show ? (
        <ul
          data-testid="global-search-results"
          className="animate-pop absolute z-[70] mt-2 w-full overflow-hidden rounded-2xl border border-border bg-[var(--glass-strong)] py-1 shadow-lg"
        >
          {waiting ? (
            <li className="px-4 py-3 text-sm text-muted">Searching…</li>
          ) : null}
          {failed && !waiting ? (
            <li className="px-4 py-3 text-sm text-danger">Search failed.</li>
          ) : null}
          {!waiting && !failed && hits.length === 0 ? <li className="px-4 py-3 text-sm text-muted">No matches.</li> : null}
          {hits.map((hit) => (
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
            ))}
        </ul>
      ) : null}
    </div>
  );
}
