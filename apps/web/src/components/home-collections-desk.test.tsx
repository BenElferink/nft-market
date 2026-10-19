import { afterEach, describe, expect, it } from "vitest";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { TopCollectionsDesk } from "./top-collections-desk";
import type { CollectionRecord } from "@aggro/types";
import type { RankedCollection } from "@/lib/catalog-types";

afterEach(cleanup);

function collection(title: string, policyId: string): CollectionRecord {
  return {
    policyId,
    chain: "cardano",
    title,
    description: "",
    logo: "",
    banner: "",
    socials: {},
    ownerAddress: "addr",
    royaltyBps: 0,
    floorLovelace: "42000000",
    bestBidLovelace: "35000000",
    assetCount: 5,
    volumeLovelace: "1000000000",
  };
}

function row(title: string, policyId: string, salesCount: number, volumeLovelace: string): RankedCollection {
  return { collection: collection(title, policyId), salesCount, volumeLovelace };
}

function renderListDesk(windows: Record<1 | 7 | 30 | 90, RankedCollection[]>) {
  return render(
    <TopCollectionsDesk
      windows={windows}
      defaultView="list"
      showAllLink
      testId="collection-discovery"
      filterTestIdPrefix="home-collections"
      listTestId="home-collections-list"
    />,
  );
}

