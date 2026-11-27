import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { useCallback } from "react";
import { renderToString } from "react-dom/server";
import { hydrateRoot } from "react-dom/client";
import { WindowFeed } from "./window-feed";
import { useFeedPages } from "@/lib/use-feed-pages";
import { resetScrollRestoreForTests } from "@/lib/scroll-restore";
import type { CursorPage } from "@/lib/feed-page";

type Item = { id: string };
const PAGE = 8;
const page = (n: number, last: number): CursorPage<Item> => ({
  items: Array.from({ length: PAGE }, (_, i) => ({ id: `i${n * PAGE + i}` })),
  nextCursor: n + 1 >= last ? null : `p${n + 1}`,
});

function Harness({ pages = 3, fail = () => false, checkpoint = 1, empty = false }: { pages?: number; fail?: (cursor?: string) => boolean; checkpoint?: number; empty?: boolean }) {
  const loadPage = useCallback(async (cursor: string | undefined) => {
    if (fail(cursor)) throw new Error("outage");
    return empty ? { items: [], nextCursor: null } : page(cursor ? Number(cursor.slice(1)) : 0, pages);
  }, [pages, fail, empty]);
  const feed = useFeedPages<Item>({ queryKey: "t", loadPage, getKey: item => item.id, label: "Activity", pagesPerCheckpoint: checkpoint, minLoadIntervalMs: 1 });
  return <WindowFeed feed={feed} label="Test feed" restoreKey="/test" renderItem={item => <a href={`#${item.id}`}>{item.id}</a>} empty={<p>Nothing here.</p>} />;
}
const flush = () => act(async () => { await new Promise(resolve => setTimeout(resolve, 20)); });

beforeEach(() => { sessionStorage.clear(); resetScrollRestoreForTests(); });
afterEach(() => { cleanup(); vi.restoreAllMocks(); });

function Seeded() {
  const loadPage = useCallback(async () => page(1, 3), []);
  const feed = useFeedPages<Item>({ queryKey: "seeded", loadPage, getKey: item => item.id, label: "Activity", initialPage: page(0, 3) });
  return <WindowFeed feed={feed} label="Seeded feed" restoreKey="/seeded" renderItem={item => <a href={`#${item.id}`}>{item.id}</a>} />;
}

describe("WindowFeed", () => {
  it("renders the first rows on the server, before any script runs", () => {
    const html = renderToString(<Seeded />);
    expect(html).toContain('role="feed"');
    expect(html).toContain('href="#i0"');
    expect(html).not.toContain("Loading activity");
  });

  it("shows loading skeletons, then a labelled feed of articles with positions", async () => {
    render(<Harness />);
    expect(screen.getByRole("status", { name: "Loading activity" })).toBeInTheDocument();
    await flush();
    const feed = screen.getByRole("feed", { name: "Test feed" });
    const articles = within(feed).getAllByRole("article");
    expect(articles.length).toBeGreaterThan(0);
    expect(articles[0]).toHaveAttribute("aria-posinset", "1");
    expect(articles[0]).toHaveAttribute("aria-setsize", "-1");
  });

  it("offers a skip link that lands after the list", async () => {
    render(<Harness />);
    await flush();
    const skip = screen.getByRole("link", { name: "Skip past list" });
    const target = document.getElementById(skip.getAttribute("href")!.slice(1));
    expect(target).not.toBeNull();
    expect(target!.compareDocumentPosition(screen.getByRole("feed")) & Node.DOCUMENT_POSITION_PRECEDING).toBeTruthy();
  });

  it("stops at a checkpoint with a Load more button, then continues and ends", async () => {
    render(<Harness pages={3} checkpoint={1} />);
    await flush();
    await flush();
    const more = await screen.findByRole("button", { name: "Load more activity" });
    fireEvent.click(more);
    await flush();
    await flush();
    expect(await screen.findByText(/reached the end of recorded activity/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Load more/ })).not.toBeInTheDocument();
  });

  it("keeps loaded rows on an append error and retries", async () => {
    let broken = true;
    const fail = (cursor?: string) => cursor !== undefined && broken;
    render(<Harness fail={fail} />);
    await flush();
    await flush();
    expect(await screen.findByRole("alert")).toHaveTextContent("More activity could not be loaded.");
    expect(screen.getAllByRole("article").length).toBeGreaterThan(0);
    broken = false;
    fireEvent.click(screen.getByRole("button", { name: "Retry" }));
    await flush();
    await flush();
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });

  it("renders the empty state without an alert", async () => {
    render(<Harness empty />);
    await flush();
    expect(screen.getByText("Nothing here.")).toBeInTheDocument();
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    expect(screen.queryByRole("feed")).not.toBeInTheDocument();
  });
});

