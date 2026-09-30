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

describe("TopCollectionsDesk", () => {
  it("shows an empty range copy and ranks the first tile in accent", () => {
    const { rerender } = render(
      <TopCollectionsDesk windows={{ 1: [], 7: [], 30: [], 90: [] }} />,
    );
    expect(screen.getByText("No collections sold in this range.")).toHaveClass("text-muted");
    expect(screen.queryByTestId("top-collections-carousel")).not.toBeInTheDocument();
    rerender(
      <TopCollectionsDesk
        windows={{
          1: [row("Heroes", "aa", 4, "210000000"), row("Ion", "cc", 3, "160000000")],
          7: [row("Heroes", "aa", 5, "500000000"), row("Relics", "bb", 3, "300000000")],
          30: [row("Relics", "bb", 4, "900000000")],
          90: [row("Relics", "bb", 4, "900000000")],
        }}
      />,
    );
    expect(screen.getByTestId("top-collections-carousel")).toHaveClass("sale-carousel");
    expect(screen.getByText("#1")).toHaveClass("chip-accent");
    expect(screen.getByText("4 sales")).toHaveClass("uppercase", "text-muted");
    expect(screen.getByRole("radio", { name: "Carousel" })).toHaveAttribute("aria-checked", "true");
    fireEvent.click(screen.getByTestId("top-collections-filters-open"));
    expect(screen.getByTestId("top-collections-filters-drawer")).toBeInTheDocument();
    expect(screen.getByTestId("chain-filter-all")).toHaveAttribute("aria-checked", "true");
    expect(screen.getByTestId("chain-filter-midnight")).toBeDisabled();
    expect(screen.getAllByTestId("chain-badge")[0]).toHaveAttribute("data-chain", "cardano");
  });

  it("defaults to carousel and can switch to list", () => {
    render(
      <TopCollectionsDesk
        windows={{
          1: [row("Heroes", "aa", 4, "210000000"), row("Ion", "cc", 3, "160000000")],
          7: [row("Heroes", "aa", 5, "500000000"), row("Relics", "bb", 3, "300000000")],
          30: [row("Relics", "bb", 4, "900000000")],
          90: [row("Relics", "bb", 4, "900000000")],
        }}
      />,
    );
    expect(screen.getByTestId("top-collections-carousel")).toBeInTheDocument();
    expect(screen.getByRole("heading", { name: "Top collections" })).toBeInTheDocument();
    expect(screen.getByText("Top 10 by volume in the last 24 hours.")).toBeInTheDocument();
    expect(screen.getByText("Heroes")).toBeInTheDocument();
    expect(screen.queryByText("Relics")).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("radio", { name: "List" }));
    expect(screen.getByTestId("top-collections-list")).toBeInTheDocument();
    expect(screen.queryByTestId("top-collections-carousel")).not.toBeInTheDocument();
    expect(screen.getAllByTestId("chain-list-quote")[0]).toHaveAttribute("data-chain", "cardano");
    expect(screen.queryByTestId("chain-badge")).not.toBeInTheDocument();

    fireEvent.click(screen.getByTestId("top-collections-filters-open"));
    fireEvent.click(screen.getByRole("radio", { name: "7d" }));
    fireEvent.click(screen.getByRole("button", { name: "Done" }));
    expect(screen.getByText("Relics")).toBeInTheDocument();
    expect(screen.getByTestId("top-collections-list")).toBeInTheDocument();
    expect(screen.getByText("Top 10 by volume in the last 7 days.")).toBeInTheDocument();
  });

  it("hides reserved-chain collections when Cardano is selected", () => {
    render(
      <TopCollectionsDesk
        windows={{
          1: [
            row("Heroes", "aa", 4, "210000000"),
            {
              ...row("Ordinals", "bb", 2, "100000000"),
              collection: { ...collection("Ordinals", "bb"), chain: "midnight" },
            },
          ],
          7: [],
          30: [],
          90: [],
        }}
      />,
    );
    expect(screen.getByText("Heroes")).toBeInTheDocument();
    expect(screen.getByText("Ordinals")).toBeInTheDocument();
    fireEvent.click(screen.getByTestId("top-collections-filters-open"));
    fireEvent.click(screen.getByTestId("chain-filter-cardano"));
    fireEvent.click(screen.getByRole("button", { name: "Done" }));
    expect(screen.getByText("Heroes")).toBeInTheDocument();
    expect(screen.queryByText("Ordinals")).not.toBeInTheDocument();
    expect(screen.queryByTestId("chain-badge")).not.toBeInTheDocument();
  });
});
