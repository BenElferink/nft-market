import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { ListingCard } from "./listing-card";
import { CartProvider } from "@/lib/cart";
import { MockWalletSession } from "@/components/wallet-session";
import { ToastProvider } from "@/components/toast";
import { assetPath, type Listing } from "@aggro/types";

afterEach(cleanup);
beforeEach(() => { listing.id = crypto.randomUUID(); });

const listing: Listing = {
  id: "t1",
  venue: "jpg-v3",
  utxo: { txHash: "aa", index: 0 },
  asset: { quantity: "1",
    policyId: "a".repeat(56),
    assetName: "01",
    unit: `${"a".repeat(56)}01`,
  },
  name: "Hero",
  image: "",
  priceLovelace: "42000000",
  seller: "addr_test",
  collectionPolicyId: "a".repeat(56),
  listedAt: new Date(Date.now() - 2 * 60 * 60 * 1000).toISOString(),
};

describe("ListingCard", () => {
  it("shows venue name and buy for a guest", () => {
    render(
      <ToastProvider>
        <CartProvider>
          <ListingCard listing={listing} showMigrate />
        </CartProvider>
      </ToastProvider>,
    );
    expect(screen.getByTestId("venue-badge")).toHaveTextContent("JPG Store");
    expect(screen.queryByTestId("asset-kind-badge")).not.toBeInTheDocument();
    expect(screen.getByTestId("listing-badges")).toHaveAttribute("data-stacked", "true");
    expect(screen.getByTestId("listing-badges")).toHaveClass("flex-col", "items-end");
    expect(screen.getByTestId("listing-badges").parentElement).toHaveClass("absolute", "right-2", "top-2");
    expect(screen.getByTestId("listing-badges").parentElement).not.toHaveClass("left-2");
    const venueBadge = screen.getByTestId("venue-badge");
    expect(venueBadge).toHaveAttribute("data-chain", "cardano");
    expect(venueBadge).toHaveTextContent("JPG Store");
    expect(venueBadge.querySelector(".chain-currency-symbol")).toHaveAttribute("data-chain", "cardano");
    expect(screen.queryByTestId("chain-badge")).not.toBeInTheDocument();
    expect(screen.getByText("₳42")).toBeInTheDocument();
    expect(screen.getByTestId("listed-ago")).toHaveTextContent(/ago$/);
    expect(screen.getByRole("button", { name: "Buy" })).toBeDisabled();
    expect(screen.getByRole("button", { name: /add to cart/i })).toBeDisabled();
    expect(screen.queryByText("Migrate")).not.toBeInTheDocument();
    expect(screen.getByRole("img", { name: "Hero" })).toHaveAttribute(
      "src",
      "/art/token.svg",
    );
  });

  it("keeps chain styling on the venue badge when showChain is false", () => {
    render(
      <ToastProvider>
        <CartProvider>
          <ListingCard listing={listing} showChain={false} />
        </CartProvider>
      </ToastProvider>,
    );
    expect(screen.queryByTestId("chain-badge")).not.toBeInTheDocument();
    expect(screen.getByTestId("venue-badge")).toHaveTextContent("JPG Store");
    expect(screen.getByTestId("venue-badge")).toHaveAttribute("data-chain", "cardano");
    expect(screen.queryByTestId("asset-kind-badge")).not.toBeInTheDocument();
  });

  it("truncates an oversized name and badges a burned listing", () => {
    render(
      <ToastProvider>
        <CartProvider>
          <ListingCard
            listing={{
              ...listing,
              name: "超長名稱🔥".repeat(24),
              asset: { ...listing.asset, quantity: "0" },
            }}
          />
        </CartProvider>
      </ToastProvider>,
    );
    const name = screen.getByText(/超長名稱/).closest("a");
    expect(name).toHaveClass("truncate");
    expect(screen.getByTestId("asset-kind-badge")).toHaveAttribute("data-kind", "burned");
    expect(screen.getByTestId("asset-kind-badge")).not.toHaveClass("chip-down");
    expect(screen.getByRole("button", { name: "Buy" })).toBeDisabled();
    expect(screen.getByRole("button", { name: /add to cart/i })).toBeDisabled();
  });

  it("shows Soon instead of Buy on a reserved chain", () => {
    render(
      <ToastProvider>
        <CartProvider>
          <ListingCard listing={{ ...listing, chain: "midnight" }} />
        </CartProvider>
      </ToastProvider>,
    );
    expect(screen.getByRole("button", { name: "Soon" })).toBeDisabled();
    expect(screen.getByTestId("venue-badge")).toHaveAttribute("data-chain", "midnight");
    expect(screen.getByText("◆42")).toBeInTheDocument();
    expect(screen.queryByText("₳42")).not.toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Buy" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /cart/i })).not.toBeInTheDocument();
  });

  it("keeps a blank name from blowing the card layout", () => {
    render(
      <ToastProvider>
        <CartProvider>
          <ListingCard listing={{ ...listing, name: "" }} />
        </CartProvider>
      </ToastProvider>,
    );
    expect(screen.getByTestId("listing-card")).toHaveClass("overflow-hidden", "rounded-2xl", "glass");
    expect(screen.getByText("₳42")).toHaveClass("tabular");
  });

  it("hides unsupported third-party spend actions", () => {
    render(
      <ToastProvider>
        <MockWalletSession address="addr_test" chain="cardano">
          <CartProvider>
            <ListingCard listing={{ ...listing, venue: "cnftio" }} showMigrate />
          </CartProvider>
        </MockWalletSession>
      </ToastProvider>,
    );
    expect(screen.queryByText("Unlist")).not.toBeInTheDocument();
    expect(screen.queryByText("Migrate")).not.toBeInTheDocument();
    expect(screen.queryByText("Buy")).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /cart/i })).not.toBeInTheDocument();
  });

  it("offers list instead of buy when the connected wallet holds the nft", () => {
    render(
      <ToastProvider>
        <MockWalletSession address="addr_buyer" chain="cardano" heldUnits={[listing.asset.unit]}>
          <CartProvider>
            <ListingCard listing={listing} />
          </CartProvider>
        </MockWalletSession>
      </ToastProvider>,
    );
    expect(screen.getByRole("link", { name: "List" })).toHaveAttribute(
      "href",
      assetPath(listing.asset.unit, "cardano"),
    );
    expect(screen.queryByRole("link", { name: "Buy" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Buy" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /cart/i })).not.toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Unlist" })).not.toBeInTheDocument();
  });

  it("opens buy from a callback instead of the asset page", () => {
    const onBuy = vi.fn();
    render(
      <ToastProvider>
        <CartProvider>
          <ListingCard listing={{ ...listing, venue: "aggro" }} onBuy={onBuy} />
        </CartProvider>
      </ToastProvider>,
    );
    expect(screen.queryByRole("link", { name: "Buy" })).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Buy" }));
    expect(onBuy).toHaveBeenCalledWith(expect.objectContaining({ venue: "aggro", id: listing.id }));
    expect(screen.getByRole("button", { name: /add to cart/i })).toBeInTheDocument();
  });

  it("badges a token listing", () => {
    render(
      <ToastProvider>
        <CartProvider>
          <ListingCard listing={{ ...listing, asset: { ...listing.asset, quantity: "1000" } }} />
        </CartProvider>
      </ToastProvider>,
    );
    expect(screen.getByTestId("asset-kind-badge")).toHaveAttribute("data-kind", "token");
    expect(screen.getByTestId("asset-kind-badge")).toHaveTextContent("Token");
    expect(screen.getByTestId("asset-kind-badge")).not.toHaveClass("chip-cardano");
  });

  it("paints Buy primary and cart ghost, and keeps dust prices tabular", () => {
    render(
      <ToastProvider>
        <CartProvider>
          <ListingCard listing={{ ...listing, venue: "aggro", name: "   ", priceLovelace: "1" }} />
        </CartProvider>
      </ToastProvider>,
    );
    expect(screen.getByRole("link", { name: "Buy" })).toHaveClass("btn-primary");
    expect(screen.getByTestId("add-to-cart")).toHaveClass("btn-ghost");
    expect(screen.getByTestId("add-to-cart")).not.toHaveClass("btn-ghost-invert");
    expect(screen.getByText("₳0.000001")).toHaveClass("tabular");
  });

  it("hides price, buy, and cart on an unlisted stub and still links the asset", () => {
    render(
      <ToastProvider>
        <CartProvider>
          <ListingCard
            listing={{
              ...listing,
              seller: "",
              priceLovelace: "0",
              venue: "aggro",
            }}
          />
        </CartProvider>
      </ToastProvider>,
    );
    expect(screen.queryByText("₳0")).not.toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Buy" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /cart/i })).not.toBeInTheDocument();
    expect(screen.getByTestId("unlisted-badge")).toHaveTextContent("Unlisted");
    expect(screen.queryByTestId("venue-badge")).not.toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Hero" })).toHaveAttribute(
      "href",
      `/asset/cardano/${listing.asset.unit}`,
    );
  });

  it("shows Soon on Dogecoin and View on a wrong-chain session", () => {
    const { rerender } = render(
      <ToastProvider>
        <CartProvider>
          <ListingCard listing={{ ...listing, chain: "midnight" }} />
        </CartProvider>
      </ToastProvider>,
    );
    expect(screen.getByRole("button", { name: "Soon" })).toHaveClass("btn-ghost");
    expect(screen.getByText("◆42")).toBeInTheDocument();
    expect(screen.queryByText("₳42")).not.toBeInTheDocument();
    rerender(
      <ToastProvider>
        <MockWalletSession address="bc1qaggro" chain="midnight">
          <CartProvider>
            <ListingCard listing={listing} />
          </CartProvider>
        </MockWalletSession>
      </ToastProvider>,
    );
    expect(screen.getByRole("link", { name: "View" })).toHaveClass("btn-ghost");
    expect(screen.queryByRole("link", { name: "Buy" })).not.toBeInTheDocument();
  });
});
