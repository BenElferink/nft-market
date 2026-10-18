import { afterEach, describe, expect, it, vi } from "vitest";
import {
  cleanup,
  fireEvent,
  render,
  screen,
  within,
} from "@testing-library/react";
import type { Listing } from "@aggro/types";
import { MarketFeed } from "./market-feed";
import { HomePageFeeds } from "./home-page-feeds";
import {
  useFeedRange,
  useFeedChainFilter,
  useActivityRange,
} from "./home-feed-filters";

afterEach(cleanup);
const asOf = Date.parse("2026-10-17T12:00:00Z");
const row = (
  name: string,
  venue: Listing["venue"] = "aggro",
  days = 0,
): Listing => ({
  id: name,
  name,
  venue,
  image: "",
  asset: { unit: name, policyId: "aa", assetName: "01", quantity: "1" },
  seller: "seller",
  priceLovelace: "1000000",
  utxo: { txHash: "ab", index: 0 },
  collectionPolicyId: "aa",
  listedAt: new Date(asOf - days * 86_400_000).toISOString(),
});
function SharedState() {
  const [ranking, setRanking] = useFeedRange();
  const [range] = useActivityRange();
  const [chain] = useFeedChainFilter();
  return (
    <output data-testid="shared">
      {ranking}:{range}:{chain ?? "all"}
      <button onClick={() => setRanking(7)}>Rank week</button>
    </output>
  );
}
const items = [row("Alpha"), row("Beta", "jpg-v3"), row("Week", "aggro", 2)];
function feed(title = "Live listings", testId = "live-listings", data = items) {
  return (
    <MarketFeed
      title={title}
      testId={testId}
      items={data}
      asOf={asOf}
      onRefresh={vi.fn()}
      source="Available history."
      empty="Nothing supplied yet."
      render={(item) => <p>{item.name}</p>}
    />
  );
}

describe("shared compact market feed controls and states", () => {
  it("keeps queries and venues local while sharing chain/range, and explains Clear semantics", () => {
    render(
      <HomePageFeeds>
        <SharedState />
        {feed()}
        {feed("Recent sales", "recent-sales")}
      </HomePageFeeds>,
    );
    fireEvent.click(screen.getByRole("button", { name: "Rank week" }));
    const listings = within(
      screen.getByRole("region", { name: "Live listings" }),
    );
    const sales = within(screen.getByRole("region", { name: "Recent sales" }));
    fireEvent.change(listings.getByRole("searchbox"), {
      target: { value: "Beta" },
    });
    expect(listings.queryByText("Alpha")).not.toBeInTheDocument();
    expect(sales.getByText("Alpha")).toBeInTheDocument();
    fireEvent.click(screen.getByTestId("live-listings-filters-open"));
    fireEvent.click(screen.getByRole("radio", { name: "7d" }));
    fireEvent.click(screen.getByTestId("chain-filter-cardano"));
    fireEvent.click(screen.getByTestId("live-listings-venue"));
    fireEvent.click(screen.getByRole("option", { name: "JPG Store" }));
    expect(screen.getByText(/Search and venue apply here/)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Done" }));
    expect(sales.getByText("Week")).toBeInTheDocument();
    fireEvent.click(screen.getByTestId("recent-sales-filters-open"));
    expect(screen.getByTestId("recent-sales-venue")).toHaveAttribute(
      "data-value",
      "all",
    );
    expect(screen.getByRole("radio", { name: "7d" })).toHaveAttribute(
      "aria-checked",
      "true",
    );
    fireEvent.click(screen.getByRole("button", { name: "Done" }));
    fireEvent.click(screen.getByTestId("live-listings-filters-open"));
    fireEvent.click(screen.getByRole("button", { name: "Clear", exact: true }));
    fireEvent.click(screen.getByRole("button", { name: "Done" }));
    expect(listings.getByRole("searchbox")).toHaveValue("");
    expect(screen.getByTestId("shared")).toHaveTextContent("7:all:all");
    expect(listings.getByText("Alpha")).toBeInTheDocument();
  });
  it("uses the same no-match recovery and truthful complete count for all loaded rows", () => {
    const data = Array.from({ length: 300 }, (_, index) =>
      row(`Asset ${index}`),
    );
    render(feed("Live listings", "live-listings", data));
    expect(screen.getByTestId("virtual-list")).toHaveAttribute(
      "data-total",
      "300",
    );
    expect(
      Number(screen.getByTestId("virtual-list").getAttribute("data-mounted")),
    ).toBeLessThan(300);
    expect(
      screen.getByRole("region", { name: "Live listings results" }),
    ).toHaveAttribute("tabindex", "0");
    expect(screen.getByTestId("live-listings-end")).toHaveTextContent(
      "300 results",
    );
    fireEvent.change(screen.getByRole("searchbox"), {
      target: { value: "missing" },
    });
    expect(
      screen.getByText("No results match these filters."),
    ).toBeInTheDocument();
    expect(screen.getByTestId("live-listings-end")).toHaveTextContent(
      "0 results",
    );
    fireEvent.click(
      screen.getByRole("button", { name: "Clear panel filters" }),
    );
    expect(screen.getByTestId("virtual-list")).toHaveAttribute(
      "data-total",
      "300",
    );
  });
  it("distinguishes no supplied data, no matching time window, undated rows and an API failure", () => {
    const view = render(feed("Recent sales", "recent-sales", []));
    expect(screen.getByText("Nothing supplied yet.")).toBeInTheDocument();
    view.rerender(
      feed("Recent sales", "recent-sales", [
        { ...row("Undated"), listedAt: undefined },
      ]),
    );
    expect(screen.getByText("Undated")).toBeInTheDocument();
    expect(
      screen.queryByText("1 undated result omitted."),
    ).not.toBeInTheDocument();
    fireEvent.click(screen.getByTestId("recent-sales-filters-open"));
    fireEvent.click(screen.getByRole("radio", { name: "24h" }));
    fireEvent.click(screen.getByRole("button", { name: "Done" }));
    expect(
      screen.getByText("No results match these filters."),
    ).toBeInTheDocument();
    expect(screen.getByText("1 undated result omitted.")).toBeInTheDocument();
    view.rerender(
      <MarketFeed
        title="Recent sales"
        testId="recent-sales"
        items={[]}
        asOf={asOf}
        onRefresh={vi.fn()}
        source="History."
        empty="Nothing supplied yet."
        error
        render={() => null}
      />,
    );
    expect(screen.getByRole("alert")).toHaveTextContent(
      "Recent sales are temporarily unavailable.",
    );
    expect(screen.queryByText("Nothing supplied yet.")).not.toBeInTheDocument();
    expect(screen.queryByTestId("recent-sales-end")).not.toBeInTheDocument();
  });
});
