"use client";

import Link from "next/link";
import { useSearchParams } from "next/navigation";
import { useCallback, useEffect, useRef, useState } from "react";
import { RotateCw } from "lucide-react";
import { Button } from "@/components/ui/button";
import { PageIntro } from "@/components/page-intro";
import { PageShell } from "@/components/page-shell";
import { SearchThumb } from "@/components/search-thumb";
import { publicAPI } from "@/lib/public-api";
import type { SearchHit } from "@/lib/catalog-search";

const PAGE = 24;
/** The API serves offsets up to 960 (40 pages of 24); past that there is nothing more to ask for. */
const MAX_OFFSET = 960;
type Kind = "collection" | "asset";

function useKindPages(query: string, kind: Kind) {
  const [hits, setHits] = useState<SearchHit[]>([]);
  const [done, setDone] = useState(false);
  const [state, setState] = useState<"idle" | "loading" | "failed">("loading");
  // The API drops the asset half of a search that outlives its budget and says so
  // in a header; an empty list is then "too slow", not "no matches".
  const [slow, setSlow] = useState(false);
  const offset = useRef(0);
  const abort = useRef<AbortController | null>(null);

  const load = useCallback(() => {
    abort.current?.abort();
    const ac = new AbortController();
    abort.current = ac;
    let partial = false;
    publicAPI.search({
      query: { q: query, kind, limit: PAGE, offset: offset.current },
      signal: ac.signal,
      onResponse: (response) => { partial = response.headers.get("x-search-partial") === "assets"; },
    })
      .then((body: SearchHit[]) => {
        if (ac.signal.aborted) return;
        if (!Array.isArray(body)) throw new Error("search");
        offset.current += body.length;
        setHits((rows) => {
          const seen = new Set(rows.map((row) => row.href));
          return [...rows, ...body.filter((row) => !seen.has(row.href))];
        });
        setDone(body.length < PAGE || partial || offset.current > MAX_OFFSET);
        setSlow(partial);
        setState("idle");
      })
      .catch((error: unknown) => {
        if (ac.signal.aborted || (error instanceof DOMException && error.name === "AbortError")) return;
        setState("failed");
      });
  }, [query, kind]);

  useEffect(() => {
    load();
    return () => abort.current?.abort();
  }, [query, load]);

  return { hits, done, state, slow, more: () => { setState("loading"); load(); } };
}

function Section({ title, kind, query }: { title: string; kind: Kind; query: string }) {
  const { hits, done, state, slow, more } = useKindPages(query, kind);
  const label = kind === "collection" ? "Collection" : "Asset";
  return (
    <section aria-labelledby={`search-${kind}`} data-testid={`search-section-${kind}`} className="space-y-3">
      <h2 id={`search-${kind}`} className="text-base font-semibold">{title}</h2>
      {hits.length ? (
        <ul className="grid gap-2 sm:grid-cols-2 lg:grid-cols-3">
          {hits.map((hit) => (
            <li key={hit.href}>
              <Link href={hit.href} className="glass flex min-h-14 items-center gap-3 rounded-2xl border border-border px-3 py-2 text-sm hover:bg-background/50" data-testid="search-result">
                <SearchThumb unit={hit.unit} round={kind === "collection"} />
                <span className="min-w-0 flex-1">
                  <span className="block truncate">{hit.title}</span>
                  <span className="block text-[11px] uppercase tracking-[0.12em] text-muted">{label} · {hit.hint}</span>
                </span>
              </Link>
            </li>
          ))}
        </ul>
      ) : null}
      {state === "loading" ? <p role="status" className="text-sm text-muted">Searching…</p> : null}
      {state === "failed" ? (
        <div className="flex items-center gap-3 text-sm"><p className="text-danger">Search failed.</p><Button size="small" className="inline-flex items-center gap-1.5" onClick={more}><RotateCw className="h-4 w-4" aria-hidden="true" />Retry</Button></div>
      ) : null}
      {state === "idle" && slow ? <p role="status" data-testid="search-slow" className="text-sm text-muted">Asset search took too long; try a more specific name.</p> : null}
      {state === "idle" && !hits.length && !slow ? <p className="text-sm text-muted">No {kind === "collection" ? "collections" : "assets"} match.</p> : null}
      {state === "idle" && hits.length && !done ? <Button data-testid={`search-more-${kind}`} onClick={more}>Show more {kind === "collection" ? "collections" : "assets"}</Button> : null}
    </section>
  );
}

export function SearchResultsDesk() {
  const query = (useSearchParams().get("q") ?? "").trim().slice(0, 200);
  return (
    <PageShell>
      <PageIntro title={query ? `Results for “${query}”` : "Search"}>
        Collections and assets, with their images. Use at least three characters.
      </PageIntro>
      {query.length >= 3 ? (
        <>
          <Section key={`c:${query}`} title="Collections" kind="collection" query={query} />
          <Section key={`a:${query}`} title="Assets" kind="asset" query={query} />
        </>
      ) : <p className="text-sm text-muted">Type a collection name or asset ID in the search box.</p>}
    </PageShell>
  );
}
