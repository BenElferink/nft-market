import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { SearchResultsDesk } from "./search-results-desk";

let params = new URLSearchParams("q=spacebud");
vi.mock("next/navigation", () => ({ useSearchParams: () => params }));

afterEach(() => { cleanup(); vi.unstubAllGlobals(); params = new URLSearchParams("q=spacebud"); });

const unitOf = (n: number) => `${"a".repeat(56)}${n.toString(16).padStart(4, "0")}`;
const asset = (n: number) => ({ kind: "asset", title: `Bud #${n}`, href: `/asset/cardano/${unitOf(n)}`, hint: String(n), unit: unitOf(n) });
const json = (body: unknown) => new Response(JSON.stringify(body), { headers: { "content-type": "application/json" } });

describe("SearchResultsDesk", () => {
  it("separates collections from assets, shows images and pages assets with an offset", async () => {
    const fetchMock = vi.fn(async (url: string) => {
      const u = new URL(String(url));
      if (u.searchParams.get("kind") === "collection") return json([{ kind: "collection", title: "SpaceBudz", href: `/collections/cardano/${"d".repeat(56)}`, hint: "dddddddd", unit: unitOf(999) }]);
      return json(u.searchParams.get("offset") === "0" ? Array.from({ length: 24 }, (_, i) => asset(i)) : [asset(24), asset(25)]);
    });
    vi.stubGlobal("fetch", fetchMock);
    render(<SearchResultsDesk />);
    await screen.findByText("SpaceBudz");
    await waitFor(() => expect(screen.getAllByTestId("search-result")).toHaveLength(25));
    expect(screen.getByRole("heading", { name: "Collections" })).toBeInTheDocument();
    expect(screen.getByRole("heading", { name: "Assets" })).toBeInTheDocument();
    expect(document.querySelectorAll("img").length).toBe(25);
    expect(screen.queryByTestId("search-more-collection")).not.toBeInTheDocument();
    fireEvent.click(screen.getByTestId("search-more-asset"));
    await waitFor(() => expect(screen.getAllByTestId("search-result")).toHaveLength(27));
    expect(fetchMock.mock.calls.map(([u]) => new URL(String(u)).searchParams.get("offset"))).toContain("24");
    expect(screen.queryByTestId("search-more-asset")).not.toBeInTheDocument();
  });

  it("asks for at least three characters without calling the API", () => {
    params = new URLSearchParams("q=ab");
    const fetchMock = vi.fn();
    vi.stubGlobal("fetch", fetchMock);
    render(<SearchResultsDesk />);
    expect(screen.getByText(/Type a collection name/)).toBeInTheDocument();
    expect(fetchMock).not.toHaveBeenCalled();
  });

  it("retries a failed section", async () => {
    vi.stubGlobal("fetch", vi.fn(async (url: string) => String(url).includes("kind=asset") ? new Response("{}", { status: 500, headers: { "content-type": "application/json" } }) : json([])));
    render(<SearchResultsDesk />);
    await screen.findByText("Search failed.");
    expect(screen.getByRole("button", { name: "Retry" })).toBeInTheDocument();
  });

  it("says the asset search was too slow instead of showing an empty section", async () => {
    vi.stubGlobal("fetch", vi.fn(async (url: string) => String(url).includes("kind=asset")
      ? new Response("[]", { headers: { "content-type": "application/json", "x-search-partial": "assets" } })
      : json([])));
    render(<SearchResultsDesk />);
    expect(await screen.findByTestId("search-slow")).toHaveTextContent("Asset search took too long; try a more specific name.");
    expect(screen.queryByText("No assets match.")).not.toBeInTheDocument();
    expect(screen.getByText("No collections match.")).toBeInTheDocument();
  });

  it("stops offering more assets once the API's paging depth is reached", async () => {
    const fetchMock = vi.fn(async (url: string) => {
      const u = new URL(String(url));
      if (u.searchParams.get("kind") === "collection") return json([]);
      const off = Number(u.searchParams.get("offset"));
      return json(Array.from({ length: 24 }, (_, i) => asset(off + i)));
    });
    vi.stubGlobal("fetch", fetchMock);
    render(<SearchResultsDesk />);
    for (let page = 0; page < 40; page++) {
      const more = await screen.findByTestId("search-more-asset");
      fireEvent.click(more);
      await waitFor(() => expect(screen.getAllByTestId("search-result")).toHaveLength(24 * (page + 2)));
    }
    expect(screen.queryByTestId("search-more-asset")).not.toBeInTheDocument();
    expect(Math.max(...fetchMock.mock.calls.map(([u]) => Number(new URL(String(u)).searchParams.get("offset"))))).toBe(960);
  }, 60_000);
});