describe("WindowFeed hydration", () => {
  it("hydrates the server's rows without a mismatch when the browser has already scrolled", async () => {
    const html = renderToString(<Seeded />);
    expect(html).toContain('href="#i0"');
    const host = document.createElement("div");
    host.innerHTML = html;
    document.body.append(host);
    Object.defineProperty(window, "scrollY", { configurable: true, value: 3000 });
    const errors: unknown[] = [];
    const logged = vi.spyOn(console, "error").mockImplementation(() => {});
    let root!: ReturnType<typeof hydrateRoot>;
    await act(async () => { root = hydrateRoot(host, <Seeded />, { onRecoverableError: error => errors.push(error) }); });
    expect(errors).toEqual([]);
    expect(logged).not.toHaveBeenCalled();
    expect(within(host).getByRole("feed", { name: "Seeded feed" })).toBeInTheDocument();
    await act(async () => { root.unmount(); });
    host.remove();
    Reflect.deleteProperty(window, "scrollY");
  });
});

describe("WindowFeed restoration", () => {
  const savedFeed = (anchor?: { key: string; cols: number; offset: number }) => {
    const snapshot = { version: 1 as const, queryKey: "t", pages: [{ cursor: null, keys: ["i0", "i1", "i2", "i3", "i4", "i5", "i6", "i7"] }], nextCursor: null, endReason: "exhausted" as const, autoLoaded: 0 };
    return JSON.stringify({ version: 1, key: "/test", scrollY: 1200, ...(anchor ? { anchor } : {}), snapshot, savedAt: Date.now() });
  };
  function Mount() {
    const loadPage = useCallback(async () => page(0, 1), []);
    const feed = useFeedPages<Item>({ queryKey: "t", loadPage, getKey: item => item.id, label: "Activity", initialPage: page(0, 1) });
    return <WindowFeed feed={feed} label="Test feed" restoreKey="/test" renderItem={item => <a href={`#${item.id}`}>{item.id}</a>} />;
  }

  it("keeps the saved anchor when a restored mount is replaced before the reader scrolls", async () => {
    const anchor = { key: "i3", cols: 2, offset: 40 };
    sessionStorage.setItem("aggro:feed:/test", savedFeed(anchor));
    window.dispatchEvent(new PopStateEvent("popstate"));
    vi.spyOn(window, "scrollTo").mockImplementation(() => {});
    const view = render(<Mount />);
    await flush();
    view.unmount();
    const stored = JSON.parse(sessionStorage.getItem("aggro:feed:/test")!);
    expect(stored.scrollY).toBe(1200);
    expect(stored.anchor).toEqual(anchor);
  });

  it("does not restore on a fresh visit, and clears what an earlier visit saved", async () => {
    sessionStorage.setItem("aggro:feed:/test", savedFeed());
    const scrollTo = vi.spyOn(window, "scrollTo").mockImplementation(() => {});
    render(<Mount />);
    await flush();
    expect(sessionStorage.getItem("aggro:feed:/test")).toBeNull();
    expect(scrollTo).not.toHaveBeenCalledWith(0, 1200);
    expect(screen.getByTestId("window-feed")).toHaveAttribute("data-total", String(PAGE));
  });

  it("does not restore for a popstate older than the traversal window", async () => {
    sessionStorage.setItem("aggro:feed:/test", savedFeed());
    window.dispatchEvent(new PopStateEvent("popstate"));
    const now = Date.now();
    vi.spyOn(Date, "now").mockReturnValue(now + 5000);
    const scrollTo = vi.spyOn(window, "scrollTo").mockImplementation(() => {});
    render(<Mount />);
    await flush();
    expect(sessionStorage.getItem("aggro:feed:/test")).toBeNull();
    expect(scrollTo).not.toHaveBeenCalledWith(0, 1200);
  });

  it("leaves the saved position alone when a mount is replaced before it has settled", async () => {
    const snapshot = { version: 1 as const, queryKey: "t", pages: [{ cursor: null, keys: ["i0", "i1"] }], nextCursor: null, endReason: "exhausted" as const, autoLoaded: 0 };
    const saved = JSON.stringify({ version: 1, key: "/test", scrollY: 900, snapshot, savedAt: Date.now() });
    sessionStorage.setItem("aggro:feed:/test", saved);
    function Boundary() {
      const loadPage = useCallback(async () => page(0, 1), []);
      const feed = useFeedPages<Item>({ queryKey: "t", loadPage, getKey: item => item.id, label: "Activity", initialPage: page(0, 1) });
      return <WindowFeed feed={feed} label="Test feed" restoreKey="/test" renderItem={item => <a href={`#${item.id}`}>{item.id}</a>} />;
    }
    const first = render(<Boundary />);
    first.unmount();
    expect(sessionStorage.getItem("aggro:feed:/test")).toBe(saved);
  });

  it("restores when the router mounts the page inside its popstate handler, before the traversal is recorded", async () => {
    const keys = Array.from({ length: 2 * PAGE }, (_, i) => `i${i}`);
    const snapshot = { version: 1 as const, queryKey: "t", pages: [0, 1].map(n => ({ cursor: n === 0 ? null : `p${n}`, keys: keys.slice(n * PAGE, (n + 1) * PAGE) })), nextCursor: null, endReason: "exhausted" as const, autoLoaded: 1 };
    sessionStorage.setItem("aggro:feed:/test", JSON.stringify({ version: 1, key: "/test", scrollY: 1200, snapshot, savedAt: Date.now() }));
    const scrollTo = vi.spyOn(window, "scrollTo").mockImplementation(() => {});
    function Back() {
      const loadPage = useCallback(async (cursor: string | undefined) => page(cursor ? Number(cursor.slice(1)) : 0, 2), []);
      const feed = useFeedPages<Item>({ queryKey: "t", loadPage, getKey: item => item.id, label: "Activity", initialPage: page(0, 2) });
      return <WindowFeed feed={feed} label="Test feed" restoreKey="/test" renderItem={item => <a href={`#${item.id}`}>{item.id}</a>} />;
    }
    render(<Back />);
    // The traversal is only recorded after the page has mounted.
    window.dispatchEvent(new PopStateEvent("popstate"));
    await flush();
    expect(screen.getByTestId("window-feed")).toHaveAttribute("data-total", String(2 * PAGE));
    expect(scrollTo).toHaveBeenCalledWith(0, 1200);
  });

  it("restores the saved position on a desktop-width layout, where the column count is not the first render's", async () => {
    const realMatchMedia = window.matchMedia;
    window.matchMedia = ((query: string) => ({ matches: query.includes("1024") || query.includes("640"), media: query, onchange: null, addListener: () => {}, removeListener: () => {}, addEventListener: () => {}, removeEventListener: () => {}, dispatchEvent: () => false })) as typeof window.matchMedia;
    const keys = Array.from({ length: 3 * PAGE }, (_, i) => `i${i}`);
    const snapshot = { version: 1 as const, queryKey: "t", pages: [0, 1, 2].map(n => ({ cursor: n === 0 ? null : `p${n}`, keys: keys.slice(n * PAGE, (n + 1) * PAGE) })), nextCursor: null, endReason: "exhausted" as const, autoLoaded: 2 };
    sessionStorage.setItem("aggro:feed:/test", JSON.stringify({ version: 1, key: "/test", scrollY: 3000, snapshot, savedAt: Date.now() }));
    window.dispatchEvent(new PopStateEvent("popstate"));
    const scrollTo = vi.spyOn(window, "scrollTo").mockImplementation(() => {});
    function Back() {
      const loadPage = useCallback(async (cursor: string | undefined) => page(cursor ? Number(cursor.slice(1)) : 0, 3), []);
      const feed = useFeedPages<Item>({ queryKey: "t", loadPage, getKey: item => item.id, label: "Activity", initialPage: page(0, 3) });
      return <WindowFeed feed={feed} label="Test feed" restoreKey="/test" renderItem={item => <a href={`#${item.id}`}>{item.id}</a>} />;
    }
    try {
      render(<Back />);
      await flush();
      expect(screen.getByTestId("window-feed")).toHaveAttribute("data-total", String(3 * PAGE));
      expect(scrollTo).toHaveBeenCalledWith(0, 3000);
    } finally {
      window.matchMedia = realMatchMedia;
    }
  });


  it("retries restoration when the filter key changes while the traversal window is open", async () => {
    const snapshot = { version: 1 as const, queryKey: "b", pages: [{ cursor: null, keys: ["i0", "i1"] }], nextCursor: null, endReason: "exhausted" as const, autoLoaded: 0 };
    sessionStorage.setItem("aggro:feed:/b", JSON.stringify({ version: 1, key: "/b", scrollY: 0, snapshot, savedAt: Date.now() }));
    window.dispatchEvent(new PopStateEvent("popstate"));
    function Swap({ k }: { k: string }) {
      const loadPage = useCallback(async () => new Promise<CursorPage<Item>>(() => {}), []);
      const feed = useFeedPages<Item>({ queryKey: k, loadPage, getKey: item => item.id });
      return <WindowFeed feed={feed} label="Test feed" restoreKey={`/${k}`} renderItem={item => <span>{item.id}</span>} />;
    }
    const view = render(<Swap k="a" />);
    expect(screen.queryByRole("feed")).not.toBeInTheDocument();
    view.rerender(<Swap k="b" />);
    await flush();
    expect(screen.getByRole("feed")).toBeInTheDocument();
  });
});

