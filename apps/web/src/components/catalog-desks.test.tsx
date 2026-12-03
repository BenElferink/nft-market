import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { AssetExplorer, CollectionExplorer } from "./catalog-desks";
import { CartProvider } from "@/lib/cart";
import { ToastProvider } from "@/components/toast";
import { MockWalletSession } from "@/components/wallet-session";
import type { CollectionRecord, Listing } from "@aggro/types";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  window.history.replaceState(null, "", "/");
});

function collection(overrides: Partial<CollectionRecord>): CollectionRecord {
  return {
    policyId: "aa",
    chain: "cardano",
    title: "A",
    description: "",
    logo: "",
    banner: "",
    socials: {},
    ownerAddress: "addr",
    royaltyBps: 0,
    assetCount: 1,
    nftCount: 1,
    ...overrides,
  };
}

describe("CollectionExplorer", () => {
  it("sorts by volume first and can filter locked policies", async () => {
    render(
      <CollectionExplorer
        collections={[
          collection({
            policyId: "low",
            title: "Low vol",
            volumeLovelace: "1",
            floorLovelace: "100",
            policyLocked: false,
          }),
          collection({
            policyId: "high",
            title: "High vol",
            volumeLovelace: "9",
            floorLovelace: "50",
            policyLocked: true,
          }),
        ]}
      />,
    );
    fireEvent.click(screen.getByTestId("collection-filters-open"));
    expect(screen.getByTestId("collection-filters-drawer")).toBeInTheDocument();
    expect(screen.getByTestId("collection-sort")).toHaveAttribute("data-value", "volume");
    expect(screen.getByTestId("collection-sort-dir")).toHaveAttribute("data-dir", "desc");
    expect(screen.getByTestId("collection-policy-filter")).toHaveAttribute("data-value", "all");
    fireEvent.click(screen.getByTestId("collection-sort"));
    expect(screen.getAllByRole("option").map((node) => node.textContent)).toEqual(["Volume", "Floor", "Name"]);
    fireEvent.click(screen.getByTestId("collection-sort"));
    expect(screen.getByTestId("chain-filter-all")).toHaveAttribute("aria-checked", "true");
    expect(screen.getByTestId("chain-filter-midnight")).toBeDisabled();
    fireEvent.click(screen.getByRole("button", { name: "Done" }));
    expect(await screen.findByRole("heading", { name: "High vol" })).toBeInTheDocument();
    const titles = within(screen.getByTestId("collection-feed"))
      .getAllByRole("heading", { level: 2 })
      .map((node) => node.textContent);
    expect(titles[0]).toBe("High vol");
    fireEvent.click(screen.getByTestId("collection-filters-open"));
    fireEvent.click(screen.getByRole("radio", { name: "Asc" }));
    fireEvent.click(screen.getByRole("button", { name: "Done" }));
    await waitFor(() => expect(
      within(screen.getByTestId("collection-feed"))
        .getAllByRole("heading", { level: 2 })
        .map((node) => node.textContent)[0],
    ).toBe("Low vol"));
    expect(window.location.search).toBe("?dir=asc");
    fireEvent.click(screen.getByTestId("collection-filters-open"));
    fireEvent.click(screen.getByRole("radio", { name: "Desc" }));
    fireEvent.click(screen.getByTestId("collection-policy-filter"));
    fireEvent.click(screen.getByRole("option", { name: "Open" }));
    fireEvent.click(screen.getByRole("button", { name: "Done" }));
    expect(await screen.findByRole("heading", { name: "Low vol" })).toBeInTheDocument();
    await waitFor(() => expect(screen.queryByRole("heading", { name: "High vol" })).not.toBeInTheDocument());
    expect(window.location.search).toBe("?policy=open");
  });

  it("shows a quiet empty copy when the query misses", async () => {
    render(
      <CollectionExplorer
        collections={[
          collection({
            policyId: "only",
            title: "Only",
            volumeLovelace: "1",
          }),
        ]}
      />,
    );
    fireEvent.change(screen.getByPlaceholderText("Search collections"), { target: { value: "zzzz" } });
    expect(await screen.findByText("No collections match.")).toHaveClass("text-muted");
    await waitFor(() => expect(window.location.search).toBe("?q=zzzz"));
  });

  it("keeps All selected by default and hides reserved-chain collections on Cardano", async () => {
    render(
      <CollectionExplorer
        collections={[
          collection({ policyId: "ada", title: "Ada Drop", volumeLovelace: "9" }),
          collection({
            policyId: "btc",
            title: "Ordinals",
            chain: "midnight",
            volumeLovelace: "8",
          }),
        ]}
      />,
    );
    expect(await screen.findByRole("heading", { name: "Ada Drop" })).toBeInTheDocument();
    expect(screen.getByRole("heading", { name: "Ordinals" })).toBeInTheDocument();
    expect(screen.getAllByTestId("chain-badge")).toHaveLength(2);
    fireEvent.click(screen.getByTestId("collection-filters-open"));
    fireEvent.click(screen.getByTestId("chain-filter-cardano"));
    fireEvent.click(screen.getByRole("button", { name: "Done" }));
    await waitFor(() => expect(screen.queryByRole("heading", { name: "Ordinals" })).not.toBeInTheDocument());
    expect(screen.getByRole("heading", { name: "Ada Drop" })).toBeInTheDocument();
    expect(window.location.search).toBe("?chain=cardano");
    expect(screen.queryByTestId("chain-badge")).not.toBeInTheDocument();
    fireEvent.click(screen.getByTestId("collection-filters-open"));
    expect(screen.getByTestId("chain-filter-midnight")).toBeDisabled();
  });

  it("defaults a connected wallet to its chain and hides other desks", async () => {
    render(
      <MockWalletSession address="addr_test1" chain="cardano">
        <CollectionExplorer
          collections={[
            collection({ policyId: "ada", title: "Ada Drop", volumeLovelace: "9" }),
            collection({
              policyId: "btc",
              title: "Ordinals",
              chain: "midnight",
              volumeLovelace: "8",
            }),
          ]}
        />
      </MockWalletSession>,
    );
    fireEvent.click(screen.getByTestId("collection-filters-open"));
    expect(screen.getByTestId("chain-filter-cardano")).toHaveAttribute("aria-checked", "true");
    fireEvent.click(screen.getByRole("button", { name: "Done" }));
    expect(await screen.findByRole("heading", { name: "Ada Drop" })).toBeInTheDocument();
    expect(screen.queryByRole("heading", { name: "Ordinals" })).not.toBeInTheDocument();
    expect(screen.queryByTestId("chain-badge")).not.toBeInTheDocument();
  });

  it("records an explicit All only when a connected wallet would otherwise pick its chain", async () => {
    render(
      <MockWalletSession address="addr_test1" chain="cardano">
        <CollectionExplorer
          collections={[
            collection({ policyId: "ada", title: "Ada Drop", volumeLovelace: "9" }),
            collection({ policyId: "btc", title: "Ordinals", chain: "midnight", volumeLovelace: "8" }),
          ]}
        />
      </MockWalletSession>,
    );
    expect(await screen.findByRole("heading", { name: "Ada Drop" })).toBeInTheDocument();
    expect(window.location.search).toBe("");
    fireEvent.click(screen.getByTestId("collection-filters-open"));
    fireEvent.click(screen.getByTestId("chain-filter-all"));
    fireEvent.click(screen.getByRole("button", { name: "Done" }));
    expect(await screen.findByRole("heading", { name: "Ordinals" })).toBeInTheDocument();
    expect(window.location.search).toBe("?chain=all");
  });

  describe("paged by the API", () => {
    const rows = (from: number, count: number) => Array.from({ length: count }, (_, i) => collection({ policyId: `p${from + i}`, title: `Paged ${from + i}`, volumeLovelace: String(1000 - from - i) }));
    const json = (value: unknown) => new Response(JSON.stringify(value), { headers: { "content-type": "application/json" } });
    const calls = () => vi.mocked(fetch).mock.calls.map(([url]) => new URL(String(url))).filter(url => url.pathname === "/collections");

    it("uses the server's first page, then continues by offset", async () => {
      vi.stubGlobal("fetch", vi.fn(async () => json(rows(4, 2))));
      render(<CollectionExplorer collections={rows(0, 4)} hasMore />);
      expect(await screen.findByRole("heading", { name: "Paged 0" })).toBeInTheDocument();
      await waitFor(() => expect(screen.getByTestId("collection-feed")).toHaveAttribute("data-total", "6"));
      const [only] = calls();
      expect(calls()).toHaveLength(1);
      expect(only.searchParams.get("offset")).toBe("4");
      expect(only.searchParams.get("limit")).toBe("49");
    });

    it("reads a filtered list from the API, and nothing for a chain it does not serve", async () => {
      vi.stubGlobal("fetch", vi.fn(async () => json(rows(0, 2))));
      window.history.replaceState(null, "", "/collections?q=pag");
      const { unmount } = render(<CollectionExplorer collections={rows(0, 4)} hasMore />);
      await waitFor(() => expect(screen.getByTestId("collection-feed")).toHaveAttribute("data-total", "2"));
      expect(calls()[0].searchParams.get("q")).toBe("pag");
      expect(calls()[0].searchParams.get("offset")).toBe("0");
      unmount();
      vi.mocked(fetch).mockClear();
      window.history.replaceState(null, "", "/collections?chain=midnight");
      render(<CollectionExplorer collections={rows(0, 4)} hasMore />);
      expect(await screen.findByText("No collections match.")).toBeInTheDocument();
      expect(calls()).toHaveLength(0);
    });

    it("keeps its rows when a later page fails and retries it", async () => {
      vi.stubGlobal("fetch", vi.fn().mockResolvedValueOnce(new Response("{}", { status: 500, headers: { "content-type": "application/json" } })).mockImplementation(async () => json(rows(4, 2))));
      render(<CollectionExplorer collections={rows(0, 4)} hasMore />);
      expect(await screen.findByRole("alert")).toHaveTextContent("More results could not be loaded.");
      expect(screen.getByTestId("collection-feed")).toHaveAttribute("data-total", "4");
      fireEvent.click(screen.getByRole("button", { name: "Retry" }));
      await waitFor(() => expect(screen.getByTestId("collection-feed")).toHaveAttribute("data-total", "6"));
      expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    });
  });

  it("reads its filters from the address", async () => {
    window.history.replaceState(null, "", "/collections?q=ord&sort=title&dir=asc&chain=all");
    render(
      <CollectionExplorer
        collections={[
          collection({ policyId: "ada", title: "Ada Drop", volumeLovelace: "9" }),
          collection({ policyId: "btc", title: "Ordinals", chain: "midnight", volumeLovelace: "8" }),
        ]}
      />,
    );
    expect(screen.getByPlaceholderText("Search collections")).toHaveValue("ord");
    expect(await screen.findByRole("heading", { name: "Ordinals" })).toBeInTheDocument();
    expect(screen.queryByRole("heading", { name: "Ada Drop" })).not.toBeInTheDocument();
    fireEvent.click(screen.getByTestId("collection-filters-open"));
    expect(screen.getByTestId("collection-sort")).toHaveAttribute("data-value", "title");
    expect(screen.getByTestId("collection-sort-dir")).toHaveAttribute("data-dir", "asc");
  });

  it("virtualizes large catalogs instead of mounting every card", async () => {
    const collections = Array.from({ length: 80 }, (_, i) =>
      collection({
        policyId: `${i}`.padStart(4, "0"),
        title: `Col ${i}`,
        volumeLovelace: `${i}`,
      }),
    );
    render(<CollectionExplorer collections={collections} />);
    const grid = screen.getByTestId("collection-feed");
    await waitFor(() => expect(Number(grid.getAttribute("data-total"))).toBe(80));
    const mounted = Number(grid.getAttribute("data-mounted"));
    expect(mounted).toBeGreaterThan(0);
    expect(mounted).toBeLessThan(80);
    expect(within(grid).getAllByRole("heading", { level: 2 })).toHaveLength(
      mounted,
    );
  });
});

