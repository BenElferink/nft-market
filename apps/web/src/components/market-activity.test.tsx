import { afterEach, describe, expect, it } from "vitest";
import { cleanup, render, screen } from "@testing-library/react";
import { MarketActivity } from "./market-activity";
import type { ActivityEvent } from "@/lib/catalog-types";

afterEach(cleanup);

const event: ActivityEvent = {
  id: "e1",
  label: "Listed Alpha at ₳88",
  venue: "aggro",
  chain: "cardano",
  href: "/asset/cardano/a",
  ago: "1h ago",
  at: Date.now(),
  kind: "list",
};

describe("MarketActivity", () => {
  it("skips the chain segment because an asset already lives on one desk", () => {
    render(<MarketActivity events={[event]} headline="Last sold 1h ago." />);
    expect(screen.getByText("Last sold 1h ago.")).toBeInTheDocument();
    expect(screen.queryByTestId("chain-filter")).not.toBeInTheDocument();
    expect(screen.getByTestId("market-activity").querySelector("[data-testid=chain-badge]")).toBeNull();
    expect(screen.getByTestId("activity-kind")).toBeInTheDocument();
    expect(screen.getByTestId("venue-badge")).toHaveTextContent("Aggro");
  });
});
