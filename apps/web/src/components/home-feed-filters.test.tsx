import { afterEach, describe, expect, it } from "vitest";
import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { HomePageFeeds } from "./home-page-feeds";
import { TopSoldDesk } from "./top-sold-desk";
import { TopCollectionsDesk } from "./top-collections-desk";
import { ListingExplorer } from "./catalog-desks";
import type { Sale } from "@aggro/types";
import {
  useActivityRange,
  useActivityRangeClear,
  useFeedChainFilter,
  useFeedRange,
} from "./home-feed-filters";

afterEach(cleanup);

const now = Date.parse("2026-09-21T12:00:00.000Z");

function sale(
  name: string,
  unit: string,
  price: string,
  hoursAgo: number,
): Sale {
  return {
    id: unit,
    venue: "aggro",
    chain: "cardano",
    asset: {
      quantity: "1",
      policyId: "aa",
      assetName: unit,
      unit,
    },
    name,
    image: "",
    priceLovelace: price,
    soldAt: new Date(now - hoursAgo * 3_600_000).toISOString(),
    collectionPolicyId: "aa",
  };
}

const emptyWindows = { 1: [], 7: [], 30: [], 90: [] };

describe("HomePageFeeds", () => {
  it("uses one visible timeframe for both homepage rankings, with a shared chain", () => {
    render(<HomePageFeeds>
      <TopSoldDesk homepage windows={{ ...emptyWindows, 1: [sale("Today", "today", "1000000", 1)], 7: [sale("Week", "week", "2000000", 40)] }} />
      <TopCollectionsDesk homepage windows={emptyWindows} />
    </HomePageFeeds>);
    expect(screen.getAllByRole("radiogroup", { name: "Timeframe for both rankings" })).toHaveLength(1);
    expect(screen.getByRole("radio", { name: "24h" })).toHaveAttribute("aria-checked", "true");
    expect(screen.queryByRole("radio", { name: "List" })).not.toBeInTheDocument();
    expect(screen.queryByTestId("top-sold-filters-open")).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("radio", { name: "7d" }));
    expect(screen.getByText("Week")).toBeInTheDocument();
    expect(screen.queryByText("Today")).not.toBeInTheDocument();
    expect(screen.getByText("Top 10 unique sales by price in the last 7 days.")).toBeInTheDocument();
    expect(screen.getByText("Top 10 by volume in the last 7 days.")).toBeInTheDocument();
    fireEvent.click(within(screen.getByRole("radiogroup", { name: "Homepage chain" })).getByRole("radio", { name: "Cardano" }));
    expect(screen.getByTestId("home-chain-filter-cardano")).toHaveAttribute("aria-checked", "true");
  });

  it("keeps chain and ranking range in sync across ranked desks", () => {
    render(
      <HomePageFeeds>
        <TopSoldDesk
          windows={{ ...emptyWindows, 1: [sale("Delta", "delta", "1", 3)] }}
        />
        <TopCollectionsDesk
          windows={emptyWindows}
          defaultView="list"
          testId="collection-discovery"
          filterTestIdPrefix="home-collections"
          listTestId="home-collections-list"
        />
        <ListingExplorer listings={[]} tools={false} title="Live listings" />
      </HomePageFeeds>,
    );

    fireEvent.click(screen.getByTestId("top-sold-filters-open"));
    fireEvent.click(screen.getByRole("radio", { name: "7d" }));
    fireEvent.click(screen.getByRole("button", { name: "Done" }));

    fireEvent.click(screen.getByTestId("home-collections-filters-open"));
    expect(screen.getByRole("radio", { name: "7d" })).toHaveAttribute(
      "aria-checked",
      "true",
    );

    fireEvent.click(screen.getByRole("button", { name: "Close drawer" }));
    fireEvent.click(screen.getByTestId("listing-filters-open"));
    expect(screen.queryByRole("radio", { name: "7d" })).not.toBeInTheDocument();

    fireEvent.click(screen.getByTestId("chain-filter-cardano"));
    fireEvent.click(screen.getByRole("button", { name: "Done" }));

    fireEvent.click(screen.getByTestId("top-sold-filters-open"));
    expect(screen.getByTestId("chain-filter-cardano")).toHaveAttribute(
      "aria-checked",
      "true",
    );
  });
  it("shares activity time between panels independently of rankings and resets only its own range plus chain", () => {
    function Controls({ id }: { id: string }) {
      const [ranking, setRanking] = useFeedRange();
      const [activity, setActivity] = useActivityRange();
      const [chain, setChain] = useFeedChainFilter();
      const clear = useActivityRangeClear(() => {
        setChain(undefined);
        setActivity("all");
      });
      return (
        <div>
          <output data-testid={id}>
            {ranking}:{activity}:{chain ?? "all"}
          </output>
          <button onClick={() => setRanking(30)}>Ranking {id}</button>
          <button onClick={() => setActivity(7)}>Activity {id}</button>
          <button onClick={() => setChain("cardano")}>Chain {id}</button>
          <button onClick={clear}>Clear {id}</button>
        </div>
      );
    }
    render(
      <HomePageFeeds>
        <Controls id="listings" />
        <Controls id="sales" />
      </HomePageFeeds>,
    );
    expect(screen.getByTestId("listings")).toHaveTextContent("1:all:all");
    expect(screen.getByTestId("sales")).toHaveTextContent("1:all:all");
    fireEvent.click(screen.getByRole("button", { name: "Ranking listings" }));
    expect(screen.getByTestId("sales")).toHaveTextContent("30:all:all");
    fireEvent.click(screen.getByRole("button", { name: "Activity sales" }));
    fireEvent.click(screen.getByRole("button", { name: "Chain sales" }));
    expect(screen.getByTestId("listings")).toHaveTextContent("30:7:cardano");
    fireEvent.click(screen.getByRole("button", { name: "Clear listings" }));
    expect(screen.getByTestId("sales")).toHaveTextContent("30:all:all");
    expect(screen.getByTestId("listings")).toHaveTextContent("30:all:all");
  });
});
