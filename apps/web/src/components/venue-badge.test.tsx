import { afterEach, describe, expect, it } from "vitest";
import { cleanup, render, screen } from "@testing-library/react";
import { VenueBadge } from "./venue-badge";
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
    expect(badge.querySelector(".chain-mark")).toBeNull();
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
    expect(badge.querySelector(".chain-mark")).toHaveAttribute("data-chain", "cardano");
  });

  it("keeps chain styling for guests", () => {
    render(
      <MockWalletSession>
        <ScopedVenueBadge initialChain="cardano" />
      </MockWalletSession>,
    );
    expect(screen.getByTestId("venue-badge")).toHaveAttribute("data-chain-styled", "true");
    expect(screen.getByTestId("venue-badge").querySelector(".chain-mark")).toBeTruthy();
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
