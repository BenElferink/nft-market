import { afterEach, describe, expect, it } from "vitest";
import { cleanup, render, screen } from "@testing-library/react";
import { HeroVenueBanner } from "./hero-venue-banner";
import { MockWalletSession } from "./wallet-session";

afterEach(cleanup);

describe("HeroVenueBanner", () => {
  it("marquees all-chain venues for guests", () => {
    render(
      <MockWalletSession>
        <HeroVenueBanner />
      </MockWalletSession>,
    );
    expect(screen.getByTestId("hero-venue-banner")).toHaveAttribute("data-desk", "guest");
    expect(screen.getAllByText("Aggro").length).toBeGreaterThan(0);
    expect(screen.getAllByText("Midnight coming soon").length).toBeGreaterThan(0);
    expect(
      screen.getByText(/Supported venues:.*Aggro.*Midnight coming soon/i),
    ).toBeInTheDocument();
  });

  it("shows only Cardano venues when a Cardano wallet is connected", () => {
    render(
      <MockWalletSession address="addr_test1qz0" chain="cardano">
        <HeroVenueBanner />
      </MockWalletSession>,
    );
    expect(screen.getByTestId("hero-venue-banner")).toHaveAttribute("data-desk", "cardano");
    expect(screen.getAllByText("Aggro").length).toBeGreaterThan(0);
    expect(screen.queryByText("Midnight coming soon")).not.toBeInTheDocument();
    expect(screen.getByText(/Supported venues:.*Aggro/i)).toBeInTheDocument();
    expect(screen.getByText(/Supported venues:/i).textContent).not.toMatch(/Midnight coming soon/);
  });

  it("shows only Midnight venues when a Midnight wallet is connected", () => {
    render(
      <MockWalletSession address="bc1qaggro" chain="midnight">
        <HeroVenueBanner />
      </MockWalletSession>,
    );
    expect(screen.getByTestId("hero-venue-banner")).toHaveAttribute("data-desk", "midnight");
    expect(screen.getAllByText("Midnight coming soon").length).toBeGreaterThan(0);
    expect(screen.queryByText("Aggro")).not.toBeInTheDocument();
  });
});