describe("WindowFeed row positions", () => {
  const heights = new Map<number, number>();
  const rows = () => Array.from(screen.getByRole("feed").querySelectorAll<HTMLElement>("[data-index]"));
  const top = (row: HTMLElement) => Number(/translateY\((-?[\d.]+)px\)/.exec(row.style.transform)![1]);
  /** Each mounted row starts where the row above ends. */
  const expectNoOverlap = () => {
    const mounted = rows();
    expect(mounted.length).toBeGreaterThan(2);
    for (let i = 1; i < mounted.length; i++) expect(top(mounted[i]) - top(mounted[i - 1])).toBe(heights.get(i - 1));
  };
  let observers: { callback: ResizeObserverCallback; targets: Set<Element> }[] = [];

  beforeEach(() => {
    // An earlier hydration test deletes jsdom's own scrollY.
    Object.defineProperty(window, "scrollY", { configurable: true, writable: true, value: 0 });
    heights.clear();
    [571, 500, 500, 500].forEach((height, row) => heights.set(row, height));
    observers = [];
    vi.stubGlobal("ResizeObserver", class {
      private entry: (typeof observers)[number];
      constructor(callback: ResizeObserverCallback) { this.entry = { callback, targets: new Set() }; observers.push(this.entry); }
      observe(target: Element) { this.entry.targets.add(target); }
      unobserve(target: Element) { this.entry.targets.delete(target); }
      disconnect() { this.entry.targets.clear(); }
    });
    vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockImplementation(function (this: HTMLElement) {
      const index = this.getAttribute("data-index");
      return { top: 0, height: index === null ? 0 : heights.get(Number(index)) ?? 500 } as DOMRect;
    });
  });
  afterEach(() => { vi.unstubAllGlobals(); });

  it("keeps a measured row's height when the estimate for unmeasured rows changes", async () => {
    render(<Harness pages={3} checkpoint={1} />);
    await flush();
    await flush();
    expectNoOverlap();
    // Scrolling records the page's average height, which becomes the estimate; loading more rebuilds the layout.
    fireEvent.scroll(window);
    await act(async () => { await new Promise(resolve => setTimeout(resolve, 200)); });
    fireEvent.click(screen.getByRole("button", { name: "Load more activity" }));
    await flush();
    await flush();
    expectNoOverlap();
  });

  it("moves the rows below when a row's height changes after first render", async () => {
    render(<Harness pages={1} />);
    await flush();
    expectNoOverlap();
    const row = rows()[1];
    heights.set(1, 640);
    await act(async () => {
      for (const { callback, targets } of observers) if (targets.has(row)) {
        callback([{ target: row, borderBoxSize: [{ blockSize: 640, inlineSize: 800 }] } as unknown as ResizeObserverEntry], {} as ResizeObserver);
      }
    });
    expectNoOverlap();
  });
});
