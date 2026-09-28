import { afterEach, describe, expect, it } from "vitest";
import { cleanup, render, screen } from "@testing-library/react";
import { FooterPro, ProTag, proTone } from "./pro-tag";
import { MockWalletSession } from "./wallet-session";

afterEach(cleanup);

describe("proTone", () => {
  it("stays Aggro accent until a connected chain is known", () => {
    expect(proTone(false, null)).toBe("accent");
    expect(proTone(false, "cardano")).toBe("accent");
    expect(proTone(true, null)).toBe("accent");
    expect(proTone(true, "cardano")).toBe("cardano");
    expect(proTone(true, "midnight")).toBe("midnight");
    expect(proTone(true, "midnight")).toBe("midnight");
  });
});

describe("ProTag", () => {
  it("uses accent for a guest and the connected desk when a wallet is live", () => {
    const { rerender } = render(
      <MockWalletSession>
        <ProTag />
      </MockWalletSession>,
    );
    expect(screen.getByTestId("pro-tag")).toHaveAttribute("data-tone", "accent");
    expect(screen.getByTestId("pro-tag")).toHaveClass("pro-tag");

    rerender(
      <MockWalletSession address="addr_test1qz0" chain="cardano">
        <ProTag />
      </MockWalletSession>,
    );
    expect(screen.getByTestId("pro-tag")).toHaveAttribute("data-tone", "cardano");

    rerender(
      <MockWalletSession address="bc1qaggro" chain="midnight">
        <ProTag />
      </MockWalletSession>,
    );
    expect(screen.getByTestId("pro-tag")).toHaveAttribute("data-tone", "midnight");

    rerender(
      <MockWalletSession address="DAggro" chain="midnight">
        <ProTag />
      </MockWalletSession>,
    );
    expect(screen.getByTestId("pro-tag")).toHaveAttribute("data-tone", "midnight");
  });
});

describe("FooterPro", () => {
  it("follows the same desk tone as the header tag", () => {
    const { rerender } = render(
      <MockWalletSession>
        <FooterPro />
      </MockWalletSession>,
    );
    expect(screen.getByTestId("footer-pro")).toHaveTextContent(".pro");
    expect(screen.getByTestId("footer-pro")).toHaveAttribute("data-tone", "accent");

    rerender(
      <MockWalletSession address="addr_test1qz0" chain="cardano">
        <FooterPro />
      </MockWalletSession>,
    );
    expect(screen.getByTestId("footer-pro")).toHaveAttribute("data-tone", "cardano");
  });
});
