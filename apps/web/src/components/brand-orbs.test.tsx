import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, render, screen } from "@testing-library/react";
import { BrandOrbs, brandDesk } from "./brand-orbs";
import { MockWalletSession } from "./wallet-session";

vi.mock("./ambient-field", () => ({ AmbientField: () => <canvas data-testid="ambient-canvas" /> }));

afterEach(cleanup);

describe("brandDesk", () => {
  it("stays guest until a connected chain is known", () => {
    expect(brandDesk(false, null)).toBe("guest");
    expect(brandDesk(false, "cardano")).toBe("guest");
    expect(brandDesk(true, null)).toBe("guest");
    expect(brandDesk(true, "cardano")).toBe("cardano");
    expect(brandDesk(true, "midnight")).toBe("midnight");
  });
});

describe("BrandOrbs", () => {
  it("keeps a single decorative canvas behind the guest storefront", () => {
    render(
      <MockWalletSession>
        <BrandOrbs />
      </MockWalletSession>,
    );
    const host = screen.getByTestId("brand-orbs");
    expect(host).toHaveAttribute("data-desk", "guest");
    expect(host).toHaveAttribute("aria-hidden", "true");
    expect(screen.getByTestId("ambient-canvas")).toBeInTheDocument();
    expect(host.querySelectorAll(".brand-orb-mark")).toHaveLength(0);
  });

  it("switches the decorative accent to the connected chain", () => {
    const { rerender } = render(
      <MockWalletSession address="addr_test1qz0" chain="cardano">
        <BrandOrbs />
      </MockWalletSession>,
    );
    const connected = screen.getByTestId("brand-orbs");
    expect(connected).toHaveAttribute("data-desk", "cardano");
    expect(screen.getAllByTestId("ambient-canvas")).toHaveLength(1);
    expect(connected.querySelectorAll(".brand-orb-mark")).toHaveLength(0);
    rerender(
      <MockWalletSession address="addr_test1qz0" chain="midnight">
        <BrandOrbs />
      </MockWalletSession>,
    );
    expect(screen.getByTestId("brand-orbs")).toHaveAttribute("data-desk", "midnight");
    rerender(
      <MockWalletSession address="DAggro" chain="midnight">
        <BrandOrbs />
      </MockWalletSession>,
    );
    expect(screen.getByTestId("brand-orbs")).toHaveAttribute("data-desk", "midnight");
  });
});
