import { afterEach, describe, expect, it } from "vitest";
import { cleanup, render, screen } from "@testing-library/react";
import { AssetKindBadge, ChainBadge, VenueBadge } from "./venue-badge";
import { ChainFilterScope } from "./chain-filter";
import { MockWalletSession } from "./wallet-session";
import { useState } from "react";
import type { ChainId } from "@aggro/types";

afterEach(cleanup);

function ScopedVenueBadge({ initialChain }: { initialChain?: ChainId }) {
  const [chain, setChain] = useState<ChainId | undefined>(initialChain);
  return (
    <ChainFilterScope chain={chain} setChain={setChain}>
      <VenueBadge venue="aggro" chain="cardano" />
    </ChainFilterScope>
  );
}

describe("VenueBadge chain styling", () => {
  it("uses neutral styling when a connected wallet matches the chain filter", () => {
    render(
      <MockWalletSession address="addr_test1qz0" chain="cardano">
        <ScopedVenueBadge initialChain="cardano" />
      </MockWalletSession>,
    );
    const badge = screen.getByTestId("venue-badge");
    expect(badge).toHaveAttribute("data-chain-styled", "false");
    expect(badge).not.toHaveClass("chip-cardano");
    expect(badge.querySelector(".chain-currency-symbol")).toBeNull();
  });

  it("restores chain styling when the filter is All", () => {
    render(
      <MockWalletSession address="addr_test1qz0" chain="cardano">
        <ScopedVenueBadge />
      </MockWalletSession>,
    );
    const badge = screen.getByTestId("venue-badge");
    expect(badge).toHaveAttribute("data-chain-styled", "true");
    expect(badge).toHaveClass("chip-cardano");
    expect(badge.querySelector(".chain-currency-symbol")).toHaveAttribute("data-chain", "cardano");
    expect(badge.querySelector(".chain-currency-symbol")).toHaveTextContent("₳");
  });

  it("keeps chain styling for guests", () => {
    render(
      <MockWalletSession>
        <ScopedVenueBadge initialChain="cardano" />
      </MockWalletSession>,
    );
    expect(screen.getByTestId("venue-badge")).toHaveAttribute("data-chain-styled", "true");
    expect(screen.getByTestId("venue-badge").querySelector(".chain-currency-symbol")).toBeTruthy();
  });

  it("can force styling with showChainStyle", () => {
    render(
      <MockWalletSession address="addr_test1qz0" chain="cardano">
        <VenueBadge venue="aggro" chain="cardano" showChainStyle={false} />
      </MockWalletSession>,
    );
    expect(screen.getByTestId("venue-badge")).toHaveAttribute("data-chain-styled", "false");
  });
});


describe("currency identity on chain badges", () => {
  it.each([["cardano", "₳", "Cardano"], ["midnight", "◆", "Midnight"]] as const)("uses the configured %s currency with a readable chain label", (chain, symbol, label) => {
    render(<ChainBadge chain={chain} />);
    const badge = screen.getByTestId("chain-badge");
    const mark = badge.querySelector(".chain-currency-symbol");
    expect(mark).toHaveTextContent(symbol);
    expect(mark).toHaveAttribute("aria-hidden", "true");
    expect(badge).toHaveTextContent(label);
    expect(badge.querySelector(".chain-mark")).toBeNull();
  });
});

describe("compact quantity identity", () => {
  it("keeps the full quantity in text and a hover title when the display truncates", () => {
    render(<AssetKindBadge quantity="999999999999999999999999" truncate />);
    const badge = screen.getByTestId("asset-kind-badge");
    expect(badge).toHaveAttribute("title", "Quantity 999999999999999999999999");
    expect(badge).toHaveTextContent("Token • 999999999999999999999999");
  });
});
