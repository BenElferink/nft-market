import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { useCallback } from "react";
import { renderToString } from "react-dom/server";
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

describe("WindowFeed restoration", () => {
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