describe("TopCollectionsDesk list presentation", () => {
  it("shows an empty range copy and keeps list ranks neutral", () => {
    const { rerender } = renderListDesk({ 1: [], 7: [], 30: [], 90: [] });
    expect(screen.getByText("No collections sold in this range.")).toHaveClass("text-muted");
    rerender(
      <TopCollectionsDesk
        windows={{
          1: [row("Heroes", "aa", 4, "210000000"), row("Ion", "cc", 3, "160000000")],
          7: [row("Heroes", "aa", 5, "500000000"), row("Relics", "bb", 3, "300000000")],
          30: [row("Relics", "bb", 4, "900000000")],
          90: [row("Relics", "bb", 4, "900000000")],
        }}
        defaultView="list"
        showAllLink
        testId="collection-discovery"
        filterTestIdPrefix="home-collections"
        listTestId="home-collections-list"
      />,
    );
    const ranks = screen.getAllByTestId("collection-row").map((node) => node.querySelector(".tabular"));
    expect(ranks[0]).toHaveClass("text-muted");
    expect(ranks[1]).toHaveClass("text-muted");
    expect(screen.getByText("Heroes")).toHaveClass("truncate");
    fireEvent.click(screen.getByTestId("home-collections-filters-open"));
    expect(screen.getByTestId("home-collections-filters-drawer")).toBeInTheDocument();
    expect(screen.getByTestId("chain-filter-all")).toHaveAttribute("aria-checked", "true");
    expect(screen.getByTestId("chain-filter-midnight")).toBeDisabled();
  });

  it("defaults to list view and can switch to carousel", () => {
    renderListDesk({
      1: [row("Heroes", "aa", 4, "210000000"), row("Ion", "cc", 3, "160000000")],
      7: [row("Heroes", "aa", 5, "500000000"), row("Relics", "bb", 3, "300000000")],
      30: [row("Relics", "bb", 4, "900000000")],
      90: [row("Relics", "bb", 4, "900000000")],
    });
    expect(screen.getByRole("heading", { name: "Top collections" })).toBeInTheDocument();
    expect(screen.getByText("Top 10 by volume in the last 24 hours.")).toBeInTheDocument();
    expect(screen.getByTestId("home-collections-list")).toBeInTheDocument();
    expect(screen.queryByTestId("collection-discovery-carousel")).not.toBeInTheDocument();
    expect(screen.getByRole("radio", { name: "List" })).toHaveAttribute("aria-checked", "true");
    fireEvent.click(screen.getByRole("radio", { name: "Carousel" }));
    expect(screen.getByTestId("collection-discovery-carousel")).toHaveClass("sale-carousel");
    expect(screen.queryByTestId("home-collections-list")).not.toBeInTheDocument();
  });

  it("pins the selected range in list view", () => {
    renderListDesk({
      1: [row("Heroes", "aa", 4, "210000000"), row("Ion", "cc", 3, "160000000")],
      7: [row("Heroes", "aa", 5, "500000000"), row("Relics", "bb", 3, "300000000")],
      30: [row("Relics", "bb", 4, "900000000")],
      90: [row("Relics", "bb", 4, "900000000")],
    });
    expect(screen.getByText("Heroes")).toBeInTheDocument();
    expect(screen.getByText("4 sales")).toBeInTheDocument();
    expect(screen.getAllByText("Floor").length).toBeGreaterThan(0);
    expect(screen.getAllByText("₳42").length).toBeGreaterThan(0);
    expect(screen.getAllByText("Volume").length).toBeGreaterThan(0);
    expect(screen.getAllByText("₳210").length).toBeGreaterThan(0);
    expect(screen.queryByText("₳1k")).not.toBeInTheDocument();
    expect(screen.queryByText("Royalty")).not.toBeInTheDocument();
    expect(screen.queryByText(/assets/i)).not.toBeInTheDocument();
    expect(screen.queryByText(/bid/i)).not.toBeInTheDocument();
    expect(screen.queryByText(/pool/i)).not.toBeInTheDocument();
    expect(screen.getAllByTestId("chain-list-quote")[0]).toHaveAttribute("data-chain", "cardano");
    expect(
      screen.getAllByTestId("collection-quotes")[0]?.parentElement?.nextElementSibling,
    ).toHaveAttribute("data-testid", "chain-list-quote");
    fireEvent.click(screen.getByTestId("home-collections-filters-open"));
    fireEvent.click(screen.getByTestId("chain-filter-cardano"));
    fireEvent.click(screen.getByRole("button", { name: "Done" }));
    expect(screen.queryByTestId("chain-list-quote")).not.toBeInTheDocument();
    fireEvent.click(screen.getByTestId("home-collections-filters-open"));
    fireEvent.click(screen.getByTestId("chain-filter-all"));
    fireEvent.click(screen.getByRole("button", { name: "Done" }));
    expect(screen.getAllByTestId("chain-list-quote")[0]).toHaveAttribute("data-chain", "cardano");
    expect(screen.queryByText("Relics")).not.toBeInTheDocument();
    expect(screen.queryByText("5 sales")).not.toBeInTheDocument();

    fireEvent.click(screen.getByTestId("home-collections-filters-open"));
    fireEvent.click(screen.getByRole("radio", { name: "7d" }));
    fireEvent.click(screen.getByRole("button", { name: "Done" }));
    expect(screen.getByText("Relics")).toBeInTheDocument();
    expect(screen.getByText("5 sales")).toBeInTheDocument();
    expect(screen.getAllByText("₳500").length).toBeGreaterThan(0);
    expect(screen.queryByText("₳210")).not.toBeInTheDocument();
    expect(screen.getByText("Top 10 by volume in the last 7 days.")).toBeInTheDocument();
  });

  it("keeps list ranks neutral and empties quietly", () => {
    const { rerender } = renderListDesk({
      1: [row("Heroes", "aa", 1, "1"), row("Ion", "cc", 1, "1"), row("Relics", "bb", 1, "1")],
      7: [],
      30: [],
      90: [],
    });
    const ranks = screen.getAllByTestId("collection-row").map((rowNode) => rowNode.querySelector(".w-6"));
    expect(ranks[0]).toHaveClass("text-muted");
    expect(ranks[1]).toHaveClass("text-muted");
    expect(ranks[2]).toHaveClass("text-muted");
    expect(screen.getByText("Heroes")).toHaveClass("truncate");
    rerender(
      <TopCollectionsDesk
        windows={{ 1: [], 7: [], 30: [], 90: [] }}
        defaultView="list"
        showAllLink
        testId="collection-discovery"
        filterTestIdPrefix="home-collections"
        listTestId="home-collections-list"
      />,
    );
    expect(screen.getByText("No collections sold in this range.")).toHaveClass("text-muted");
  });
});
