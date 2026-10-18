import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import type { Sale } from "@aggro/types";
import { HomeRecentSales } from "./home-recent-sales";
import { HomePageFeeds } from "./home-page-feeds";
import { useActivityRange } from "./home-feed-filters";

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.unstubAllGlobals();
});
const now = Date.parse("2026-10-17T12:00:00Z");
function sale(name: string, hoursAgo: number, price: string): Sale {
  return {
    id: name,
    name,
    venue: "aggro",
    chain: "cardano",
    collectionPolicyId: "aa",
    asset: { policyId: "aa", assetName: name, unit: name, quantity: "1" },
    priceLovelace: price,
    soldAt: new Date(now - hoursAgo * 3_600_000).toISOString(),
    image: "",
  };
}
function Range() {
  const [, setRange] = useActivityRange();
  return (
    <>
      <button onClick={() => setRange(1)}>Select day</button>
      <button onClick={() => setRange(7)}>Select week</button>
    </>
  );
}
describe("HomeRecentSales", () => {
  it("orders actual catalog sales chronologically and follows the shared range without price ranking", () => {
    vi.useFakeTimers();
    vi.setSystemTime(now);
    render(
      <HomePageFeeds>
        <Range />
        <HomeRecentSales
          asOf={now}
          sales={[
            sale("Older", 2, "999000000"),
            sale("Newest", 1, "1000000"),
            sale("Week", 25, "2000000"),
            sale("Future", -1, "1"),
          ]}
        />
      </HomePageFeeds>,
    );
    expect(screen.getByText("All time")).toBeInTheDocument();
    expect(screen.getByText("Week")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Select day" }));
    expect(
      screen.getAllByTestId("market-sale-row").map((card) => card.textContent),
    ).toEqual([
      expect.stringContaining("Newest"),
      expect.stringContaining("Older"),
    ]);
    expect(screen.queryByText("Week")).not.toBeInTheDocument();
    expect(screen.queryByText("#1")).not.toBeInTheDocument();
    expect(screen.queryByText("Future")).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Select week" }));
    expect(screen.getByText("Week")).toBeInTheDocument();
    expect(screen.getByText("Last 7d")).toBeInTheDocument();
  });
  it("uses the server snapshot at exact boundaries even when the browser clock advances", () => {
    vi.useFakeTimers();
    vi.setSystemTime(now + 48 * 3_600_000);
    const cutoff = sale("At cutoff", 24, "1000000");
    const before = {
      ...sale("Before cutoff", 24, "1000000"),
      soldAt: new Date(now - 86_400_001).toISOString(),
    };
    const future = {
      ...sale("After snapshot", 0, "1000000"),
      soldAt: new Date(now + 1).toISOString(),
    };
    render(
      <HomeRecentSales
        asOf={now}
        sales={[cutoff, before, future, sale("At snapshot", 0, "1000000")]}
      />,
    );
    fireEvent.click(screen.getByTestId("recent-sales-filters-open"));
    fireEvent.click(screen.getByRole("radio", { name: "24h" }));
    fireEvent.click(screen.getByRole("button", { name: "Done" }));
    expect(
      screen.getAllByTestId("market-sale-row").map((card) => card.textContent),
    ).toEqual([
      expect.stringContaining("At snapshot"),
      expect.stringContaining("At cutoff"),
    ]);
    expect(screen.queryByText("Before cutoff")).not.toBeInTheDocument();
    expect(screen.queryByText("After snapshot")).not.toBeInTheDocument();
  });
  it("shows a single inline empty state", () => {
    render(<HomeRecentSales asOf={now} sales={[]} />);
    expect(
      screen.getByText("Recent sales are not available yet."),
    ).toBeInTheDocument();
    expect(screen.queryByTestId("market-sale-row")).not.toBeInTheDocument();
  });
  it("retains all supplied sales beyond ten without requesting a fabricated next page", () => {
    const fetcher = vi.fn();
    vi.stubGlobal("fetch", fetcher);
    render(
      <HomeRecentSales
        asOf={now}
        sales={Array.from({ length: 150 }, (_, index) =>
          sale(`Sale ${index}`, index / 100, "1000000"),
        )}
      />,
    );
    expect(screen.getByTestId("virtual-list")).toHaveAttribute(
      "data-total",
      "150",
    );
    expect(screen.getByTestId("recent-sales-end")).toHaveTextContent(
      "150 results",
    );
    expect(fetcher).not.toHaveBeenCalled();
  });
  it("accepts replacement server sales/asOf and refreshes from home only on request", async () => {
    const fetcher = vi.fn().mockResolvedValue(
      new Response(JSON.stringify({ sales: [sale("Refreshed", 1, "1")] }), {
        headers: { "content-type": "application/json" },
      }),
    );
    vi.stubGlobal("fetch", fetcher);
    const view = render(<HomeRecentSales asOf={now} sales={[]} />);
    expect(fetcher).not.toHaveBeenCalled();
    view.rerender(
      <HomeRecentSales asOf={now} sales={[sale("Replacement", 1, "1")]} />,
    );
    expect(screen.getByText("Replacement")).toBeInTheDocument();
    fireEvent.click(
      screen.getByRole("button", { name: "Refresh recent sales" }),
    );
    expect(await screen.findByText("Refreshed")).toBeInTheDocument();
    expect(fetcher).toHaveBeenCalledOnce();
    expect(new URL(String(fetcher.mock.calls[0][0])).pathname).toBe("/home");
  });
});
