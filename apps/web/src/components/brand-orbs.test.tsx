import { afterEach, describe, expect, it } from "vitest";
import { cleanup, render, screen } from "@testing-library/react";
import { BrandOrbs, brandDesk } from "./brand-orbs";
import { MockWalletSession } from "./wallet-session";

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
  it("paints accent desk blobs for a guest without a chain mark", () => {
    render(
      <MockWalletSession>
        <BrandOrbs />
      </MockWalletSession>,
    );
    const host = screen.getByTestId("brand-orbs");
    expect(host).toHaveAttribute("data-desk", "guest");
    expect(host).toHaveAttribute("aria-hidden", "true");
    expect(host.querySelectorAll(".brand-orb")).toHaveLength(4);
    expect(host.querySelectorAll(".brand-orb-mark")).toHaveLength(0);
  });

  it("switches to the connected chain desk with marks", () => {
    const { rerender } = render(
      <MockWalletSession address="addr_test1qz0" chain="cardano">
        <BrandOrbs />
      </MockWalletSession>,
    );
    const connected = screen.getByTestId("brand-orbs");
    expect(connected).toHaveAttribute("data-desk", "cardano");
    expect(connected.querySelectorAll(".brand-orb")).toHaveLength(4);
    expect(connected.querySelectorAll(".brand-orb-mark")).toHaveLength(4);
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
