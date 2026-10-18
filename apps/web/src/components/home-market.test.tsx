import { afterEach, describe, expect, it } from "vitest";
import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import type { CollectionRecord, Sale } from "@aggro/types";
import { HomePageFeeds } from "./home-page-feeds";
import { HomeMarket } from "./home-market";
import { useHomeFeedFilters } from "./home-feed-filters";
import type { RankedCollection } from "@/lib/catalog-types";

afterEach(cleanup);
const collection = (title: string, policyId: string): CollectionRecord => ({ title, policyId, chain: "cardano", description: "", logo: "", banner: "", socials: {}, ownerAddress: "addr", floorLovelace: "42000000" });
const alpha = collection("Alpha", "aa"), beta = collection("Beta", "bb");
const row = (value: CollectionRecord, volumeLovelace: string): RankedCollection => ({ collection: value, volumeLovelace, salesCount: 2 });
const sale = (name: string, chain: "cardano" | "midnight" = "cardano"): Sale => ({ id: name, name, chain, asset: { policyId: "aa", assetName: name, unit: name, quantity: "1" }, venue: "aggro", image: "", priceLovelace: "150000000", soldAt: "2026-10-17T12:00:00Z" });
const empty = { 1: [], 7: [], 30: [], 90: [] };
const windows = { ...empty, 1: [row(alpha, "9007199254740993000000"), row(beta, "120000000")], 7: [row(beta, "210000000")] };
const salesWindows = { ...empty, 1: [sale("First sale"), sale("Second sale"), sale("Other chain", "midnight")], 7: [sale("Week sale")] };
const stats = { volume24hLovelace: "130000000", offerTvlLovelace: "42000000", listingCount: 30, collectionCount: 2 };
function SharedState() { const shared = useHomeFeedFilters(); return <><output aria-label="Shared filters">{shared?.range}:{shared?.chain ?? "all"}</output><button onClick={() => shared?.setChain("midnight")}>Select test chain</button></>; }
function setup(props: Partial<Parameters<typeof HomeMarket>[0]> = {}) {
  return render(<HomePageFeeds><HomeMarket windows={windows} salesWindows={salesWindows} collections={[alpha, beta]} mintImages={{}} stats={stats} {...props} /><SharedState /></HomePageFeeds>);
}

