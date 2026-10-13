import { afterEach, describe, expect, it } from "vitest";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { TopSoldDesk } from "./top-sold-desk";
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

const delta = sale("Delta", "delta", "210000000", 3);
const charlie = sale("Charlie", "charlie", "300000000", 40);
const relic = sale("Relic #1", "relic", "400000000", 200);

describe("TopSoldDesk", () => {
  it("shows an empty range copy and ranks the first sale in accent", () => {
    const { rerender } = render(
      <TopSoldDesk windows={{ 1: [], 7: [], 30: [], 90: [] }} />,
    );
    expect(screen.getByText("No sales in this range.")).toHaveClass("text-muted");
    expect(screen.queryByTestId("top-sold-carousel")).not.toBeInTheDocument();
    rerender(
      <TopSoldDesk
        windows={{
          1: [delta],
          7: [charlie, delta],
          30: [relic, charlie, delta],
          90: [relic, charlie, delta],
        }}
      />,
    );
    expect(screen.getByTestId("top-sold-carousel")).toHaveClass("sale-carousel");
    expect(screen.getByText("#1")).toHaveClass("chip-accent");
    expect(screen.getByTestId("sale-sold-at")).toHaveClass("uppercase", "text-muted");
    expect(screen.getByTestId("sale-sold-at")).toHaveTextContent(/ago$/);
    expect(screen.getByTestId("sale-price-quote")).toHaveAttribute(
      "data-chain",
      "cardano",
    );
    expect(screen.getByTestId("sale-price-quote").parentElement).toHaveClass(
      "market-quotes",
      "sale-quote-group",
    );
    expect(screen.getByText("Sold for")).toBeInTheDocument();
    expect(screen.getByText("₳210")).toHaveClass(
      "sale-price-value",
      "tabular",
    );
    fireEvent.click(screen.getByTestId("top-sold-filters-open"));
    expect(screen.getByTestId("top-sold-filters-drawer")).toBeInTheDocument();
    expect(screen.getByTestId("chain-filter-all")).toHaveAttribute("aria-checked", "true");
    expect(screen.getByTestId("chain-filter-midnight")).toBeDisabled();
    expect(screen.getByTestId("venue-badge")).toHaveAttribute("data-chain", "cardano");
    expect(screen.getByText("#1").parentElement).toHaveClass("absolute", "left-2", "top-2");
    expect(screen.getByTestId("listing-badges")).toHaveAttribute("data-stacked", "true");
    expect(screen.getByTestId("listing-badges")).toHaveClass("flex-col", "items-end");
    expect(screen.getByTestId("listing-badges").parentElement).toHaveClass("absolute", "right-2", "top-2");
  });

  it("pins the selected range and stays in the carousel", () => {
    render(
      <TopSoldDesk
        windows={{
          1: [delta],
          7: [charlie, delta],
          30: [relic, charlie, delta],
          90: [relic, charlie, delta],
        }}
      />,
    );
    expect(screen.getByTestId("top-sold-carousel")).toBeInTheDocument();
    expect(screen.getByRole("heading", { name: "Top sold" })).toBeInTheDocument();
    expect(screen.getByText("Top 10 unique sales by price in the last 24 hours.")).toBeInTheDocument();
    expect(screen.getByText("Delta")).toBeInTheDocument();
    expect(screen.queryByText("Charlie")).not.toBeInTheDocument();
    expect(screen.getByRole("radio", { name: "Carousel" })).toHaveAttribute("aria-checked", "true");
    expect(screen.queryByTestId("top-sold-list")).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("radio", { name: "List" }));
    expect(screen.getByTestId("top-sold-list")).toBeInTheDocument();
    expect(screen.queryByTestId("top-sold-carousel")).not.toBeInTheDocument();
    expect(screen.queryByTestId("listing-badges")).not.toBeInTheDocument();
    expect(screen.getByTestId("chain-list-quote")).toHaveAttribute("data-chain", "cardano");
    expect(screen.getByTestId("sale-sold-at")).toHaveClass("ranked-list-quote");
    expect(screen.getByTestId("sale-sold-at").querySelector(".ranked-list-quote-label")).toHaveTextContent(
      "Sold",
    );
    expect(screen.getByTestId("sale-price-quote")).toHaveAttribute(
      "data-size",
      "compact",
    );
    expect(screen.getByTestId("sale-price-quote").parentElement).toHaveClass(
      "sale-quote-group-compact",
    );
    const saleRow = screen.getByTestId("sale-row");
    expect(saleRow).toHaveTextContent("₳210");
    expect(screen.getByTestId("sale-vendor")).toHaveTextContent("Aggro");
    expect(screen.getByTestId("sale-vendor")).not.toHaveTextContent("₳210");
    expect(
      Array.from(
        saleRow.querySelectorAll(
          '[data-testid="sale-price-quote"], [data-testid="sale-sold-at"]',
        ),
      ).map((quote) => quote.getAttribute("data-testid")),
    ).toEqual(["sale-price-quote", "sale-sold-at"]);

    fireEvent.click(screen.getByTestId("top-sold-filters-open"));
    fireEvent.click(screen.getByRole("radio", { name: "7d" }));
    fireEvent.click(screen.getByRole("button", { name: "Done" }));
    expect(screen.getByText("Charlie")).toBeInTheDocument();
    expect(screen.getByTestId("top-sold-list")).toBeInTheDocument();
    expect(screen.getByText("Top 10 unique sales by price in the last 7 days.")).toBeInTheDocument();
  });

  it("ranks the first tile in accent and snaps the carousel", () => {
    render(
      <TopSoldDesk
        windows={{
          1: [delta, charlie],
          7: [],
          30: [],
          90: [],
        }}
      />,
    );
    expect(screen.getByTestId("top-sold-carousel")).toHaveClass("sale-carousel");
    expect(screen.getByText("#1")).toHaveClass("chip-accent");
    expect(screen.getAllByTestId("sale-sold-at")[0]).toHaveClass("uppercase", "text-muted");
    expect(screen.getAllByTestId("sale-card")[0]).toHaveClass("glass", "overflow-hidden");
  });

  it("shows a quiet empty range", () => {
    render(<TopSoldDesk windows={{ 1: [], 7: [], 30: [], 90: [] }} />);
    expect(screen.getByText("No sales in this range.")).toHaveClass("text-muted");
  });

  it("hides reserved-chain sales when Cardano is selected", () => {
    const ordinal: Sale = {
      ...delta,
      id: "ord",
      name: "Ordinal",
      chain: "midnight",
    };
    render(
      <TopSoldDesk
        windows={{
          1: [delta, ordinal],
          7: [],
          30: [],
          90: [],
        }}
      />,
    );
    expect(screen.getByText("Delta")).toBeInTheDocument();
    expect(screen.getByText("Ordinal")).toBeInTheDocument();
    fireEvent.click(screen.getByTestId("top-sold-filters-open"));
    fireEvent.click(screen.getByTestId("chain-filter-cardano"));
    fireEvent.click(screen.getByRole("button", { name: "Done" }));
    expect(screen.getByText("Delta")).toBeInTheDocument();
    expect(screen.queryByText("Ordinal")).not.toBeInTheDocument();
    expect(screen.getByTestId("venue-badge")).toHaveAttribute("data-chain", "cardano");
    expect(screen.queryByTestId("chain-badge")).not.toBeInTheDocument();
    fireEvent.click(screen.getByTestId("top-sold-filters-open"));
    expect(screen.getByTestId("chain-filter-midnight")).toBeDisabled();
  });
});
