import { afterEach, describe, expect, it } from "vitest";
import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import type { CollectionRecord, Sale } from "@aggro/types";
import { HomePageFeeds } from "./home-page-feeds";
import { HomeMarket } from "./home-market";
import { useHomeFeedFilters } from "./home-feed-filters";
import type { RankedCollection } from "@/lib/catalog-types";
import { TradingContext, TRADING_CHECKING_MESSAGE, TRADING_RELEASE_PENDING_MESSAGE } from "./trading-context";
import { MarketHeartbeat } from "./market-heartbeat";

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
});

describe("HomeMarket before trading opens", () => {
  const quiet = { volume24hLovelace: "0", offerTvlLovelace: "0", listingCount: 406, collectionCount: 35690 };
  const render_ = (message: string | null, props: Partial<Parameters<typeof HomeMarket>[0]> = {}) => render(
    <TradingContext.Provider value={message}><HomePageFeeds><HomeMarket windows={empty} salesWindows={empty} mintImages={{}} stats={quiet} {...props} /></HomePageFeeds></TradingContext.Provider>,
  );

  it("collapses the offline pill, zero totals and empty rankings into one Trading opens soon state", () => {
    render_(TRADING_RELEASE_PENDING_MESSAGE);
    const hero = screen.getByTestId("home-market-hero");
    expect(hero).toHaveAttribute("data-state", "quiet");
    expect(within(hero).getByTestId("trading-opens-soon")).toHaveTextContent("Trading opens soon");
    expect(within(hero).getByTestId("trading-opens-soon")).toHaveAccessibleName(/contract release is being prepared/);
    expect(screen.queryByTestId("live-badge")).not.toBeInTheDocument();
    expect(screen.queryByText("Offline")).not.toBeInTheDocument();
    expect(screen.queryByText("24h volume")).not.toBeInTheDocument();
    expect(screen.queryByText("Offer TVL")).not.toBeInTheDocument();
    expect(screen.queryByText("₳0")).not.toBeInTheDocument();
    expect(screen.queryByTestId("top-sold")).not.toBeInTheDocument();
    expect(screen.queryByTestId("collection-discovery")).not.toBeInTheDocument();
    expect(screen.queryByText("No sales in this range.")).not.toBeInTheDocument();
    expect(screen.getAllByRole("heading", { level: 1 })).toHaveLength(1);
    const totals = within(hero).getByLabelText("Catalog totals");
    expect(totals).toHaveTextContent("Listings406");
    expect(totals).toHaveTextContent("Collections35.69k");
  });

  it("says Checking while readiness is unknown and Trading unavailable for other failures", () => {
    const { unmount } = render_(TRADING_CHECKING_MESSAGE);
    expect(screen.getByTestId("trading-opens-soon")).toHaveTextContent("Checking trading");
    unmount();
    render_("Trading is temporarily unavailable. The public API could not be reached.");
    expect(screen.getByTestId("trading-opens-soon")).toHaveTextContent("Trading unavailable");
  });

  it("keeps the full hero and rankings once trading is available, even with no sales yet", () => {
    render_(null);
    expect(screen.getByTestId("home-market-hero")).not.toHaveAttribute("data-state");
    expect(screen.getByLabelText("Global market totals")).toHaveTextContent("24h volume");
    expect(screen.getByTestId("top-sold")).toBeInTheDocument();
    expect(screen.getByTestId("collection-discovery")).toBeInTheDocument();
  });

  it("keeps the full hero while trading is off if there is sale data to show", () => {
    render_(TRADING_RELEASE_PENDING_MESSAGE, { salesWindows: { ...empty, 1: [sale("Recent sale")] } });
    expect(screen.getByTestId("home-market-hero")).not.toHaveAttribute("data-state");
    expect(screen.getByRole("link", { name: /Recent sale/ })).toBeInTheDocument();
    cleanup();
    render_(TRADING_RELEASE_PENDING_MESSAGE, { stats: { ...quiet, volume24hLovelace: "130000000" } });
    expect(screen.getByTestId("home-market-hero")).not.toHaveAttribute("data-state");
  });

  it("draws the heartbeat line only while live", () => {
    const { unmount } = render(<TradingContext.Provider value={TRADING_RELEASE_PENDING_MESSAGE}><MarketHeartbeat /></TradingContext.Provider>);
    expect(screen.getByTestId("live-badge")).toHaveTextContent("Offline");
    expect(screen.getByTestId("live-badge").querySelector("svg")).toBeNull();
    unmount();
    render(<TradingContext.Provider value={null}><MarketHeartbeat /></TradingContext.Provider>);
    expect(screen.getByTestId("live-badge").querySelector("svg")).not.toBeNull();
  });
});
