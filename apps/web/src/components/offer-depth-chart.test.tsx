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
  it("keeps an empty chart 20rem tall", () => {
    render(<OfferDepthChart offers={[]} />);
    expect(screen.getByTestId("offer-depth-chart")).toHaveClass("glass", "min-h-[20rem]", "rounded-[1.6rem]");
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

  it("keeps an empty chart in a 20rem glass well", () => {
    render(<OfferDepthChart offers={[]} />);
    const chart = screen.getByTestId("offer-depth-chart");
    expect(chart).toHaveClass("glass", "min-h-[20rem]", "rounded-[1.6rem]");
    expect(chart).toHaveTextContent("No collection offers to chart.");
  });
});