describe("AssetExplorer paged by the desk", () => {
  const rows = (from: number, count: number) => Array.from({ length: count }, (_, i) => listing({ id: `a${from + i}`, name: `Asset ${from + i}`, priceLovelace: String(from + i + 1) }));
  const json = (value: unknown) => new Response(JSON.stringify(value), { headers: { "content-type": "application/json" } });
  const calls = () => vi.mocked(fetch).mock.calls.map(([url]) => new URL(String(url))).filter(url => url.pathname.endsWith("/desk"));
  const desk = (listings: Listing[], more: Partial<{ hasMoreAssets: boolean; nextAssetCursor: string }>) => json({ collection: null, listings, offers: [], sales: [], latestMintImage: "", hasMore: false, ...more });
  const mount = (nextCursor: string | null) => render(
    <ToastProvider><CartProvider><AssetExplorer listings={rows(0, 4)} infinite={{ policy: "p", hasMore: true, nextCursor, facets: [] }} /></CartProvider></ToastProvider>,
  );

  it("continues after the server's page with its keyset cursor, never an offset (#267)", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => desk(rows(4, 2), { hasMoreAssets: false })));
    mount("seed-cursor");
    await waitFor(() => expect(screen.getByTestId("asset-feed")).toHaveAttribute("data-total", "6"));
    const [only] = calls();
    expect(calls()).toHaveLength(1);
    expect(only.searchParams.get("cursor")).toBe("seed-cursor");
    expect(only.searchParams.has("offset")).toBe(false);
    expect(only.searchParams.get("view")).toBe("assets");
  });

  it("pages by offset when the desk answers without cursors", async () => {
    vi.stubGlobal("fetch", vi.fn(async (url: string) => new URL(url).searchParams.get("offset") === "4" ? desk(rows(4, 4), { hasMoreAssets: true }) : desk(rows(8, 1), { hasMoreAssets: false })));
    mount(null);
    await waitFor(() => expect(screen.getByTestId("asset-feed")).toHaveAttribute("data-total", "9"));
    expect(calls().map(url => [url.searchParams.get("offset"), url.searchParams.has("cursor")])).toEqual([["4", false], ["8", false]]);
  });
});

