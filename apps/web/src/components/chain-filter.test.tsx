import { afterEach, describe, expect, it } from "vitest";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { ChainFilter, ConnectChainPicker, useChainFilter } from "./chain-filter";
import { MockWalletSession } from "./wallet-session";
import { useState } from "react";
import type { ChainId } from "@aggro/types";

afterEach(cleanup);

function FilterHost({ initial }: { initial?: ChainId }) {
  const [chain, setChain] = useState<ChainId | undefined>(initial);
  return <ChainFilter value={chain} onChange={setChain} />;
}

function PickerHost({ initial = "cardano" }: { initial?: ChainId }) {
  const [target, setTarget] = useState<ChainId>(initial);
  return (
    <div>
      <span data-testid="target">{target}</span>
      <ConnectChainPicker target={target} onSelect={setTarget} />
    </div>
  );
}

describe("ChainFilter", () => {
  it("defaults to All and keeps Midnight disabled", () => {
    render(<FilterHost />);
    const group = screen.getByTestId("chain-filter");
    expect(screen.getByTestId("chain-filter-all")).toHaveAttribute("aria-checked", "true");
    expect(screen.getByTestId("chain-filter-cardano")).toHaveAttribute("aria-checked", "false");
    expect(screen.getByTestId("chain-filter-cardano")).not.toBeDisabled();
    expect(screen.getByTestId("chain-filter-midnight")).toBeDisabled();
    expect(screen.getByTestId("chain-filter-midnight")).toHaveAttribute(
      "title",
      "Midnight is coming soon",
    );
    expect(
      screen.getByTestId("chain-filter-cardano").querySelector(".chain-mark"),
    ).toHaveAttribute("data-chain", "cardano");
    expect(group).toHaveClass("seg");
  });

  it("selects Cardano and ignores clicks on reserved chains", () => {
    render(<FilterHost />);
    fireEvent.click(screen.getByTestId("chain-filter-cardano"));
    expect(screen.getByTestId("chain-filter-cardano")).toHaveAttribute("aria-checked", "true");
    expect(screen.getByTestId("chain-filter-all")).toHaveAttribute("aria-checked", "false");
    fireEvent.click(screen.getByTestId("chain-filter-midnight"));
    expect(screen.getByTestId("chain-filter-cardano")).toHaveAttribute("aria-checked", "true");
    fireEvent.click(screen.getByTestId("chain-filter-all"));
    expect(screen.getByTestId("chain-filter-all")).toHaveAttribute("aria-checked", "true");
  });
});

function HookHost() {
  const [chain, setChain] = useChainFilter();
  return <ChainFilter value={chain} onChange={setChain} />;
}

describe("useChainFilter", () => {
  it("defaults to All for a guest", () => {
    render(<HookHost />);
    expect(screen.getByTestId("chain-filter-all")).toHaveAttribute("aria-checked", "true");
    expect(screen.getByTestId("chain-filter-cardano")).toHaveAttribute("aria-checked", "false");
  });

  it("defaults to the connected wallet chain", () => {
    render(
      <MockWalletSession address="addr_test1" chain="cardano">
        <HookHost />
      </MockWalletSession>,
    );
    expect(screen.getByTestId("chain-filter-cardano")).toHaveAttribute("aria-checked", "true");
    expect(screen.getByTestId("chain-filter-all")).toHaveAttribute("aria-checked", "false");
  });

  it("switches from All to the wallet chain when a session connects", () => {
    const { rerender } = render(
      <MockWalletSession>
        <HookHost />
      </MockWalletSession>,
    );
    expect(screen.getByTestId("chain-filter-all")).toHaveAttribute("aria-checked", "true");

    rerender(
      <MockWalletSession address="addr_test1" chain="cardano">
        <HookHost />
      </MockWalletSession>,
    );
    expect(screen.getByTestId("chain-filter-cardano")).toHaveAttribute("aria-checked", "true");
  });

  it("lets a connected wallet pick All, then follows the wallet again after disconnect", () => {
    const { rerender } = render(
      <MockWalletSession address="addr_test1" chain="cardano">
        <HookHost />
      </MockWalletSession>,
    );
    fireEvent.click(screen.getByTestId("chain-filter-all"));
    expect(screen.getByTestId("chain-filter-all")).toHaveAttribute("aria-checked", "true");

    rerender(
      <MockWalletSession>
        <HookHost />
      </MockWalletSession>,
    );
    expect(screen.getByTestId("chain-filter-all")).toHaveAttribute("aria-checked", "true");

    rerender(
      <MockWalletSession address="addr_test1" chain="cardano">
        <HookHost />
      </MockWalletSession>,
    );
    expect(screen.getByTestId("chain-filter-cardano")).toHaveAttribute("aria-checked", "true");
  });
});

describe("ConnectChainPicker", () => {
  it("uses the site chain segment without All", () => {
    render(<PickerHost />);
    const group = screen.getByTestId("wallet-chain-picker");
    expect(group).toHaveClass("seg");
    expect(group).toHaveAttribute("aria-label", "Wallet chain");
    expect(screen.queryByRole("radio", { name: "All" })).toBeNull();
    expect(screen.getByTestId("wallet-chain-cardano")).toHaveAttribute("aria-checked", "true");
    expect(screen.getByTestId("wallet-chain-cardano")).toHaveAttribute("data-active", "true");
    expect(screen.getByTestId("wallet-chain-cardano")).not.toHaveClass("chip");
    expect(screen.getByTestId("wallet-chain-midnight")).toBeDisabled();
    expect(screen.getByTestId("wallet-chain-midnight")).toHaveAttribute("data-active", "false");
    expect(
      screen.getByTestId("wallet-chain-midnight").querySelector(".chain-mark"),
    ).toHaveAttribute("data-chain", "midnight");
    fireEvent.click(screen.getByTestId("wallet-chain-midnight"));
    expect(screen.getByTestId("target")).toHaveTextContent("cardano");
  });

  it("marks a selected reserved chain on the same segment", () => {
    render(<ConnectChainPicker target="midnight" onSelect={() => {}} />);
    expect(screen.getByTestId("wallet-chain-picker")).toHaveClass("seg");
    expect(screen.getByTestId("wallet-chain-midnight")).toHaveAttribute("data-active", "true");
    expect(screen.getByTestId("wallet-chain-cardano")).toHaveAttribute("data-active", "false");
  });
});

it("keeps an enabled entry point when a reserved chain is selected", () => {
  render(<PickerHost initial="midnight" />);
  const cardano = screen.getByTestId("wallet-chain-cardano");
  expect(cardano).toHaveAttribute("tabindex", "0");
  cardano.focus();
  fireEvent.keyDown(cardano, { key: "ArrowRight" });
  expect(cardano).toHaveFocus();
  expect(cardano).toHaveAttribute("aria-checked", "true");
  expect(screen.getByTestId("wallet-chain-midnight")).toHaveAttribute("tabindex", "-1");
});
