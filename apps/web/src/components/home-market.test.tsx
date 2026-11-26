import { afterEach, describe, expect, it } from "vitest";
import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import type { CollectionRecord, Sale } from "@aggro/types";
import { HomePageFeeds } from "./home-page-feeds";
import { HomeMarket } from "./home-market";
import { useHomeFeedFilters } from "./home-feed-filters";
import type { RankedCollection } from "@/lib/catalog-types";

afterEach(() => { cleanup(); window.history.replaceState(null, "", "/"); });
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
  return render(<HomePageFeeds><HomeMarket windows={windows} salesWindows={salesWindows} mintImages={{}} stats={stats} {...props} /><SharedState /></HomePageFeeds>);
}

describe("redesigned HomeMarket with compact hero", () => {
  it("preserves one compact hero and global totals, with rankings and shared controls below", () => {
    setup();
    const hero = screen.getByTestId("home-market-hero");
    expect(within(hero).getByTestId("market-intro")).toBeInTheDocument();
    expect(within(hero).getByLabelText("Global market totals")).toBeInTheDocument();
    expect(within(hero).queryByRole("radiogroup")).not.toBeInTheDocument();
    expect(screen.getAllByRole("heading", { level: 1 })).toHaveLength(1);
    expect(screen.getByRole("radiogroup", { name: "Timeframe for both rankings" })).toBeInTheDocument();
    expect(screen.getByTestId("top-sold").nextElementSibling).toBe(screen.getByTestId("collection-discovery"));
  });
  it("renders artwork-led sales and canonical collection leaderboard links", () => {
    setup();
    expect(screen.getByRole("heading", { name: "Top 10 sold assets" })).toBeInTheDocument();
    expect(screen.getByRole("heading", { name: "Top 10 collections" })).toBeInTheDocument();
    expect(screen.getByRole("link", { name: /Alpha/ })).toHaveAttribute("href", "/collections/cardano/aa");
    expect(screen.getByRole("link", { name: /First sale/ })).toHaveAttribute("href", "/asset/cardano/First sale");
    expect(screen.getAllByTestId("sale-card")).toHaveLength(3);
    expect(screen.getAllByTestId("collection-row")).toHaveLength(2);
    expect(screen.queryByRole("radio", { name: "List" })).not.toBeInTheDocument();
    expect(screen.getByRole("link", { name: /Alpha/ })).toHaveTextContent("Floor ₳42");
  });
  it("follows shared range and chain without changing global totals", () => {
    setup();
    fireEvent.click(screen.getByTestId("home-chain-filter-cardano"));
    expect(screen.queryByRole("link", { name: /Other chain/ })).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("radio", { name: "7d" }));
    expect(screen.getByLabelText("Shared filters")).toHaveTextContent("7:cardano");
    expect(screen.getByRole("link", { name: /Week sale/ })).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: /Alpha/ })).not.toBeInTheDocument();
    expect(within(screen.getByLabelText("Global market totals")).getByText("₳130")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Select test chain" }));
    expect(screen.getByText("No sales in this range.")).toBeInTheDocument();
    expect(screen.getByText("No collections sold in this range.")).toBeInTheDocument();
  });
  it("preserves arrow-key range selection and disabled unavailable chains", () => {
    setup();
    screen.getByRole("radio", { name: "24h" }).focus();
    fireEvent.keyDown(screen.getByRole("radio", { name: "24h" }), { key: "ArrowRight" });
    expect(screen.getByRole("radio", { name: "7d" })).toHaveAttribute("aria-checked", "true");
    expect(screen.getByTestId("home-chain-filter-midnight")).toBeDisabled();
  });
  it("limits actual rankings to ten and keeps empty rankings empty", () => {
    const { unmount } = setup({ windows: { ...empty, 1: Array.from({ length: 12 }, (_, index) => row(collection(`Collection ${index}`, `${index}`), "1000000")) }, salesWindows: { ...empty, 1: Array.from({ length: 12 }, (_, index) => sale(`Sale ${index}`)) } });
    expect(screen.getAllByTestId("sale-card")).toHaveLength(10);
    expect(screen.getAllByTestId("collection-row")).toHaveLength(10);
    unmount();
    setup({ windows: empty, salesWindows: empty });
    expect(screen.getByText("No collections sold in this range.")).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: /Alpha/ })).not.toBeInTheDocument();
  });
  it("preserves unknown totals and real zero totals", () => {
    const { unmount } = setup({ stats: { volume24hLovelace: null, offerTvlLovelace: null, listingCount: null, collectionCount: null } });
    expect(within(screen.getByLabelText("Global market totals")).getAllByText("—")).toHaveLength(4);
    unmount();
    setup({ stats: { volume24hLovelace: "0", offerTvlLovelace: "0", listingCount: 0, collectionCount: 0 } });
    expect(within(screen.getByLabelText("Global market totals")).queryByText("—")).not.toBeInTheDocument();
  });
  it("preserves canonical navigation and data when artwork fails", () => {
    setup();
    const link = screen.getByRole("link", { name: /Alpha/ });
    fireEvent.error(within(link).getByRole("img", { name: "Alpha logo" }));
    expect(within(link).getByRole("status", { name: "Alpha logo unavailable" })).toBeInTheDocument();
    expect(link).toHaveAttribute("href", "/collections/cardano/aa");
    expect(link).toHaveTextContent("Floor ₳42");
  });
  it("opens on all time with a truthful label when no rolling window has a sale", () => {
    const old = sale("Old sale"); old.soldAt = "2022-01-12T10:00:00Z";
    render(<HomePageFeeds initialRange={0}><HomeMarket windows={{ ...empty, 0: [row(alpha, "5000000")] }} salesWindows={{ ...empty, 0: [old] }} mintImages={{}} stats={{ ...stats, volume24hLovelace: "0", lastSaleAt: Date.UTC(2022, 0, 12, 10) }} /></HomePageFeeds>);
    expect(within(screen.getByRole("radiogroup", { name: "Timeframe for both rankings" })).getByRole("radio", { name: "All" })).toHaveAttribute("aria-checked", "true");
    expect(screen.getByText("Top 10 unique sales by price. All recorded sales (through 12 Jan 2022).")).toBeInTheDocument();
    expect(screen.getByText("Top 10 by volume. All recorded sales (through 12 Jan 2022).")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: /Old sale/ })).toBeInTheDocument();
    expect(screen.getByRole("link", { name: /Alpha/ })).toBeInTheDocument();
    expect(screen.queryByText("No sales in this range.")).not.toBeInTheDocument();
  });
  it("keeps the rolling label and the status pill when a rolling window has data", () => {
    setup();
    expect(screen.getByText("Top 10 unique sales by price in the last 24 hours.")).toBeInTheDocument();
    expect(screen.getByTestId("live-badge")).toBeInTheDocument();
    expect(screen.queryByTestId("trading-opens-soon")).not.toBeInTheDocument();
  });
});
