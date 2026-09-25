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
    expect(brandDesk(true, "bitcoin")).toBe("bitcoin");
    expect(brandDesk(true, "dogecoin")).toBe("dogecoin");
  });
});

describe("BrandOrbs", () => {
  it("paints four mixed orbs for a guest", () => {
    render(
      <MockWalletSession>
        <BrandOrbs />
      </MockWalletSession>,
    );
    const host = screen.getByTestId("brand-orbs");
    expect(host).toHaveAttribute("data-desk", "guest");
    expect(host).toHaveAttribute("aria-hidden", "true");
    expect(host.querySelectorAll(".brand-orb")).toHaveLength(4);
    expect(host.querySelectorAll(".brand-orb-mark")).toHaveLength(4);
  });

  it("switches to the connected chain desk", () => {
    const { rerender } = render(
      <MockWalletSession address="addr_test1qz0" chain="cardano">
        <BrandOrbs />
      </MockWalletSession>,
    );
    expect(screen.getByTestId("brand-orbs")).toHaveAttribute("data-desk", "cardano");
    rerender(
      <MockWalletSession address="bc1qaggro" chain="bitcoin">
        <BrandOrbs />
      </MockWalletSession>,
    );
    expect(screen.getByTestId("brand-orbs")).toHaveAttribute("data-desk", "bitcoin");
    rerender(
      <MockWalletSession address="DAggro" chain="dogecoin">
        <BrandOrbs />
      </MockWalletSession>,
    );
    expect(screen.getByTestId("brand-orbs")).toHaveAttribute("data-desk", "dogecoin");
  });
});
