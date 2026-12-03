import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { GlobalSearch } from "./global-search";
import { CatalogViewProvider } from "@/lib/catalog-view";
import type { CollectionRecord, Listing } from "@aggro/types";

const push = vi.fn();
vi.mock("next/navigation", () => ({ useRouter: () => ({ push }) }));

afterEach(() => {
  push.mockReset();
  cleanup();
  vi.unstubAllGlobals();
});

beforeEach(() => {
  vi.stubGlobal(
    "fetch",
    vi.fn().mockImplementation(async () => new Response("[]", { headers: { "content-type": "application/json" } })),
  );
});

const policy = "a".repeat(56);
const collections: CollectionRecord[] = [
  {
    policyId: policy,
    title: "Aggro Heroes",
    description: "",
    logo: "",
    banner: "",
    socials: {},
    ownerAddress: "addr",
    assetCount: 4,
    nftCount: 4,
  },
];
const listings: Listing[] = [
  {
    id: "1",
    venue: "aggro",
    utxo: { txHash: "aa", index: 0 },
    asset: { quantity: "1",  policyId: policy, assetName: "416c706861", unit: `${policy}416c706861` },
    name: "Alpha",
    image: "",
    priceLovelace: "1",
    seller: "addr",
    collectionPolicyId: policy,
  },
];

function renderSearch() {
  return render(
    <CatalogViewProvider listings={listings} collections={collections}>
      <GlobalSearch />
    </CatalogViewProvider>,
  );
}

describe("GlobalSearch", () => {
  it("stays closed on an empty or whitespace query", () => {
    renderSearch();
    const field = screen.getByTestId("global-search");
    expect(field).toHaveAttribute("placeholder", "Search collections and assets");
    expect(field).toHaveClass("search-field");
    fireEvent.focus(field);
    expect(screen.queryByTestId("global-search-results")).not.toBeInTheDocument();
    fireEvent.change(field, { target: { value: "   " } });
    expect(screen.queryByTestId("global-search-results")).not.toBeInTheDocument();
  });

  it("labels collection vs asset hits and truncates long titles", () => {
    renderSearch();
    fireEvent.change(screen.getByTestId("global-search"), { target: { value: "alpha" } });
    const results = screen.getByTestId("global-search-results");
    expect(results).toHaveClass("rounded-[20px]");
    expect(results.className).toContain("z-[70]");
    expect(screen.getByRole("option", { name: /^alpha/i })).toBeInTheDocument();
    expect(screen.getByText("Asset")).toHaveClass("uppercase", "text-muted");
    expect(screen.getByText("Alpha")).toHaveClass("truncate");
  });

  it("shows searching until a successful empty result", async () => {
    vi.stubGlobal("fetch", vi.fn().mockImplementation(async () => new Response("[]", { headers: { "content-type": "application/json" } })));
    renderSearch();
    fireEvent.change(screen.getByTestId("global-search"), { target: { value: "zzzz-no-hit" } });
    expect(screen.getByTestId("global-search-results")).toHaveTextContent("Searching…");
    await waitFor(() => expect(screen.getByTestId("global-search-results")).toHaveTextContent("No matches."));
    expect(screen.queryByRole("option")).not.toBeInTheDocument();
  });

  it("labels a collection hit separately from an asset", () => {
    renderSearch();
    fireEvent.change(screen.getByTestId("global-search"), { target: { value: "heroes" } });
    expect(screen.getByText("Collection")).toHaveClass("uppercase", "text-muted");
    expect(screen.getByRole("option", { name: /aggro heroes/i })).toHaveAttribute(
      "href",
      `/collections/cardano/${policy}`,
    );
  });

  it("closes on Escape without leaving the typed query", () => {
    renderSearch();
    const field = screen.getByTestId("global-search");
    fireEvent.change(field, { target: { value: "alpha" } });
    expect(screen.getByTestId("global-search-results")).toBeInTheDocument();
    fireEvent.keyDown(field, { key: "Escape" });
    expect(screen.queryByTestId("global-search-results")).not.toBeInTheDocument();
    expect(field).toHaveValue("alpha");
  });

  it("looks up a policy id and asset id that are not in the shell catalog", async () => {
    const otherPolicy = "f".repeat(56);
    const unit = `${otherPolicy}01`;
    vi.stubGlobal(
      "fetch",
      vi.fn((url: string) => {
        const q = new URL(String(url)).searchParams.get("q");
        const hits =
          q === unit
            ? [
                {
                  kind: "asset" as const,
                  title: "Far Asset",
                  href: `/asset/cardano/${unit}`,
                  hint: unit.slice(-8),
                },
              ]
            : [
                {
                  kind: "collection" as const,
                  title: "Far Policy",
                  href: `/collections/cardano/${otherPolicy}`,
                  hint: otherPolicy.slice(0, 8),
                },
              ];
        return Promise.resolve(new Response(JSON.stringify(hits), { headers: { "content-type": "application/json" } }));
      }),
    );
    render(
      <CatalogViewProvider listings={[]} collections={[]}>
        <GlobalSearch />
      </CatalogViewProvider>,
    );
    fireEvent.change(screen.getByTestId("global-search"), { target: { value: otherPolicy } });
    await waitFor(() => expect(screen.getByRole("option", { name: /far policy/i })).toBeInTheDocument());
    expect(screen.getByRole("option", { name: /far policy/i })).toHaveAttribute(
      "href",
      `/collections/cardano/${otherPolicy}`,
    );
    fireEvent.change(screen.getByTestId("global-search"), { target: { value: unit } });
    await waitFor(() => expect(screen.getByRole("option", { name: /far asset/i })).toBeInTheDocument());
    expect(screen.getByRole("option", { name: /far asset/i })).toHaveAttribute("href", `/asset/cardano/${unit}`);
    expect(screen.queryByRole("option", { name: /far policy/i })).not.toBeInTheDocument();
  });

  it("shows a failure when search errors instead of no matches", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn().mockImplementation(async () => new Response('{"error":"Search is unavailable."}', { status: 500, headers: { "content-type": "application/json" } })),
    );
    render(
      <CatalogViewProvider listings={[]} collections={[]}>
        <GlobalSearch />
      </CatalogViewProvider>,
    );
    fireEvent.change(screen.getByTestId("global-search"), { target: { value: "missing name" } });
    await waitFor(() => expect(screen.getByText("Search failed.")).toBeInTheDocument());
    expect(screen.queryByText("No matches.")).not.toBeInTheDocument();
  });
});

