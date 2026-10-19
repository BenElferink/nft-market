import { afterEach, describe, expect, it } from "vitest";
import { cleanup, render, screen } from "@testing-library/react";
import { ActivityKindBadge, OfferIcon } from "./activity-kind-badge";

afterEach(cleanup);

describe("shared activity badges", () => {
  it.each([
    ["list", "Listed", "chip-cardano"], ["sale", "Sold", "chip-up"],
    ["update-price", "Price updated", "chip-accent"], ["unlist", "Unlisted", "chip-down"],
    ["bid", "Offer placed", "chip-accent"], ["accept", "Offer accepted", "chip-up"],
    ["reject", "Offer rejected", "chip-down"], ["cancel", "Offer cancelled", undefined],
  ] as const)("shows the full %s label and a decorative icon", (kind, label, tint) => {
    render(<ActivityKindBadge kind={kind} data-testid="kind" />);
    const badge = screen.getByTestId("kind");
    expect(badge).toHaveTextContent(label);
    if (tint) expect(badge).toHaveClass(tint);
    const icon = badge.querySelector("svg");
    expect(icon).not.toBeNull();
    expect(icon?.closest("[aria-hidden='true']")).not.toBeNull();
    expect(screen.queryByRole("img")).not.toBeInTheDocument();
    expect(badge).not.toHaveAttribute("aria-label");
    expect(badge).not.toHaveAttribute("title");
  });

  it("exports the same offer icon used for offer placed", () => {
    render(<><ActivityKindBadge kind="bid" data-testid="placed" /><span data-testid="collection"><OfferIcon /></span></>);
    expect(screen.getByTestId("placed").querySelector("svg")?.innerHTML).toBe(screen.getByTestId("collection").querySelector("svg")?.innerHTML);
  });
});
