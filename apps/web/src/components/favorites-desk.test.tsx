import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import type { Listing } from "@aggro/types";
import { FavoritesDesk } from "./favorites-desk";
import { CartProvider } from "@/lib/cart";
import { ToastProvider } from "@/components/toast";
import { MockWalletSession } from "./wallet-session";
import { resetFavoriteStore, toggleFavorite } from "@/lib/favorites";

const unit = `${"d".repeat(56)}aa`;

function listing(seller: string, chain: Listing["chain"] = "cardano"): Listing {
  return {
    id: "fav-1",
    venue: "aggro",
    chain,
    utxo: { txHash: "ab".repeat(32), index: 0 },
    asset: {
      quantity: "1", policyId: "d".repeat(56), assetName: "aa", unit },
    name: "Spoopy",
    image: "",
    priceLovelace: "1200000000",
    seller,
    collectionPolicyId: "d".repeat(56),
  };
}

function renderDesk(address: string | null, seller: string, chain: Listing["chain"] = "cardano", failFirst = false) {
  if (address) {
    const book = toggleFavorite({}, address, { chain: chain ?? "cardano", unit }, 1);
    window.localStorage.setItem("aggro-favorites", JSON.stringify(book));
  }
  vi.stubGlobal(
    "fetch",
    vi.fn(async () => new Response(JSON.stringify({ listings: [listing(seller, chain)], collections: [] }), { headers: { "content-type": "application/json" } })),
  );
  if (failFirst) vi.mocked(fetch).mockRejectedValueOnce(new Error("API unavailable"));
  return render(
    <ToastProvider>
      <CartProvider>
        <MockWalletSession address={address} chain={address ? "cardano" : null}>
          <FavoritesDesk />
        </MockWalletSession>
      </CartProvider>
    </ToastProvider>,
  );
}

afterEach(() => {
  cleanup();
  resetFavoriteStore();
  vi.unstubAllGlobals();
});

describe("FavoritesDesk", () => {
  it("asks a guest to connect", () => {
    renderDesk(null, "addr_seller");
    expect(screen.getByRole("button", { name: "Connect" })).toBeInTheDocument();
    expect(screen.queryByTestId("favorites-grid")).not.toBeInTheDocument();
  });

  it("shows an empty book instead of a loading state", () => {
    renderDesk("addr_buyer", "addr_seller");
    window.localStorage.removeItem("aggro-favorites");
    resetFavoriteStore();
    cleanup();
    render(
      <ToastProvider>
        <CartProvider>
          <MockWalletSession address="addr_buyer" chain="cardano">
            <FavoritesDesk />
          </MockWalletSession>
        </CartProvider>
      </ToastProvider>,
    );
    expect(screen.getByText("No favorites yet. Open an asset and tap the heart.")).toBeInTheDocument();
    expect(screen.queryByText("Loading favorites…")).not.toBeInTheDocument();
  });

  it("recovers a failed favorites request without reconnecting", async () => {
    renderDesk("addr_buyer", "addr_seller", "cardano", true);
    expect(await screen.findByRole("alert")).toHaveTextContent("Couldn't load favorites.");
    fireEvent.click(screen.getByRole("button", { name: "Try again" }));
    expect(await screen.findByText("Spoopy")).toBeInTheDocument();
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  });

  it("shows buy and cart when the wallet can purchase the listing", async () => {
    renderDesk("addr_buyer", "addr_seller");
    expect(await screen.findByRole("button", { name: "Buy" })).toBeEnabled();
    expect(screen.getByTestId("add-to-cart")).toBeEnabled();
    const card = screen.getByTestId("listing-card");
    expect(screen.getByTestId("favorites-grid")).toHaveAttribute("data-total", "1");
    expect(within(screen.getByTestId("favorites-grid")).getByRole("feed", { name: "Favorites" })).toContainElement(card);
    expect(card).toHaveAttribute("data-asset-card", "true");
    expect(within(card).getByTestId("listed-badge")).toHaveTextContent("Listed");
    expect(within(card).getByText("Current ask")).toBeInTheDocument();
    expect(within(card).getByText("₳1200")).toBeInTheDocument();
    expect(within(card).getByRole("link", { name: "Spoopy", exact: true })).toHaveAttribute("href", `/asset/cardano/${unit}`);
    expect(card.querySelector(`a[href='/collections/cardano/${"d".repeat(56)}']`)).not.toBeNull();
    expect(card.querySelector("a a, a button, a input")).toBeNull();
    expect(within(card).getByRole("button", { name: "Buy" }).closest("a")).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Buy" }));
    expect(screen.getByRole("button", { name: "Confirm buy" })).toBeInTheDocument();
  });

  it("hides buy and cart when the connected wallet owns the listing", async () => {
    renderDesk("addr_seller", "addr_seller");
    await screen.findByText("Spoopy");
    expect(screen.queryByRole("button", { name: "Buy" })).not.toBeInTheDocument();
    expect(screen.queryByTestId("add-to-cart")).not.toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Unlist" })).toBeInTheDocument();
  });

  it("withholds buy and cart on the wrong chain", async () => {
    renderDesk("addr_buyer", "addr_seller", "midnight");
    await screen.findByText("Spoopy");
    expect(screen.queryByRole("button", { name: "Buy" })).not.toBeInTheDocument();
    expect(screen.queryByTestId("add-to-cart")).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Soon" })).toBeDisabled();
  });
});