describe("compact HomeMarket", () => {
  it("groups identity, controls and totals in one hero with ranking panels outside it", () => {
    setup();
    const hero = screen.getByTestId("home-market-hero");
    expect(within(hero).getByRole("heading", { level: 1 })).toHaveTextContent("One feed");
    expect(within(hero).getByTestId("market-intro")).toBeInTheDocument();
    expect(within(hero).getByRole("radiogroup", { name: "Market ranking range" })).toBeInTheDocument();
    expect(within(hero).getByRole("radiogroup", { name: "Chain" })).toBeInTheDocument();
    expect(within(hero).getByLabelText("Global market totals")).toBeInTheDocument();
    expect(within(hero).queryByTestId("home-top-sales")).not.toBeInTheDocument();
    expect(within(hero).queryByTestId("home-collections")).not.toBeInTheDocument();
    expect(screen.getAllByRole("heading", { level: 1 })).toHaveLength(1);
    expect(within(hero).queryByText("Market", { exact: true })).not.toBeInTheDocument();
    const totals = within(hero).getByLabelText("Global market totals");
    expect(within(totals.parentElement!).getByRole("radiogroup", { name: "Market ranking range" })).toBeInTheDocument();
    expect(screen.getAllByLabelText("Global market totals")).toHaveLength(1);
    const collections = screen.getByTestId("home-collections");
    const sales = screen.getByTestId("home-top-sales");
    expect(collections.nextElementSibling).toBe(sales);
  });
  it("shows API-ranked sales and collections as canonical links with real aligned values", () => {
    setup();
    expect(screen.getByRole("heading", { name: "Top sales" })).toBeInTheDocument();
    expect(within(screen.getByTestId("home-top-sales")).queryByRole("button", { name: /favorites/i })).not.toBeInTheDocument();
    expect(screen.getByRole("heading", { name: "Top collections" })).toBeInTheDocument();
    expect(screen.getByRole("link", { name: /Alpha/ })).toHaveAttribute("href", "/collections/cardano/aa");
    expect(screen.getByRole("link", { name: /First sale/ })).toHaveAttribute("href", "/asset/cardano/First sale");
    expect(screen.getByRole("link", { name: /Alpha/ })).toHaveAccessibleName(/01.*Alpha.*₳42.*₳9007\.2t.*2/);
    expect(screen.getByRole("link", { name: /First sale/ })).toHaveAccessibleName(/01.*First sale.*Aggro.*₳150/);
    expect(screen.getByLabelText("Volume ₳9007.2t")).toBeInTheDocument();
    expect(screen.getAllByLabelText("Floor ₳42")).toHaveLength(2);
    expect(screen.queryByTestId("home-market-feature")).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Next collection" })).not.toBeInTheDocument();
  });
  it("follows shared range and chain for both tables while keeping global totals fixed", () => {
    setup();
    fireEvent.click(screen.getByTestId("chain-filter-cardano"));
    expect(screen.queryByRole("link", { name: /Other chain/ })).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("radio", { name: "7d" }));
    expect(screen.getByLabelText("Shared filters")).toHaveTextContent("7:cardano");
    expect(screen.getByRole("link", { name: /Week sale/ })).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: /Alpha/ })).not.toBeInTheDocument();
    expect(screen.getByLabelText("Volume ₳210")).toBeInTheDocument();
    expect(within(screen.getByLabelText("Global market totals")).getByText("₳130")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Select test chain" }));
    expect(screen.getByText("No sales in this range.")).toBeInTheDocument();
    expect(screen.getByText("No collections available for this chain.")).toBeInTheDocument();
  });
  it("supports arrow-key range selection and keeps unavailable chains disabled", () => {
    setup();
    screen.getByRole("radio", { name: "24h" }).focus();
    fireEvent.keyDown(screen.getByRole("radio", { name: "24h" }), { key: "ArrowRight" });
    expect(screen.getByRole("radio", { name: "7d" })).toHaveAttribute("aria-checked", "true");
    expect(screen.getByTestId("chain-filter-midnight")).toBeDisabled();
  });
  it("limits each actual ranking to ten rows", () => {
    setup({ windows: { ...empty, 1: Array.from({ length: 12 }, (_, index) => row(collection(`Collection ${index}`, `${index}`), "1000000")) }, salesWindows: { ...empty, 1: Array.from({ length: 12 }, (_, index) => sale(`Sale ${index}`)) } });
    expect(within(screen.getByTestId("home-top-sales")).getAllByRole("listitem")).toHaveLength(10);
    expect(within(screen.getByTestId("home-collections")).getAllByRole("listitem")).toHaveLength(10);
  });
  it("uses an unranked catalog fallback without inventing volume or sales", () => {
    setup({ windows: empty });
    const catalog = screen.getByTestId("home-collections");
    expect(within(catalog).getByRole("heading", { name: "Collections" })).toBeInTheDocument();
    expect(within(catalog).queryByText("Volume")).not.toBeInTheDocument();
    expect(within(catalog).queryByText("Sales")).not.toBeInTheDocument();
    expect(within(catalog).queryByText("01")).not.toBeInTheDocument();
    expect(within(catalog).getByRole("link", { name: /Alpha/ })).toBeInTheDocument();
  });
  it("distinguishes unavailable fallback with retry from genuine emptiness", () => {
    const { unmount } = setup({ windows: empty, salesWindows: empty, collections: [], catalogUnavailable: true });
    expect(screen.getByRole("alert")).toHaveTextContent("Collections are temporarily unavailable.");
    expect(screen.getByRole("button", { name: "Try again" })).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Explore collections" })).toHaveAttribute("href", "/collections");
    unmount();
    setup({ windows: empty, salesWindows: empty, collections: [] });
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    expect(screen.getByText("No collections available for this chain.")).toBeInTheDocument();
  });
  it("preserves unknown totals as unknown and real zero totals as zero", () => {
    const { unmount } = setup({ stats: { volume24hLovelace: null, offerTvlLovelace: null, listingCount: null, collectionCount: null } });
    expect(within(screen.getByLabelText("Global market totals")).getAllByText("—")).toHaveLength(4);
    unmount();
    setup({ stats: { volume24hLovelace: "0", offerTvlLovelace: "0", listingCount: 0, collectionCount: 0 } });
    expect(within(screen.getByLabelText("Global market totals")).queryByText("—")).not.toBeInTheDocument();
  });
  it("keeps canonical navigation and data available after a thumbnail error", () => {
    setup();
    const link = screen.getByRole("link", { name: /Alpha/ });
    fireEvent.error(within(link).getByRole("img", { name: "Alpha logo" }));
    expect(within(link).getByRole("status", { name: "Alpha logo unavailable" })).toBeInTheDocument();
    expect(link).toHaveAttribute("href", "/collections/cardano/aa");
    expect(within(link).getByLabelText("Floor ₳42")).toBeInTheDocument();
  });
});
