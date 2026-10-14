import { afterEach, describe, expect, it } from "vitest";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { HomePageFeeds } from "./home-page-feeds";
import { TopSoldDesk } from "./top-sold-desk";
import { TopCollectionsDesk } from "./top-collections-desk";
import { ListingExplorer } from "./catalog-desks";
import type { Sale } from "@aggro/types";

afterEach(cleanup);

const now = Date.parse("2026-09-21T12:00:00.000Z");

function sale(name: string, unit: string, price: string, hoursAgo: number): Sale {
  return {
    id: unit,
    venue: "aggro",
    chain: "cardano",
    asset: {
      quantity: "1", policyId: "aa", assetName: unit, unit },
    name,
    image: "",
    priceLovelace: price,
    soldAt: new Date(now - hoursAgo * 3_600_000).toISOString(),
    collectionPolicyId: "aa",
  };
}

const emptyWindows = { 1: [], 7: [], 30: [], 90: [] };

describe("HomePageFeeds", () => {
  it("keeps chain and time range in sync across activity feeds", () => {
    render(
      <HomePageFeeds>
        <TopSoldDesk windows={{ ...emptyWindows, 1: [sale("Delta", "delta", "1", 3)] }} />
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
    expect(screen.getByRole("radio", { name: "7d" })).toHaveAttribute("aria-checked", "true");

    fireEvent.click(screen.getByRole("button", { name: "Close drawer" }));
    fireEvent.click(screen.getByTestId("listing-filters-open"));
    expect(screen.queryByRole("radio", { name: "7d" })).not.toBeInTheDocument();

    fireEvent.click(screen.getByTestId("chain-filter-cardano"));
    fireEvent.click(screen.getByRole("button", { name: "Done" }));

    fireEvent.click(screen.getByTestId("top-sold-filters-open"));
    expect(screen.getByTestId("chain-filter-cardano")).toHaveAttribute("aria-checked", "true");
  });
});