it("keeps input focus while navigating options and clears with an accessible control", () => {
  renderSearch();
  const field = screen.getByRole("combobox");
  field.focus();
  fireEvent.change(field, { target: { value: "alpha" } });
  expect(field).toHaveAttribute("aria-expanded", "true");
  expect(screen.getByRole("listbox").id).toBe(field.getAttribute("aria-controls"));
  fireEvent.keyDown(field, { key: "ArrowDown" });
  const option = screen.getByRole("option", { name: /^alpha/i });
  expect(option).toHaveAttribute("aria-selected", "true");
  expect(field).toHaveAttribute("aria-activedescendant", option.id);
  expect(field).toHaveFocus();
  fireEvent.keyDown(field, { key: "Escape" });
  expect(field).toHaveFocus();
  expect(field).toHaveAttribute("aria-expanded", "false");
  fireEvent.click(screen.getByRole("button", { name: "Clear search" }));
  expect(field).toHaveValue("");
  expect(field).toHaveFocus();
  expect(screen.queryByRole("listbox")).not.toBeInTheDocument();
});

it("allows retrying a failed lookup without changing the query", async () => {
  const fetchMock = vi.fn()
    .mockResolvedValueOnce(new Response("{}", { status: 500, headers: { "content-type": "application/json" } }))
    .mockResolvedValueOnce(new Response("[]", { headers: { "content-type": "application/json" } }));
  vi.stubGlobal("fetch", fetchMock);
  renderSearch();
  fireEvent.change(screen.getByRole("combobox"), { target: { value: "missing" } });
  const retry = await screen.findByRole("button", { name: "Retry" });
  fireEvent.click(retry);
  await waitFor(() => expect(screen.getByTestId("global-search-results")).toHaveTextContent("No matches."));
  expect(fetchMock).toHaveBeenCalledTimes(2);
  expect(screen.getByRole("status")).toHaveTextContent("0 search results available");
});