function listing(overrides: Partial<Listing> & Pick<Listing, "id" | "name" | "priceLovelace">): Listing {
  return {
    venue: "aggro",
    utxo: { txHash: "aa", index: 0 },
    asset: { quantity: "1",  policyId: "p", assetName: overrides.id, unit: `p${overrides.id}` },
    image: "",
    seller: "addr",
    collectionPolicyId: "p",
    ...overrides,
  };
}

describe("AssetExplorer", () => {
  it.each(["__proto__", "constructor", "toString"])("filters and clears metadata attribute %s", async (trait) => {
    render(
      <ToastProvider><CartProvider><AssetExplorer listings={[
        listing({ id: "selected", name: "Selected asset", priceLovelace: "40000000", traits: [{ trait, value: "Captain" }] }),
        listing({ id: "other", name: "Other asset", priceLovelace: "50000000", traits: [{ trait, value: "Scout" }] }),
      ]} /></CartProvider></ToastProvider>,
    );
    fireEvent.click(screen.getByTestId("asset-filters-open"));
    const filter = screen.getByTestId(`asset-trait-${trait}`);
    expect(filter).toHaveAttribute("data-value", "");
    fireEvent.click(filter);
    fireEvent.click(screen.getByRole("option", { name: "Captain" }));
    expect(await screen.findByText("Selected asset")).toBeInTheDocument();
    await waitFor(() => expect(screen.queryByText("Other asset")).not.toBeInTheDocument());
    fireEvent.click(screen.getByRole("button", { name: "Done" }));
    await waitFor(() => expect(screen.queryByTestId("asset-filters-drawer")).not.toBeInTheDocument());
    fireEvent.click(screen.getByTestId("asset-filters-open"));
    fireEvent.click(screen.getByTestId(`asset-trait-${trait}`));
    fireEvent.click(screen.getByRole("option", { name: "All" }));
    expect(await screen.findByText("Other asset")).toBeInTheDocument();
    expect(screen.getByTestId(`asset-trait-${trait}`)).toHaveAttribute("data-value", "");
  });

  it("sorts cheapest first and filters metadata traits from a drawer", async () => {
    render(
      <ToastProvider>
        <CartProvider>
          <AssetExplorer
            listings={[
              listing({
                id: "2",
                name: "Bravo",
                priceLovelace: "100000000",
                traits: [{ trait: "Class", value: "Captain" }],
              }),
              listing({
                id: "1",
                name: "Alpha",
                priceLovelace: "40000000",
                traits: [{ trait: "Class", value: "Scout" }],
              }),
            ]}
          />
        </CartProvider>
      </ToastProvider>,
    );
    await screen.findAllByTestId("listing-card");
    fireEvent.click(screen.getByTestId("asset-filters-open"));
    expect(screen.getByTestId("asset-filters-drawer")).toBeInTheDocument();
    expect(screen.getByTestId("asset-sort")).toHaveAttribute("data-value", "price");
    expect(screen.getByTestId("asset-sort-dir")).toHaveAttribute("data-dir", "asc");
    fireEvent.click(screen.getByTestId("asset-sort"));
    expect(screen.getAllByRole("option").map((node) => node.textContent)).toEqual(["Price", "Name"]);
    fireEvent.click(screen.getByTestId("asset-sort"));
    expect(screen.getByTestId("asset-trait-Class")).toBeInTheDocument();
    expect(screen.getAllByTestId("listing-card")[0]).toHaveTextContent("Alpha");
    expect(screen.queryByTestId("chain-filter")).not.toBeInTheDocument();
    expect(screen.queryByTestId("chain-badge")).not.toBeInTheDocument();
    expect(screen.getAllByTestId("venue-badge").every((node) => node.hasAttribute("data-chain"))).toBe(
      true,
    );
    fireEvent.click(screen.getByTestId("asset-trait-Class"));
    fireEvent.click(screen.getByRole("option", { name: "Captain" }));
    fireEvent.click(screen.getByRole("button", { name: "Done" }));
    await waitFor(() => expect(screen.queryByTestId("asset-filters-drawer")).not.toBeInTheDocument());
    expect(screen.queryByTestId("asset-trait-Class")).not.toBeInTheDocument();
    expect(await screen.findByText("Bravo")).toBeInTheDocument();
    await waitFor(() => expect(screen.queryByText("Alpha")).not.toBeInTheDocument());
    expect(screen.getByTestId("asset-filters-open")).toHaveAttribute("aria-label", "Filters, 1 active");
  });

  it("virtualizes large asset grids instead of mounting every card", async () => {
    const listings = Array.from({ length: 80 }, (_, i) =>
      listing({
        id: `${i}`,
        name: `Asset ${i}`,
        priceLovelace: `${(i + 1) * 1_000_000}`,
      }),
    );
    render(
      <ToastProvider>
        <CartProvider>
          <AssetExplorer listings={listings} />
        </CartProvider>
      </ToastProvider>,
    );
    const grid = await screen.findByTestId("asset-feed");
    await waitFor(() => expect(grid).toHaveAttribute("data-total", "80"));
    const mounted = Number(grid.getAttribute("data-mounted"));
    expect(mounted).toBeGreaterThan(0);
    expect(mounted).toBeLessThan(80);
    expect(screen.getAllByTestId("listing-card")).toHaveLength(mounted);
  });

  it("shows No assets match and a Clear footer on the filters drawer", async () => {
    render(
      <ToastProvider>
        <CartProvider>
          <AssetExplorer
            listings={[
              listing({
                id: "1",
                name: "Alpha",
                priceLovelace: "40000000",
                traits: [{ trait: "Class", value: "Scout" }],
              }),
            ]}
          />
        </CartProvider>
      </ToastProvider>,
    );
    fireEvent.change(screen.getByPlaceholderText("Search assets"), { target: { value: "zzzz" } });
    expect(await screen.findByText("No assets match.")).toHaveClass("text-muted");
    fireEvent.change(screen.getByPlaceholderText("Search assets"), { target: { value: "" } });
    fireEvent.click(screen.getByTestId("asset-filters-open"));
    await waitFor(() => expect(screen.getByTestId("asset-filters-drawer")).toBeInTheDocument());
    expect(screen.getByRole("heading", { name: "Filters" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Clear" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Done" })).toHaveClass("btn-primary");
  });
});
