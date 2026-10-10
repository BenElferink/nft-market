import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { WalletDesk } from "./wallet-desk";
import { MockWalletSession } from "@/components/wallet-session";
import { ToastProvider } from "@/components/toast";
import { CartProvider } from "@/lib/cart";
import type { Listing } from "@aggro/types";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const listing: Listing = {
  id: "t1",
  venue: "aggro",
  utxo: { txHash: "aa", index: 0 },
  asset: {
    policyId: "a".repeat(56),
    assetName: "416c706861",
    unit: `${"a".repeat(56)}416c706861`,
  },
  name: "Alpha",
  image: "",
  priceLovelace: "88000000",
  seller: "addr_test1mine",
  collectionPolicyId: "a".repeat(56),
};

function mockHoldings(assets: unknown[] = []) {
  vi.stubGlobal(
    "fetch",
    vi.fn().mockResolvedValue({
      json: async () => ({
        assets,
        addresses: ["addr_test1mine"],
        stakeAddress: null,
      }),
    }),
  );
}

describe("WalletDesk", () => {
  it("lets anyone view listed asks without connecting", async () => {
    mockHoldings();
    render(
      <ToastProvider>
        <CartProvider>
          <MockWalletSession>
            <WalletDesk address="addr_test1mine" listings={[listing]} />
          </MockWalletSession>
        </CartProvider>
      </ToastProvider>,
    );
    expect(await screen.findByText("Alpha")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Buy" })).toHaveAttribute("href", `/asset/cardano/${listing.asset.unit}`);
    expect(screen.getByRole("button", { name: /add to cart/i })).toBeInTheDocument();
    expect(screen.queryByTestId("chain-filter")).not.toBeInTheDocument();
    expect(screen.getByTestId("chain-badge")).toHaveAttribute("data-chain", "cardano");
    expect(screen.getByTestId("chain-badge")).toHaveTextContent("Cardano");
    expect(screen.getByTestId("wallet-asset").querySelector("[data-testid=chain-badge]")).toBeNull();
    expect(screen.getByTestId("virtual-grid")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Unlist" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "List" })).not.toBeInTheDocument();
  });

  it("shows owner list/unlist when the connected CIP-30 set matches the page", async () => {
    mockHoldings([
      {
        unit: `${"b".repeat(56)}01`,
        policyId: "b".repeat(56),
        assetName: "01",
        name: "Held",
      },
    ]);
    render(
      <ToastProvider>
        <MockWalletSession
          address="addr_test1mine"
          chain="cardano"
          networkId={0}
          heldUnits={[`${"b".repeat(56)}01`]}
        >
          <WalletDesk address="addr_test1mine" listings={[listing]} />
        </MockWalletSession>
      </ToastProvider>,
    );
    expect(await screen.findByText("Alpha")).toBeInTheDocument();
    expect(screen.queryByTestId("chain-filter")).not.toBeInTheDocument();
    expect(screen.getByTestId("chain-badge")).toHaveAttribute("data-chain", "cardano");
    expect(screen.getByTestId("wallet-asset").querySelector("[data-testid=chain-badge]")).toBeNull();
    expect(screen.getByRole("button", { name: "Unlist" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Update price" })).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Unlist" }));
    expect(screen.getByTestId("fee-breakdown")).toHaveTextContent("Ask");
    expect(screen.getByTestId("tx-breakdown-total")).toHaveTextContent("₳2");
    fireEvent.click(screen.getByRole("button", { name: "Close drawer" }));
    fireEvent.click(screen.getByRole("button", { name: /unlisted/i }));
    expect(await screen.findByText("Held")).toBeInTheDocument();
    expect(screen.getAllByRole("link", { name: "Held" })[0]).toHaveAttribute(
      "href",
      `/asset/cardano/${"b".repeat(56)}01`,
    );
    expect(screen.getByRole("button", { name: "List" })).toBeDisabled();
    fireEvent.change(screen.getByRole("textbox"), { target: { value: "12" } });
    fireEvent.click(screen.getByRole("button", { name: "List" }));
    expect(screen.getByTestId("fee-breakdown")).toHaveTextContent("Ask");
    expect(screen.getByTestId("tx-breakdown-total")).toHaveTextContent("₳2");
  });

  it("hides List when the connected balance does not hold the NFT", async () => {
    mockHoldings([
      {
        unit: `${"b".repeat(56)}01`,
        policyId: "b".repeat(56),
        assetName: "01",
        name: "Held",
      },
    ]);
    render(
      <ToastProvider>
        <MockWalletSession address="addr_test1mine" chain="cardano" networkId={0}>
          <WalletDesk address="addr_test1mine" listings={[]} />
        </MockWalletSession>
      </ToastProvider>,
    );
    fireEvent.click(await screen.findByRole("button", { name: /unlisted/i }));
    expect(await screen.findByText("Held")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "List" })).not.toBeInTheDocument();
  });

  it("lets the owner migrate a third-party listing onto Aggro", async () => {
    mockHoldings();
    render(
      <ToastProvider>
        <MockWalletSession address="addr_test1mine" chain="cardano" networkId={0}>
          <WalletDesk address="addr_test1mine" listings={[{ ...listing, venue: "cnftio" }]} />
        </MockWalletSession>
      </ToastProvider>,
    );
    expect(await screen.findByText("Alpha")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Migrate to Aggro" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Update price" })).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Migrate to Aggro" }));
    expect(screen.getByTestId("fee-breakdown")).toHaveTextContent("Ask");
    expect(screen.getByTestId("tx-confirm")).toHaveTextContent("Confirm migrate");
  });

  it("lets a different connected wallet buy instead of unlist", async () => {
    mockHoldings();
    render(
      <ToastProvider>
        <CartProvider>
          <MockWalletSession address="addr_test1other" chain="cardano" networkId={0}>
            <WalletDesk address="addr_test1mine" listings={[listing]} />
          </MockWalletSession>
        </CartProvider>
      </ToastProvider>,
    );
    expect(await screen.findByText("Alpha")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Buy" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /add to cart/i })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Unlist" })).not.toBeInTheDocument();
  });

  it("badges the wallet chain from the page address", async () => {
    mockHoldings();
    render(
      <ToastProvider>
        <MockWalletSession>
          <WalletDesk address="bc1qaggro" listings={[]} />
        </MockWalletSession>
      </ToastProvider>,
    );
    expect(await screen.findByTestId("chain-badge")).toHaveAttribute("data-chain", "cardano");
    expect(screen.queryByTestId("chain-filter")).not.toBeInTheDocument();
  });
});
