import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, render, screen } from "@testing-library/react";
import type { ActivityEvent } from "@/lib/catalog-types";
import { ActivityCard } from "./activity-card";

vi.mock("@/components/nft-media", () => ({ NftMedia: ({ image, name }: { image?: string; name: string }) => <span data-testid="media" data-image={image || "fallback"}>{name} artwork</span> }));
vi.mock("@/components/venue-badge", () => ({ VenueBadge: ({ venue }: { venue: string }) => <span>{venue}</span> }));
afterEach(cleanup);
const policy = "a".repeat(56);
const event: ActivityEvent = { id: "one", kind: "list", label: "Recorded listing", title: "Orbit #1", collectionTitle: "Orbit", venue: "aggro", chain: "cardano", at: 1_700_000_000_000, ago: "1m ago", unit: policy + "41", policyId: policy, amountLovelace: "123456789" };

describe("historical activity cards", () => {
  it.each([
    ["list", "Listed"], ["sale", "Sold"], ["update-price", "Price updated"], ["unlist", "Unlisted"],
    ["bid", "Offer placed"], ["accept", "Offer accepted"], ["reject", "Offer rejected"], ["cancel", "Offer cancelled"],
  ] as const)("clearly labels %s events without transaction actions", (kind, label) => {
    render(<ActivityCard event={{ ...event, kind }} />);
    const badge = screen.getByTestId("activity-card-kind");
    expect(badge).toHaveTextContent(label);
    const icon = badge.querySelector("svg");
    expect(icon).not.toBeNull();
    expect(icon?.closest("[aria-hidden='true']")).not.toBeNull();
    expect(screen.getByRole("link")).not.toHaveAttribute("aria-label");
    expect(screen.getByRole("link", { name: new RegExp(`${label}.*Orbit #1`) })).toHaveAttribute("href", `/asset/cardano/${event.unit}`);
    expect(screen.getByRole("link")).toHaveAccessibleName(/aggro/);
    if (kind !== "unlist") expect(screen.getByRole("link")).toHaveAccessibleName(/₳123\.456789/);
    expect(screen.queryByRole("button")).not.toBeInTheDocument();
  });

  it("keeps exact large and fractional prices and shows previous price", () => {
    render(<ActivityCard event={{ ...event, kind: "update-price", amountLovelace: "9007199254740993", previousAmountLovelace: "123456789" }} />);
    expect(screen.getByTestId("activity-card-amount")).toHaveTextContent("₳9007199254.740993");
    expect(screen.getByText("₳123.456789")).toBeInTheDocument();
    expect(screen.getByText("₳123.456789").tagName).toBe("S");
  });

  it("links collection offers to their collection even when an accepted offer includes an asset", () => {
    render(<ActivityCard event={{ ...event, kind: "accept", offerKind: "collection", image: "https://example.test/logo.png" }} />);
    expect(screen.getByRole("link", { name: /Offer accepted.*Orbit/ })).toHaveAttribute("href", `/collections/cardano/${policy}`);
    expect(screen.getByText("Collection offer")).toBeInTheDocument();
    expect(screen.getByTestId("media")).toHaveAttribute("data-image", "https://example.test/logo.png");
  });

  it("uses the same decorative offer icon for Collection offer and Offer placed", () => {
    render(<ActivityCard event={{ ...event, kind: "bid", offerKind: "collection" }} />);
    const scope = screen.getByTestId("activity-card-offer-scope");
    expect(scope).toHaveTextContent("Collection offer");
    expect(scope).toHaveClass("badge-s", "chip-accent");
    const scopeIcon = scope.querySelector("svg");
    const kindIcon = screen.getByTestId("activity-card-kind").querySelector("svg");
    expect(scopeIcon).not.toBeNull();
    expect(kindIcon).not.toBeNull();
    expect(scopeIcon?.innerHTML).toBe(kindIcon?.innerHTML);
    expect(scopeIcon?.closest("[aria-hidden='true']")).not.toBeNull();
    expect(screen.getByRole("link")).toHaveAttribute("href", `/collections/cardano/${policy}`);
    expect(screen.getByRole("link")).toHaveAccessibleName(/Offer placed.*Collection offer/);
  });

  it("uses missing artwork and non-actionable identity fallbacks safely", () => {
    render(<ActivityCard event={{ ...event, unit: undefined, href: "javascript:alert(1)", amountLovelace: "bad", image: undefined }} />);
    expect(screen.queryByRole("link")).not.toBeInTheDocument();
    expect(screen.getByRole("article")).toBeInTheDocument();
    expect(screen.getByTestId("media")).toHaveAttribute("data-image", "fallback");
    expect(screen.getByTestId("activity-card-amount")).toHaveTextContent("—");
  });

  it("labels aggregate settlement as one complete order total", () => {
    render(<ActivityCard event={{ ...event, kind:"sale", priceScope:"order", orderId:"source", members:[{unit:policy+"41",quantity:"2"},{unit:policy+"42",quantity:"7"}] }} />);
    expect(screen.getByText("Order total")).toBeInTheDocument();
    expect(screen.getByText(/2 asset types.*price for the complete order/)).toBeInTheDocument();
    expect(screen.queryByText("Sold for")).not.toBeInTheDocument();
  });

  it("keeps accepted raw transfers distinct from unproven sale prices", () => {
    render(<ActivityCard event={{ ...event, kind:"accept", amountLovelace:undefined, priceScope:"order", members:[{unit:policy+"41",quantity:"7"}] }} />);
    expect(screen.getByTestId("activity-card-kind")).toHaveTextContent("Offer accepted");
    expect(screen.getByText("Settlement price unavailable")).toBeInTheDocument();
    expect(screen.getByTestId("activity-card-amount")).toHaveTextContent("—");
    expect(screen.getByText(/1 asset type.*transferred/)).toBeInTheDocument();
    expect(screen.queryByText(/price for the complete order/)).not.toBeInTheDocument();
    expect(screen.queryByText(/₳0/)).not.toBeInTheDocument();
  });

  it("does not present an unlisting as an available ask, nor with an empty price line", () => {
    render(<ActivityCard event={{ ...event, kind: "unlist" }} />);
    expect(screen.queryByTestId("activity-card-amount")).not.toBeInTheDocument();
    expect(screen.getByText("Listing removed")).toBeInTheDocument();
    expect(screen.queryByText("—")).not.toBeInTheDocument();
  });

  it("summarizes a native-asset sale in one line", () => {
    render(<ActivityCard event={{ ...event, kind: "sale", amountLovelace: "3000000", amountAssets: [{ unit: policy + "41", quantity: "5" }, { unit: policy + "42", quantity: "6" }] }} />);
    expect(screen.getByTestId("activity-card-amount")).toHaveTextContent("₳3 + 2 native assets");
    expect(screen.getByTestId("activity-card-amount")).toHaveClass("truncate");
  });
});
