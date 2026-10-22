import type { ReactNode } from "react";
import { afterEach, describe, expect, it } from "vitest";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { assetPath, type Listing } from "@aggro/types";
import { CartProvider } from "@/lib/cart";
import { MockWalletSession } from "./wallet-session";
import { ToastProvider } from "./toast";
import { MarketListingRow, MarketSaleRow } from "./market-feed-row";

afterEach(() => {
  cleanup();
});
const listing: Listing = {
  id: "compact-ask",
  name: "Asset",
  chain: "cardano",
  venue: "aggro",
  image: "",
  asset: {
    unit: "aabbccdd01",
    policyId: "aabbccdd",
    assetName: "01",
    quantity: "1",
  },
  utxo: { txHash: "ab", index: 0 },
  seller: "addr_seller",
  priceLovelace: "42000000",
  collectionPolicyId: "aabbccdd",
  listedAt: new Date().toISOString(),
};
function wrap(children: ReactNode) {
  return (
    <ToastProvider>
      <CartProvider>{children}</CartProvider>
    </ToastProvider>
  );
}

describe("compact market row contract parity", () => {
  it("displays raw native and mixed sale amounts without converting them to ADA", () => {
    const priceAssets = [{ unit: "ab".repeat(28), quantity: "9007199254740993" }];
    const result = render(wrap(<MarketListingRow listing={{ ...listing, priceLovelace: "0", priceAssets }} />));
    expect(screen.getByTestId("market-listing-row")).toHaveTextContent("9007199254740993 raw units of Empty asset name");
    expect(screen.getByTestId("market-listing-row")).not.toHaveTextContent("₳0");
    result.rerender(wrap(<MarketSaleRow sale={{ ...listing, priceLovelace: "3000000", soldAt: new Date().toISOString(), priceAssets }} />));
    expect(screen.getByTestId("market-sale-row")).toHaveTextContent("9007199254740993 raw units");
    expect(screen.getByTestId("market-sale-row")).toHaveTextContent("₳3 ADA consideration");
  });
  it("uses canonical links, native Buy, icon-only cart and40px media without favorites", () => {
    render(wrap(<MarketListingRow listing={listing} />));
    expect(screen.getByRole("link", { name: "Asset" })).toHaveAttribute(
      "href",
      assetPath(listing.asset.unit, "cardano"),
    );
    expect(screen.getByRole("link", { name: "Buy" })).toHaveAttribute(
      "href",
      assetPath(listing.asset.unit, "cardano"),
    );
    expect(screen.getByRole("img", { name: "Asset" })).toHaveAttribute(
      "sizes",
      "40px",
    );
    expect(
      screen.queryByRole("button", { name: /favorites/i }),
    ).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Add to cart" })).toHaveTextContent("");
    fireEvent.click(screen.getByRole("button", { name: "Add to cart" }));
    expect(
      screen.getByRole("button", { name: "Remove from cart" }),
    ).toHaveAttribute("aria-pressed", "true");
    fireEvent.click(screen.getByRole("button", { name: "Remove from cart" }));
    expect(screen.getByRole("button", { name: "Add to cart" })).toHaveAttribute("aria-pressed", "false");
    expect(screen.getByText("₳42")).toBeInTheDocument();
  });
  it("preserves disabled third-party Buy/cart and multi-unit quantity identity", () => {
    render(
      wrap(
        <MarketListingRow
          listing={{
            ...listing,
            venue: "jpg-v3",
            asset: { ...listing.asset, quantity: "1000", decimals: 2 },
          }}
        />,
      ),
    );
    expect(screen.getByRole("button", { name: "Buy" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Add to cart" })).toBeDisabled();
    expect(screen.getByTestId("asset-kind-badge")).toHaveAttribute(
      "data-kind",
      "token",
    );
    expect(screen.getByTestId("asset-kind-badge")).toHaveAttribute(
      "title",
      "Quantity 10",
    );
    expect(screen.getByTestId("venue-badge")).toHaveTextContent("JPG Store");
  });
  it("keeps seller/holder actions and removes Buy/cart from that wallet", () => {
    render(
      wrap(
        <MockWalletSession
          address="addr_buyer"
          chain="cardano"
          heldUnits={[listing.asset.unit]}
        >
          <MarketListingRow listing={listing} />
        </MockWalletSession>,
      ),
    );
    expect(screen.getByRole("link", { name: "List" })).toHaveAttribute(
      "href",
      assetPath(listing.asset.unit, "cardano"),
    );
    expect(screen.queryByRole("link", { name: "Buy" })).not.toBeInTheDocument();
    expect(screen.queryByTestId("add-to-cart")).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /favorites/i })).not.toBeInTheDocument();
  });
  it("keeps reserved chains Soon and wrong-chain wallets View-only", () => {
    const view = render(
      wrap(<MarketListingRow listing={{ ...listing, chain: "midnight" }} />),
    );
    expect(screen.getByRole("button", { name: "Soon" })).toBeDisabled();
    expect(screen.getByText("◆42")).toBeInTheDocument();
    expect(screen.queryByTestId("add-to-cart")).not.toBeInTheDocument();
    view.rerender(
      wrap(
        <MockWalletSession address="midnight_wallet" chain="midnight">
          <MarketListingRow listing={listing} />
        </MockWalletSession>,
      ),
    );
    expect(screen.getByRole("link", { name: "View" })).toHaveAttribute(
      "href",
      assetPath(listing.asset.unit, "cardano"),
    );
    expect(screen.queryByRole("link", { name: "Buy" })).not.toBeInTheDocument();
    expect(screen.queryByTestId("add-to-cart")).not.toBeInTheDocument();
  });
  it("keeps sale navigation/quantity identity without favorites or live-ask actions", () => {
    render(
      wrap(
        <MarketSaleRow
          sale={{
            ...listing,
            asset: { ...listing.asset, quantity: "10" },
            soldAt: new Date().toISOString(),
          }}
        />,
      ),
    );
    expect(screen.getByRole("link", { name: "Asset" })).toHaveAttribute(
      "href",
      assetPath(listing.asset.unit, "cardano"),
    );
    expect(
      screen.queryByRole("button", { name: /favorites/i }),
    ).not.toBeInTheDocument();
    expect(screen.getByTestId("asset-kind-badge")).toHaveAttribute(
      "data-kind",
      "token",
    );
    expect(screen.queryByRole("link", { name: "Buy" })).not.toBeInTheDocument();
    expect(screen.queryByTestId("add-to-cart")).not.toBeInTheDocument();
  });
});