it("activates the highlighted option with Enter and notifies the enclosing drawer", async () => {
  const onNavigate = vi.fn();
  render(<CatalogViewProvider listings={listings} collections={collections}><GlobalSearch onNavigate={onNavigate} autoFocus /></CatalogViewProvider>);
  const field = screen.getByRole("combobox");
  expect(field).toHaveFocus();
  fireEvent.change(field, { target: { value: "alpha" } });
  await waitFor(() => expect(screen.getByRole("status")).toHaveTextContent("1 search results available"));
  const option = screen.getByRole("option", { name: /^alpha/i });
  option.addEventListener("click", (event) => event.preventDefault());
  fireEvent.keyDown(field, { key: "ArrowDown" });
  expect(field).toHaveAttribute("aria-activedescendant", option.id);
  fireEvent.keyDown(field, { key: "Enter" });
  expect(onNavigate).toHaveBeenCalledOnce();
  expect(screen.queryByRole("listbox")).not.toBeInTheDocument();
});

describe("image rows and the full results page", () => {
  const unit = `${policy}416c706861`;
  const remote = (hits: unknown[]) => vi.fn().mockImplementation(async () => new Response(JSON.stringify(hits), { headers: { "content-type": "application/json" } }));

  it("gives every row an image loaded by unit and asks for the dropdown page size", async () => {
    const logoUnit = `${"b".repeat(56)}01`;
    const fetchMock = remote([
      { kind: "collection", title: "Remote Club", href: `/collections/cardano/${"c".repeat(56)}`, hint: "cccccccc", unit: logoUnit },
      { kind: "asset", title: "Remote Asset", href: `/asset/cardano/${unit}`, hint: "416c7068", unit },
    ]);
    vi.stubGlobal("fetch", fetchMock);
    render(<CatalogViewProvider listings={[]} collections={[]}><GlobalSearch /></CatalogViewProvider>);
    fireEvent.change(screen.getByTestId("global-search"), { target: { value: "remote" } });
    await waitFor(() => expect(screen.getByRole("option", { name: /remote club/i })).toBeInTheDocument());
    const srcs = Array.from(screen.getByRole("listbox").querySelectorAll("img")).map((img) => img.getAttribute("src"));
    expect(srcs).toEqual([expect.stringContaining(`/ipfs/asset/${logoUnit}/thumb256`), expect.stringContaining(`/ipfs/asset/${unit}/thumb256`)]);
    expect(String(fetchMock.mock.calls[0][0])).toContain("limit=30");
    expect(screen.getAllByTestId("search-thumb")).toHaveLength(2);
  });

  it("opens the full results page on Enter with nothing highlighted", async () => {
    const onNavigate = vi.fn();
    render(<CatalogViewProvider listings={listings} collections={collections}><GlobalSearch onNavigate={onNavigate} /></CatalogViewProvider>);
    const field = screen.getByRole("combobox");
    fireEvent.change(field, { target: { value: "alpha & co" } });
    await waitFor(() => expect(screen.getByRole("status")).toHaveTextContent("search results available"));
    fireEvent.keyDown(field, { key: "Enter" });
    expect(push).toHaveBeenCalledWith("/search?q=alpha%20%26%20co");
    expect(onNavigate).toHaveBeenCalledOnce();
  });

  it("reaches the See all results row by keyboard and activates it", async () => {
    renderSearch();
    const field = screen.getByRole("combobox");
    fireEvent.change(field, { target: { value: "alpha" } });
    await waitFor(() => expect(screen.getByRole("status")).toHaveTextContent("search results available"));
    const all = screen.getByTestId("global-search-see-all");
    expect(all).toHaveAttribute("role", "option");
    expect(all).toHaveAttribute("href", "/search?q=alpha");
    fireEvent.keyDown(field, { key: "ArrowUp" });
    expect(field).toHaveAttribute("aria-activedescendant", all.id);
    fireEvent.keyDown(field, { key: "Enter" });
    expect(push).toHaveBeenCalledWith("/search?q=alpha");
  });

  it("offers no See all row while searching or after a failure", async () => {
    vi.stubGlobal("fetch", vi.fn().mockImplementation(async () => new Response("{}", { status: 500, headers: { "content-type": "application/json" } })));
    renderSearch();
    fireEvent.change(screen.getByRole("combobox"), { target: { value: "missing" } });
    expect(screen.queryByTestId("global-search-see-all")).not.toBeInTheDocument();
    await screen.findByText("Search failed.");
    expect(screen.queryByTestId("global-search-see-all")).not.toBeInTheDocument();
  });
});
