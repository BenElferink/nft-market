"use client";

import { publicAPI } from "@/lib/public-api";
import { useEffect, useId, useMemo, useRef, useState } from "react";
import Link from "next/link";
import { Search, X, RotateCw } from "lucide-react";
import { mergeSearchHits, searchCatalog, type SearchHit } from "@/lib/catalog-search";
import { useCatalogView } from "@/lib/catalog-view";

export function GlobalSearch({
  className = "relative min-w-0 flex-1 md:max-w-md",
  onNavigate,
  autoFocus = false,
}: {
  className?: string;
  onNavigate?: () => void;
  autoFocus?: boolean;
}) {
  const { listings, collections } = useCatalogView();
  const [query, setQuery] = useState("");
  const [open, setOpen] = useState(false);
  const [remote, setRemote] = useState<SearchHit[]>([]);
  const [remoteQuery, setRemoteQuery] = useState("");
  const [pending, setPending] = useState(false);
  const [failed, setFailed] = useState(false);
  const listId = useId();
  const inputRef = useRef<HTMLInputElement>(null);
  const [active, setActive] = useState(-1);
  const [retry, setRetry] = useState(0);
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
          setActive(-1);
          setRemote(body);
          setRemoteQuery(needle);
          setFailed(false);
        })
        .catch((error: unknown) => {
          if (ac.signal.aborted || (error instanceof DOMException && error.name === "AbortError")) return;
          setActive(-1);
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
  }, [query, retry]);

  useEffect(() => {
    if (!show || active < 0) return;
    document.getElementById(`${listId}-${active}`)?.scrollIntoView?.({ block: "nearest" });
  }, [active, listId, show]);

  return (
    <div ref={rootRef} className={className} onBlur={(event) => {
      if (!event.currentTarget.contains(event.relatedTarget as Node | null)) { setOpen(false); setActive(-1); }
    }}>
      <div className="relative">
        <Search
          className="pointer-events-none absolute z-10 left-3.5 top-1/2 h-4 w-4 -translate-y-1/2 text-foreground"
          aria-hidden="true"
        />

        <input
          ref={inputRef}
          autoFocus={autoFocus}
          type="search"
          role="combobox"
          aria-autocomplete="list"
          aria-haspopup="listbox"
          aria-expanded={show}
          aria-controls={show ? listId : undefined}
          aria-activedescendant={show && active >= 0 && hits[active] ? `${listId}-${active}` : undefined}
          data-testid="global-search"
          className="search-field pl-10 pr-11"
          placeholder="Search collections and assets"
          value={query}
          onChange={(event) => {
            setActive(-1);
            setQuery(event.target.value);
            setOpen(true);
          }}
          onFocus={() => setOpen(true)}
          onKeyDown={(event) => {
            if (event.key === "Escape") {
              setOpen(false);
              setActive(-1);
            } else if (event.key === "ArrowDown" || event.key === "ArrowUp") {
              event.preventDefault();
              setOpen(true);
              if (hits.length) setActive((index) => index < 0 ? event.key === "ArrowDown" ? 0 : hits.length - 1 : (index + (event.key === "ArrowDown" ? 1 : -1) + hits.length) % hits.length);
            } else if (show && (event.key === "Home" || event.key === "End") && active >= 0) {
              event.preventDefault();
              setActive(event.key === "Home" ? 0 : hits.length - 1);
            } else if (show && event.key === "Enter" && active >= 0) {
              event.preventDefault();
              document.getElementById(`${listId}-${active}`)?.click();
            }
          }}
          aria-label="Search collections and assets"
          autoComplete="off"
        />
        {query ? <button type="button" aria-label="Clear search" className="absolute right-1 top-1/2 z-10 flex h-9 w-9 -translate-y-1/2 items-center justify-center rounded-full text-muted hover:text-foreground" onClick={() => {
          setQuery(""); setOpen(false); setActive(-1); inputRef.current?.focus();
        }}><X className="h-4 w-4" aria-hidden="true" /></button> : null}
      </div>
      <span role="status" aria-live="polite" className="sr-only">{show ? waiting ? "Searching…" : failed ? "Search failed. Retry available." : `${hits.length} search results available. Use up and down arrows to explore.` : ""}</span>
      {show ? (
        <div
          data-testid="global-search-results"
          className="animate-pop absolute z-[70] mt-2 max-h-[min(28rem,60dvh)] w-full overflow-y-auto rounded-2xl border border-border bg-[var(--glass-strong)] py-1 shadow-lg"
        >
          {waiting ? (
            <p className="px-4 py-3 text-sm text-muted">Searching…</p>
          ) : null}
          {failed && !waiting ? (
            <div className="flex items-center justify-between gap-3 px-4 py-3 text-sm"><p className="text-danger">Search failed.</p><button type="button" className="btn-ghost inline-flex items-center gap-1.5 px-3 py-2" onClick={() => { setPending(true); setRetry((value) => value + 1); }}><RotateCw className="h-4 w-4" aria-hidden="true" />Retry</button></div>
          ) : null}
          {!waiting && !failed && hits.length === 0 ? <p className="px-4 py-3 text-sm text-muted">No matches. Try a collection name or asset ID.</p> : null}
          <ul id={listId} role="listbox" aria-label="Search results">
          {hits.map((hit, index) => (
              <li role="none" key={`${hit.kind}:${hit.href}`}>
                <Link
                  id={`${listId}-${index}`}
                  role="option"
                  aria-selected={active === index}
                  tabIndex={-1}
                  href={hit.href}
                  className={`flex items-center justify-between gap-3 px-4 py-3 text-sm hover:bg-background/50 ${active === index ? "bg-background/70" : ""}`}
                  onMouseMove={() => setActive(index)}
                  onClick={() => {
                    setOpen(false);
                    setQuery("");
                    onNavigate?.();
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
        </div>
      ) : null}
    </div>
  );
}
