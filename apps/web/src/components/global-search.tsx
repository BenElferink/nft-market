"use client";

import { Button, IconButton } from "@/components/ui/button";
import { publicAPI } from "@/lib/public-api";
import { useEffect, useId, useLayoutEffect, useMemo, useRef, useState } from "react";
import { createPortal } from "react-dom";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { SearchThumb } from "@/components/search-thumb";
import { ArrowRight, Search, X, RotateCw } from "lucide-react";
import { SEARCH_DROPDOWN_LIMIT, mergeSearchHits, searchCatalog, type SearchHit } from "@/lib/catalog-search";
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
  const router = useRouter();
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
  const resultsRef = useRef<HTMLDivElement>(null);
  const fieldRef = useRef<HTMLDivElement>(null);
  // The header paints its own backdrop blur, which would hide the page from a nested blurred panel. Outside a
  // dialog the results are portalled to <body> and anchored under the field so the shared glass recipe applies.
  const [anchor, setAnchor] = useState<{ top: number; left: number; width: number } | null>(null);
  const local = useMemo(
    () => searchCatalog({ listings, collections }, query, SEARCH_DROPDOWN_LIMIT),
    [listings, collections, query],
  );
  const hits = mergeSearchHits(remoteQuery === query.trim() ? remote : [], local);
  const show = open && query.trim().length > 0;
  const waiting = pending || remoteQuery !== query.trim();
  // The last option opens the full results page; it sits after every hit.
  const allIndex = hits.length;
  const optionCount = hits.length + (show && !waiting && !failed && hits.length > 0 ? 1 : 0);
  const resultsHref = `/search?q=${encodeURIComponent(query.trim())}`;
  const seeAll = () => {
    setOpen(false);
    setActive(-1);
    onNavigate?.();
    router.push(resultsHref);
  };

  useLayoutEffect(() => {
    if (!show || !fieldRef.current || rootRef.current?.closest('[role="dialog"]')) { setAnchor(null); return; }
    const place = () => {
      const rect = fieldRef.current?.getBoundingClientRect();
      if (rect) setAnchor({ top: rect.bottom + 8, left: rect.left, width: rect.width });
    };
    place();
    window.addEventListener("resize", place);
    window.addEventListener("scroll", place, true);
    return () => {
      window.removeEventListener("resize", place);
      window.removeEventListener("scroll", place, true);
    };
  }, [show]);

  useEffect(() => {
    const onDoc = (event: MouseEvent) => {
      const target = event.target as Node;
      if (!rootRef.current?.contains(target) && !resultsRef.current?.contains(target)) setOpen(false);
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
      void publicAPI.search({ query: { q: needle, limit: SEARCH_DROPDOWN_LIMIT }, signal: ac.signal })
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

  const panel = show ? (
        <div
          ref={resultsRef}
          data-testid="global-search-results"
          className={`animate-pop ${anchor ? "fixed z-[70]" : "absolute z-[70] mt-2 w-full"} max-h-[min(28rem,60dvh)] overflow-y-auto glass-strong rounded-[20px] border border-border py-1 shadow-lg`}
          style={anchor ? { top: anchor.top, left: anchor.left, width: anchor.width } : undefined}
        >
          {waiting ? (
            <p className="px-4 py-3 text-sm text-muted">Searching…</p>
          ) : null}
          {failed && !waiting ? (
            <div className="flex items-center justify-between gap-3 px-4 py-3 text-sm"><p className="text-danger">Search failed.</p><Button size="small" className="inline-flex items-center gap-1.5" onClick={() => { setPending(true); setRetry((value) => value + 1); }}><RotateCw className="h-4 w-4" aria-hidden="true" />Retry</Button></div>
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
                  className={`flex min-h-12 items-center gap-3 px-4 py-2 text-sm hover:bg-background/50 ${active === index ? "bg-background/70" : ""}`}
                  onMouseMove={() => setActive(index)}
                  onClick={() => {
                    setOpen(false);
                    setQuery("");
                    onNavigate?.();
                  }}
                >
                  <SearchThumb unit={hit.unit} round={hit.kind === "collection"} />
                  <span className="min-w-0 flex-1 truncate">{hit.title}</span>
                  <span className="shrink-0 text-[11px] uppercase tracking-[0.12em] text-muted">
                    {hit.kind === "collection" ? "Collection" : "Asset"}
                  </span>
                </Link>
              </li>
            ))}
            {optionCount > hits.length ? (
              <li role="none">
                <Link
                  id={`${listId}-${allIndex}`}
                  role="option"
                  aria-selected={active === allIndex}
                  tabIndex={-1}
                  href={resultsHref}
                  data-testid="global-search-see-all"
                  className={`flex min-h-12 items-center justify-between gap-3 border-t border-border px-4 py-3 text-sm font-medium hover:bg-background/50 ${active === allIndex ? "bg-background/70" : ""}`}
                  onMouseMove={() => setActive(allIndex)}
                  onClick={(event) => { event.preventDefault(); seeAll(); }}
                >
                  <span className="truncate">See all results for “{query.trim()}”</span>
                  <ArrowRight className="h-4 w-4 shrink-0" aria-hidden="true" />
                </Link>
              </li>
            ) : null}
          </ul>
        </div>
  ) : null;

  return (
    <div ref={rootRef} className={className} onBlur={(event) => {
      const next = event.relatedTarget as Node | null;
      if (!event.currentTarget.contains(next) && !resultsRef.current?.contains(next)) { setOpen(false); setActive(-1); }
    }}>
      <div ref={fieldRef} className="relative">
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
          aria-activedescendant={show && active >= 0 && active < optionCount ? `${listId}-${active}` : undefined}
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
              if (optionCount) setActive((index) => index < 0 ? event.key === "ArrowDown" ? 0 : optionCount - 1 : (index + (event.key === "ArrowDown" ? 1 : -1) + optionCount) % optionCount);
            } else if (show && (event.key === "Home" || event.key === "End") && active >= 0) {
              event.preventDefault();
              setActive(event.key === "Home" ? 0 : optionCount - 1);
            } else if (show && event.key === "Enter") {
              event.preventDefault();
              if (active >= 0) document.getElementById(`${listId}-${active}`)?.click();
              else if (query.trim()) seeAll();
            }
          }}
          aria-label="Search collections and assets"
          autoComplete="off"
        />
        {query ? <IconButton label="Clear search" size="small" className="absolute right-2 top-1/2 z-10 -translate-y-1/2 text-muted hover:text-foreground" onClick={() => {
          setQuery(""); setOpen(false); setActive(-1); inputRef.current?.focus();
        }}><X className="h-3.5 w-3.5" aria-hidden="true" /></IconButton> : null}
      </div>
      <span role="status" aria-live="polite" className="sr-only">{show ? waiting ? "Searching…" : failed ? "Search failed. Retry available." : `${hits.length} search results available. Use up and down arrows to explore, or press Enter to see all results.` : ""}</span>
      {anchor && panel ? createPortal(panel, document.body) : panel}
    </div>
  );
}
