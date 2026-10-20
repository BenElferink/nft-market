import { afterEach, describe, expect, it, vi } from "vitest";
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import type { Listing, Sale } from "@aggro/types";
import { unlistIntent } from "@aggro/tx";
import { hideIntentListings } from "@/lib/spent-listings";
import { HomeChronologicalFeeds } from "./home-chronological-feeds";
import { HomePageFeeds } from "./home-page-feeds";

const api = vi.hoisted(() => ({ listingsPage: vi.fn(), salesPage: vi.fn() }));
vi.mock("@/lib/public-api", () => ({ publicAPI: api }));
vi.mock("./market-feed-row", () => ({
  MarketListingRow: ({ listing }: { listing: Listing }) => <p>{listing.name}</p>,
  MarketSaleRow: ({ sale }: { sale: Sale }) => <p>{sale.name}</p>,
}));
afterEach(() => { cleanup(); vi.resetAllMocks(); });
const asOf = 1_800_000_000_000;
const row = (id: string): Listing => ({ id, name: id, venue: "aggro", image: "", asset: { unit: id, policyId: "aa", assetName: "01", quantity: "1" }, seller: "seller", priceLovelace: "900719925474099312345", utxo: { txHash: "ab", index: 0 }, collectionPolicyId: "aa", listedAt: new Date(asOf).toISOString() });
const page = (items: (Listing | Sale)[] = [], nextCursor: string | null = null) => ({ items, nextCursor, hasMore: nextCursor !== null, asOf });
function mount() { return render(<HomePageFeeds><HomeChronologicalFeeds asOf={asOf} /></HomePageFeeds>); }
function deferred<T>() { let resolve!: (value: T) => void; const promise = new Promise<T>(ok => { resolve = ok; }); return { promise, resolve }; }

describe("global chronological feeds", () => {
  it("loads independent chronological endpoints and passes searches to the server", async () => {
    api.listingsPage.mockResolvedValue(page([row("Initial")]));
    api.salesPage.mockResolvedValue(page([{ ...row("Historical sale"), soldAt: new Date(asOf).toISOString(), buyer: "buyer" }]));
    mount();
    await screen.findByText("Initial");
    expect(await screen.findByText("Historical sale")).toBeInTheDocument();
    const listings = within(screen.getByRole("region", { name: "Live listings" }));
    api.listingsPage.mockResolvedValue(page([row("Server matched collection title")]));
    fireEvent.change(listings.getByRole("searchbox"), { target: { value: "collection" } });
    await screen.findByText("Server matched collection title");
    expect(api.listingsPage.mock.calls.at(-1)?.[0].query).toMatchObject({ q: "collection", asOf, limit: 36 });
    expect(api.salesPage).toHaveBeenCalledTimes(1);
    expect(listings.getByText("1 loaded")).toBeInTheDocument();
    expect(listings.getByTestId("live-listings-end")).toHaveTextContent("End of matching records");
  });

  it("preserves loaded records on append failure, retries the same cursor and reports the end", async () => {
    const first = Array.from({ length: 36 }, (_, i) => row(`Asset ${i}`));
    api.listingsPage.mockResolvedValueOnce(page(first, "next"))
      .mockRejectedValueOnce(new Error("offline"))
      .mockResolvedValueOnce(page([row("Older record")]));
    api.salesPage.mockResolvedValue(page());
    mount();
    await screen.findByText("36 loaded · More available");
    expect(screen.queryByTestId("live-listings-end")).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Load more live listings" }));
    await screen.findByText("Could not load more. Showing loaded results.");
    expect(screen.getByText("Asset 0")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Retry live listings" }));
    await screen.findByText("37 loaded");
    expect(api.listingsPage.mock.calls.slice(1).map(([options]) => options.query.cursor)).toEqual(["next", "next"]);
    expect(screen.getByTestId("live-listings-end")).toHaveTextContent("37 results");
  });

  it("aborts changed searches and discards late results rather than mixing scopes", async () => {
    const old = deferred<ReturnType<typeof page>>();
    api.listingsPage.mockReturnValueOnce(old.promise).mockResolvedValue(page([row("New result")]));
    api.salesPage.mockResolvedValue(page());
    mount();
    await waitFor(() => expect(api.listingsPage).toHaveBeenCalledTimes(1));
    const signal = api.listingsPage.mock.calls[0][0].signal as AbortSignal;
    fireEvent.change(within(screen.getByRole("region", { name: "Live listings" })).getByRole("searchbox"), { target: { value: "new" } });
    expect(signal.aborted).toBe(true);
    await screen.findByText("New result");
    await act(async () => old.resolve(page([row("Stale result")])));
    expect(screen.queryByText("Stale result")).not.toBeInTheDocument();
  });

  it("removes confirmed spent listings before counting and virtualizing without losing the raw cursor or sales", async () => {
    const spent = Array.from({ length: 36 }, (_, index) => row(`Confirmed unlisted asset ${index}`));
    const older = row("Older available listing");
    api.listingsPage.mockResolvedValueOnce(page(spent, "older-cursor"))
      .mockResolvedValueOnce(page([spent[0], older]));
    api.salesPage.mockResolvedValue(page([{ ...spent[0], name: "Sale with the same id", soldAt: new Date(asOf).toISOString(), buyer: "buyer" }]));
    mount();
    const listings = within(screen.getByRole("region", { name: "Live listings" }));
    await listings.findByText("Confirmed unlisted asset 0");
    act(() => { for (const listing of spent) hideIntentListings(unlistIntent([listing])); });
    expect(listings.queryByText("Confirmed unlisted asset 0")).not.toBeInTheDocument();
    expect(listings.queryByTestId("virtual-list")).not.toBeInTheDocument();
    expect(listings.queryByText("1 loaded", { exact: true })).not.toBeInTheDocument();
    expect(listings.getByText("0 loaded · More available")).toBeInTheDocument();
    expect(listings.getByText("No available listings in the loaded records. Load more to check older records.")).toBeInTheDocument();
    expect(listings.queryByTestId("live-listings-end")).not.toBeInTheDocument();
    expect(await screen.findByText("Sale with the same id")).toBeInTheDocument();
    fireEvent.click(listings.getByRole("button", { name: "Load more live listings" }));
    await listings.findByText("Older available listing");
    expect(api.listingsPage.mock.calls.at(-1)?.[0].query.cursor).toBe("older-cursor");
    expect(listings.queryByText("Confirmed unlisted asset 0")).not.toBeInTheDocument();
    expect(listings.getByTestId("virtual-list")).toHaveAttribute("data-total", "1");
    expect(listings.getByText("1 loaded", { exact: true })).toBeInTheDocument();
    expect(listings.getByTestId("live-listings-end")).toHaveTextContent("1 result.");
  });

  it("shows the empty end state after the last loaded listing is confirmed spent", async () => {
    const listing = row("Terminal confirmed listing");
    api.listingsPage.mockResolvedValue(page([listing]));
    api.salesPage.mockResolvedValue(page());
    mount();
    const listings = within(screen.getByRole("region", { name: "Live listings" }));
    await listings.findByText("Terminal confirmed listing");
    act(() => hideIntentListings(unlistIntent([listing])));
    expect(listings.getByText("0 loaded", { exact: true })).toBeInTheDocument();
    expect(listings.getByText("No listings match these filters.")).toBeInTheDocument();
    expect(listings.getByTestId("live-listings-end")).toHaveTextContent("0 results.");
    expect(listings.queryByTestId("virtual-list")).not.toBeInTheDocument();
  });
});
