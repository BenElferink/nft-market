import { afterEach, describe, expect, it } from "vitest";
import { cleanup, render, screen } from "@testing-library/react";
import type { Offer } from "@aggro/types";
import { OfferDepthChart } from "./offer-depth-chart";

afterEach(cleanup);

const policy = "a".repeat(56);

function offer(overrides: Partial<Offer> & Pick<Offer, "id" | "amountLovelace">): Offer {
  return {
    venue: "aggro",
    utxo: { txHash: "aa", index: 0 },
    kind: "collection",
    policyId: policy,
    offeror: "addr",
    ...overrides,
  };
}

describe("OfferDepthChart", () => {
  it("keeps an empty chart in the compact surface", () => {
    render(<OfferDepthChart offers={[]} />);
    expect(screen.getByTestId("offer-depth-chart")).toHaveClass("glass");
    expect(screen.getByText("No collection offers to chart.")).toHaveClass("text-muted");
  });

  it("paints bids at or above the floor up and the rest down", () => {
    render(
      <OfferDepthChart
        floorLovelace="42000000"
        offers={[
          offer({ id: "low", amountLovelace: "35000000" }),
          offer({ id: "at", amountLovelace: "42000000" }),
          offer({ id: "high", amountLovelace: "45000000" }),
        ]}
      />,
    );
    const chart = screen.getByTestId("offer-depth-chart");
    const tones = [...chart.querySelectorAll("circle")].map((dot) => dot.getAttribute("data-tone"));
    expect(tones).toEqual(["down", "up", "up"]);
    expect(chart.querySelector('path[data-segment="at"][stroke="var(--up)"]')).toBeTruthy();
    expect(chart.querySelector('path[data-segment="below"][stroke="var(--down)"]')).toBeTruthy();
  });

  it("caps the markers on a long list while the curve and first and last levels stay", () => {
    const offers = Array.from({ length: 900 }, (_, index) => offer({ id: `bid-${index}`, amountLovelace: String((index + 1) * 1_000_000) }));
    render(<OfferDepthChart offers={offers} />);
    const chart = screen.getByTestId("offer-depth-chart");
    expect(chart.querySelectorAll("circle")).toHaveLength(60);
    expect(chart.querySelector("circle title")?.textContent).toContain("₳1 ");
    expect([...chart.querySelectorAll("circle title")].at(-1)?.textContent).toContain("₳900 ");
    expect(chart.querySelector('path[data-segment="below"]')?.getAttribute("d")).toContain("L");
  });

  it("stays down when there is no floor", () => {
    render(<OfferDepthChart offers={[offer({ id: "bid", amountLovelace: "35000000" })]} />);
    const chart = screen.getByTestId("offer-depth-chart");
    expect(chart.querySelector("circle")?.getAttribute("data-tone")).toBe("down");
    expect(chart.querySelector('path[data-segment="at"]')).toBeNull();
  });

  it("labels ticks with the chain currency symbol", () => {
    render(
      <OfferDepthChart
        chain="midnight"
        floorLovelace="42000000"
        offers={[
          offer({ id: "low", amountLovelace: "35000000" }),
          offer({ id: "at", amountLovelace: "42000000" }),
        ]}
      />,
    );
    expect(screen.getByTestId("offer-depth-chart")).toHaveTextContent("◆42");
    expect(screen.getByTestId("offer-depth-chart")).toHaveTextContent("◆35");
    expect(screen.getByTestId("offer-depth-chart")).not.toHaveTextContent("₳");
  });

  it("retains a readable empty state in the shared surface", () => {
    render(<OfferDepthChart offers={[]} />);
    const chart = screen.getByTestId("offer-depth-chart");
    expect(chart).toHaveClass("glass");
    expect(chart).toHaveTextContent("No collection offers to chart.");
  });

  it("labels both ends of the price axis when they fit", () => {
    render(<OfferDepthChart offers={[offer({ id: "a", amountLovelace: "10000000" }), offer({ id: "b", amountLovelace: "900000000" })]} />);
    const labels = [...screen.getByTestId("offer-depth-chart").querySelectorAll("[data-axis-label]")].map(node => node.getAttribute("data-axis-label"));
    expect(labels).toEqual(["low", "high"]);
  });

  it("keeps only the best bid's label when the price levels sit too close to label separately", () => {
    render(<OfferDepthChart floorLovelace="1000000000" offers={[offer({ id: "a", amountLovelace: "10000000" }), offer({ id: "b", amountLovelace: "10500000" })]} />);
    const labels = [...screen.getByTestId("offer-depth-chart").querySelectorAll("[data-axis-label]")];
    expect(labels.map(node => node.getAttribute("data-axis-label"))).toEqual(["high"]);
  });
});
