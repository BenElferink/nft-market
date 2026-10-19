import { afterEach, describe, expect, it } from "vitest";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { TopCollectionsDesk } from "./top-collections-desk";
import type { CollectionRecord } from "@aggro/types";
import type { RankedCollection } from "@/lib/catalog-types";
import { HomePageFeeds } from "./home-page-feeds";
import { TopSoldDesk } from "./top-sold-desk";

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

describe("TopCollectionsDesk", () => {
  it("renders a fixed top-ten leaderboard after filtering with window volume and current floor", () => {
    const entries = Array.from({ length: 12 }, (_, i) => row(`Collection ${i + 1}`, `policy-${i}`, i + 1, `${100_000_000 - i * 1_000_000}`));
    entries.unshift({ ...row("Reserved", "reserved", 10, "200000000"), collection: { ...collection("Reserved", "reserved"), chain: "midnight" } });
    render(<HomePageFeeds>
      <TopSoldDesk homepage windows={{ 1: [], 7: [], 30: [], 90: [] }} />
      <TopCollectionsDesk homepage windows={{ 1: entries, 7: [], 30: [], 90: [] }} />
    </HomePageFeeds>);
    fireEvent.click(screen.getByTestId("home-chain-filter-cardano"));
    const links = screen.getAllByTestId("collection-row");
    expect(links).toHaveLength(10);
    expect(links.map((link) => link.querySelector("[aria-label^='Rank']")?.textContent)).toEqual(["1", "2", "3", "4", "5", "6", "7", "8", "9", "10"]);
    expect(links[0]).toHaveTextContent("Collection 1");
    expect(links[0]).toHaveTextContent("1 sale · Floor ₳42");
    expect(links[0]).toHaveTextContent("₳100Volume");
    expect(links[0]).toHaveAttribute("href", "/collections/cardano/policy-0");
    expect(links[0]).toHaveStyle({ "--volume-share": "100%" });
    expect(links[1]).toHaveStyle({ "--volume-share": "99%" });
    expect(screen.queryByText("Reserved")).not.toBeInTheDocument();
    expect(screen.queryByText("Collection 11")).not.toBeInTheDocument();
    expect(screen.getByTestId("top-collections-list")).toHaveClass("collection-leaderboard");
    expect(screen.queryByTestId("top-collections-view")).not.toBeInTheDocument();
  });

  it("uses the same fixed leaderboard standalone without carousel or list toggles", () => {
    render(<TopCollectionsDesk windows={{
      1: [row("Heroes", "aa", 4, "210000000"), row("Ion", "cc", 3, "160000000")],
      7: [], 30: [], 90: [],
    }} />);
    expect(screen.getByRole("heading", { name: "Top 10 collections" })).toBeInTheDocument();
    expect(screen.getByTestId("top-collections-list")).toHaveClass("collection-leaderboard");
    expect(screen.getAllByTestId("collection-row")).toHaveLength(2);
    expect(screen.getByRole("link", { name: /Heroes/ })).toHaveTextContent("4 sales · Floor ₳42");
    expect(screen.getByRole("link", { name: /Heroes/ })).toHaveTextContent("₳210Volume");
    expect(screen.queryByTestId("top-collections-carousel")).not.toBeInTheDocument();
    expect(screen.queryByRole("radiogroup", { name: "View" })).not.toBeInTheDocument();
    expect(screen.queryByRole("radio", { name: "List" })).not.toBeInTheDocument();
    expect(screen.queryByRole("radio", { name: "Carousel" })).not.toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "All", exact: true })).not.toBeInTheDocument();
  });

  it("keeps standalone chain and timeframe filters and clears their actual state", () => {
    const reserved = { ...row("Reserved", "bb", 2, "100000000"), collection: { ...collection("Reserved", "bb"), chain: "midnight" as const } };
    render(<TopCollectionsDesk windows={{
      1: [row("Heroes", "aa", 4, "210000000"), reserved],
      7: [row("Relics", "cc", 3, "300000000")], 30: [], 90: [],
    }} />);
    expect(screen.getByText("Reserved")).toBeInTheDocument();
    fireEvent.click(screen.getByTestId("top-collections-filters-open"));
    expect(screen.getByRole("button", { name: "Clear" })).toBeDisabled();
    expect(screen.getByTestId("chain-filter-midnight")).toBeDisabled();
    fireEvent.click(screen.getByTestId("chain-filter-cardano"));
    fireEvent.click(screen.getByRole("radio", { name: "7d" }));
    fireEvent.click(screen.getByRole("button", { name: "Done" }));
    expect(screen.getByText("Relics")).toBeInTheDocument();
    expect(screen.queryByText("Heroes")).not.toBeInTheDocument();
    expect(screen.queryByText("Reserved")).not.toBeInTheDocument();
    expect(screen.getByText("Top 10 by volume in the last 7 days.")).toBeInTheDocument();
    fireEvent.click(screen.getByTestId("top-collections-filters-open"));
    fireEvent.click(screen.getByRole("button", { name: "Clear" }));
    expect(screen.getByRole("radio", { name: "24h" })).toHaveAttribute("aria-checked", "true");
    expect(screen.getByTestId("chain-filter-all")).toHaveAttribute("aria-checked", "true");
    expect(screen.getByRole("button", { name: "Clear" })).toBeDisabled();
    fireEvent.click(screen.getByRole("button", { name: "Done" }));
    expect(screen.getByText("Heroes")).toBeInTheDocument();
    expect(screen.getByText("Reserved")).toBeInTheDocument();
    expect(screen.queryByText("Relics")).not.toBeInTheDocument();
    expect(screen.getByTestId("top-collections-list")).toHaveClass("collection-leaderboard");
  });

  it("limits standalone results after chain filtering as well", () => {
    const entries = Array.from({ length: 12 }, (_, i) => row(`Collection ${i + 1}`, `policy-${i}`, i + 1, "1000000"));
    entries.unshift({ ...row("Reserved", "reserved", 10, "2000000"), collection: { ...collection("Reserved", "reserved"), chain: "midnight" } });
    render(<TopCollectionsDesk windows={{ 1: entries, 7: [], 30: [], 90: [] }} />);
    fireEvent.click(screen.getByTestId("top-collections-filters-open"));
    fireEvent.click(screen.getByTestId("chain-filter-cardano"));
    fireEvent.click(screen.getByRole("button", { name: "Done" }));
    expect(screen.getAllByTestId("collection-row")).toHaveLength(10);
    expect(screen.getAllByTestId("collection-row")[9]).toHaveTextContent("Collection 10");
    expect(screen.queryByText("Collection 11")).not.toBeInTheDocument();
  });

  it("keeps empty rankings quiet and handles unknown floors or invalid volume", () => {
    const { rerender } = render(<TopCollectionsDesk windows={{ 1: [], 7: [], 30: [], 90: [] }} />);
    expect(screen.getByText("No collections sold in this range.")).toHaveClass("text-muted");
    expect(screen.queryByTestId("top-collections-list")).not.toBeInTheDocument();
    const missingFloor = { ...row("Heroes", "aa", 1, "bad"), collection: { ...collection("Heroes", "aa"), floorLovelace: undefined } };
    rerender(<TopCollectionsDesk windows={{ 1: [missingFloor], 7: [], 30: [], 90: [] }} />);
    const link = screen.getByRole("link", { name: /Heroes/ });
    expect(link).toHaveTextContent("1 sale · Floor —");
    expect(link).toHaveTextContent("₳0Volume");
    expect(link).toHaveStyle({ "--volume-share": "0%" });
    expect(link).toHaveAttribute("href", "/collections/cardano/aa");
  });
});
