import { beforeEach } from "vitest";
import { mockBaseLoyalty } from "@/test/loyalty-fixtures";
beforeEach(mockBaseLoyalty);
import type { ReactNode } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { AddToCart, CART_STORAGE_KEY, CartLink, CartProvider } from "./cart";
import { MockWalletSession } from "@/components/wallet-session";
import { ToastProvider } from "@/components/toast";
import type { Listing, TxIntent } from "@aggro/types";
import type { SubmitIntentResult } from "@/lib/submit-intent";

afterEach(() => { cleanup(); vi.unstubAllGlobals(); });

const alpha: Listing = {
  id: "aggro:ask:1",
  venue: "aggro",
  utxo: { txHash: "bb", index: 0 },
  asset: { quantity: "1",
    policyId: "a".repeat(56),
    assetName: "02",
    unit: `${"a".repeat(56)}02`,
  },
  name: "Alpha",
  image: "",
  priceLovelace: "88000000",
  seller: "addr_seller",
  collectionPolicyId: "a".repeat(56),
};

const relic: Listing = {
  id: "wayup:ask:3",
  venue: "aggro",
  utxo: { txHash: "cc", index: 1 },
  asset: { quantity: "1",
    policyId: "b".repeat(56),
    assetName: "03",
    unit: `${"b".repeat(56)}03`,
  },
  name: "Relic #1",
  image: "",
  priceLovelace: "55000000",
  seller: "addr_relic_seller",
  collectionPolicyId: "b".repeat(56),
};

const collections = [
  { policyId: "a".repeat(56), royaltyBps: 500, ownerAddress: "addr_hero" },
  { policyId: "b".repeat(56), royaltyBps: 200, ownerAddress: "addr_relic" },
];

function wrap(
  children: ReactNode,
  address?: string,
  submitIntent?: (intent: TxIntent) => Promise<SubmitIntentResult>,
) {
  const cart = (
    <CartProvider collections={collections}>
      <CartLink />
      {children}
    </CartProvider>
  );
  return (
    <ToastProvider>
      {address ? (
        <MockWalletSession address={address} chain="cardano" submitIntent={submitIntent}>
          {cart}
        </MockWalletSession>
      ) : (
        cart
      )}
    </ToastProvider>
  );
}

async function addToCart(
  listings: Listing[],
  address?: string,
  submitIntent?: (intent: TxIntent) => Promise<SubmitIntentResult>,
) {
  render(
    wrap(
      listings.map((item) => <AddToCart key={item.id} listing={item} />),
      address,
      submitIntent,
    ),
  );
  for (const button of screen.getAllByTestId("add-to-cart")) {
    fireEvent.click(button);
  }
  await waitFor(() =>
    expect(screen.getAllByTestId("toast").some((node) => /added .+ to cart/i.test(node.textContent ?? ""))).toBe(
      true,
    ),
  );
  expect(screen.queryByTestId("cart-drawer")).not.toBeInTheDocument();
  fireEvent.click(screen.getByRole("button", { name: /^cart/i }));
  await waitFor(() => expect(screen.getByTestId("cart-drawer")).toBeInTheDocument());
}

describe("cart breakdown", () => {
  it("shows collection royalties for the listing's policy", async () => {
    await addToCart([alpha]);
    expect(screen.getByTestId("fee-breakdown")).toHaveTextContent("Collections royalties");
    expect(screen.getByTestId("fee-breakdown")).toHaveTextContent("₳4.4");
    expect(screen.getByTestId("fee-breakdown")).toHaveTextContent("Sellers");
    expect(screen.getByTestId("fee-breakdown")).not.toHaveTextContent("addr_hero");
    expect(screen.getByTestId("tx-breakdown-total")).toHaveTextContent("₳95");
    expect(screen.getByTestId("fee-breakdown")).toHaveTextContent("₳83.6");
    expect(screen.getByTestId("fee-breakdown")).not.toHaveTextContent("Seller 1% tax");
    expect(screen.getByTestId("fee-breakdown")).toHaveTextContent("₳5");
  });

  it("applies each collection's royalty across two collections", async () => {
    await addToCart([alpha, relic]);
    const preview = screen.getByTestId("fee-breakdown");
    expect(preview).toHaveTextContent("Sellers");
    expect(preview).toHaveTextContent("₳137.5");
    expect(preview).toHaveTextContent("Collections royalties");
    expect(preview).toHaveTextContent("₳5.5");
    expect(preview).not.toHaveTextContent("₳83.6");
    expect(preview).toHaveTextContent("₳5.5");
    expect(preview).not.toHaveTextContent("Seller 1% tax");
    expect(preview).toHaveTextContent("₳25");
    expect(screen.getByTestId("tx-breakdown-total")).toHaveTextContent("₳172");
  });

  it("disables signing while a missing royalty loads, then reports a failed lookup", async () => {
    vi.stubGlobal("fetch", vi.fn().mockImplementation(async () => new Response('{"error":"Collection lookup is unavailable."}', { status: 503, headers: { "content-type": "application/json" } })));
    const unknown = { ...alpha, collectionPolicyId: "c".repeat(56) };
    await addToCart([unknown], "addr_buyer");
    expect(screen.getByTestId("cart-sign")).toBeDisabled();
    await waitFor(() => expect(screen.getByRole("alert")).toHaveTextContent("Collection lookup is unavailable."));
    expect(screen.queryByTestId("fee-breakdown")).not.toBeInTheDocument();
  });

  it("does not invent royalties when the collection rate is 0 or omitted", async () => {
    const none = [
      { policyId: "a".repeat(56), royaltyBps: 0, ownerAddress: "addr_hero" },
      { policyId: "b".repeat(56), ownerAddress: "addr_relic" },
    ];
    render(
      <ToastProvider>
        <CartProvider collections={none}>
          <CartLink />
          <AddToCart listing={alpha} />
          <AddToCart listing={relic} />
        </CartProvider>
      </ToastProvider>,
    );
    fireEvent.click(screen.getAllByTestId("add-to-cart")[0]!);
    fireEvent.click(screen.getAllByTestId("add-to-cart")[1]!);
    fireEvent.click(screen.getByRole("button", { name: /^cart/i }));
    await waitFor(() => expect(screen.getByTestId("cart-drawer")).toBeInTheDocument());
    expect(screen.getByTestId("fee-breakdown")).not.toHaveTextContent("Collections royalties");
    expect(screen.getByTestId("tx-breakdown-total")).toHaveTextContent("₳172");
    expect(screen.getByTestId("fee-breakdown")).toHaveTextContent("Sellers");
    expect(screen.getByTestId("fee-breakdown")).toHaveTextContent("₳143");
  });

  it("does not double-charge when the same listing is added twice", async () => {
    render(
      wrap(
        <>
          <AddToCart listing={alpha} />
          <AddToCart listing={alpha} />
        </>,
      ),
    );
    fireEvent.click(screen.getAllByTestId("add-to-cart")[0]!);
    await waitFor(() => expect(screen.getByTestId("toast")).toHaveTextContent(/added/i));
    expect(screen.queryByTestId("cart-drawer")).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: /^cart/i }));
    await waitFor(() => expect(screen.getByTestId("cart-drawer")).toBeInTheDocument());
    expect(screen.getAllByTestId("tx-breakdown-total")[0]).toHaveTextContent("₳95");
    expect(screen.getAllByTestId("add-to-cart").every((button) => button.textContent?.includes("Remove from cart"))).toBe(
      true,
    );
  });

  it("paints add as ghost and remove as inverted ghost", async () => {
    render(wrap(<AddToCart listing={alpha} />));
    const button = screen.getByTestId("add-to-cart");
    expect(button).toHaveClass("btn-ghost");
    expect(button).not.toHaveClass("btn-ghost-invert");
    fireEvent.click(button);
    await waitFor(() =>
      expect(screen.getByRole("button", { name: /remove from cart/i })).toHaveClass("btn-ghost-invert"),
    );
    expect(screen.getByTestId("add-to-cart")).toHaveClass("btn-ghost");
  });

  it("toasts in success tone when a listing is removed from the cart", async () => {
    render(wrap(<AddToCart listing={alpha} />));
    fireEvent.click(screen.getByTestId("add-to-cart"));
    await waitFor(() => expect(screen.getByTestId("toast")).toHaveTextContent(/added alpha to cart/i));
    expect(screen.getByTestId("toast")).toHaveAttribute("data-tone", "ok");
    fireEvent.click(screen.getByRole("button", { name: /remove from cart/i }));
    await waitFor(() =>
      expect(screen.getAllByTestId("toast").some((node) => /removed alpha from cart/i.test(node.textContent ?? ""))).toBe(
        true,
      ),
    );
    const removed = screen.getAllByTestId("toast").find((node) => /removed alpha from cart/i.test(node.textContent ?? ""))!;
    expect(removed).toHaveAttribute("data-tone", "ok");
    fireEvent.click(within(removed).getByTestId("toast-dismiss"));
    await waitFor(() =>
      expect(screen.queryAllByTestId("toast").every((node) => !/removed alpha from cart/i.test(node.textContent ?? ""))).toBe(
        true,
      ),
    );
  });

  it("blocks signing when a connected seller put their own listing in the cart", async () => {
    await addToCart([alpha], "addr_seller");
    expect(screen.getByTestId("cart-sign")).toHaveTextContent("Remove your own listings");
    expect(screen.getByTestId("cart-sign")).toBeDisabled();
  });

  it("clears listings after a successful checkout", async () => {
    await addToCart([alpha], "addr_buyer", async () => ({ status: "ok", message: "Bought Alpha" }));
    fireEvent.click(screen.getByTestId("cart-sign"));
    await waitFor(() => expect(screen.queryByTestId("cart-drawer")).not.toBeInTheDocument());
    expect(screen.getByRole("button", { name: "Cart" })).toBeInTheDocument();
    expect(localStorage.getItem(CART_STORAGE_KEY)).toBe("[]");
    expect(screen.getByRole("button", { name: /add to cart/i })).toBeInTheDocument();
  });

  it("latches checkout before a reentrant wallet attempt can sign twice", async () => {
    const submit = vi.fn(async () => {
      if (submit.mock.calls.length === 1) screen.getByTestId("cart-sign").click();
      return { status: "error", message: "Build refused" } as SubmitIntentResult;
    });
    await addToCart([alpha], "addr_buyer", submit);
    fireEvent.click(screen.getByTestId("cart-sign"));
    await waitFor(() => expect(submit).toHaveBeenCalledTimes(1));
    expect(await screen.findByRole("alert")).toHaveTextContent("Build refused");
  });

  it("keeps listings when checkout fails", async () => {
    await addToCart([alpha], "addr_buyer", async () => ({ status: "error", message: "Checkout failed" }));
    fireEvent.click(screen.getByTestId("cart-sign"));
    expect(await screen.findByRole("alert")).toHaveTextContent("Checkout failed");
    expect(screen.getByTestId("cart-drawer")).toBeInTheDocument();
    expect(screen.getByTestId("cart-sign")).toBeInTheDocument();
    expect(localStorage.getItem(CART_STORAGE_KEY)).toContain(alpha.id);
  });

  it("does not show a breakdown on an empty cart", async () => {
    render(wrap(null));
    fireEvent.click(screen.getByRole("button", { name: "Cart" }));
    await waitFor(() => expect(screen.getByTestId("cart-drawer")).toBeInTheDocument());
    expect(screen.getByText(/nothing here yet/i)).toBeInTheDocument();
    expect(screen.queryByTestId("fee-breakdown")).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Close drawer" }));
    expect(screen.getByRole("button", { name: "Cart" })).toHaveClass("btn-ghost");
    expect(screen.queryByText("1")).not.toBeInTheDocument();
  });

  it("refuses an 11th listing so a bulk buy cannot exceed the 10-asset cap", async () => {
    const extras = Array.from({ length: 11 }, (_, index) => ({
      ...alpha,
      id: `cap:${index}`,
      name: `Cap ${index}`,
    }));
    render(
      wrap(
        extras.map((item) => <AddToCart key={item.id} listing={item} />),
      ),
    );
    for (const button of screen.getAllByTestId("add-to-cart")) {
      fireEvent.click(button);
    }
    await waitFor(() => expect(screen.getByRole("button", { name: "Cart, 10 items" })).toBeInTheDocument());
  });

  it("recovers listings from localStorage after a remount", async () => {
    const { unmount } = render(wrap(<AddToCart listing={alpha} />));
    fireEvent.click(screen.getByTestId("add-to-cart"));
    await waitFor(() => expect(screen.getByRole("button", { name: /cart, 1 items/i })).toBeInTheDocument());
    unmount();
    render(wrap(<AddToCart listing={alpha} />));
    await waitFor(() => expect(screen.getByRole("button", { name: /cart, 1 items/i })).toBeInTheDocument());
    expect(screen.getByRole("button", { name: /remove from cart/i })).toBeInTheDocument();
  });

  it("ignores corrupt localStorage and starts empty", async () => {
    localStorage.setItem(CART_STORAGE_KEY, "{nope");
    render(wrap(null));
    await waitFor(() => expect(screen.getByRole("button", { name: "Cart" })).toBeInTheDocument());
    fireEvent.click(screen.getByRole("button", { name: "Cart" }));
    await waitFor(() => expect(screen.getByTestId("cart-drawer")).toBeInTheDocument());
    expect(screen.getByText(/nothing here yet/i)).toBeInTheDocument();
  });

  it("adopts listings written by another tab", async () => {
    render(wrap(<AddToCart listing={alpha} />));
    await waitFor(() => expect(screen.getByRole("button", { name: "Cart" })).toBeInTheDocument());
    const raw = JSON.stringify([alpha]);
    localStorage.setItem(CART_STORAGE_KEY, raw);
    window.dispatchEvent(new StorageEvent("storage", { key: CART_STORAGE_KEY, newValue: raw }));
    await waitFor(() => expect(screen.getByRole("button", { name: /cart, 1 items/i })).toBeInTheDocument());
    expect(screen.getByRole("button", { name: /remove from cart/i })).toBeInTheDocument();
  });
});

it("routes fee verification recovery to Discounts and closes the cart", async () => {
  const { publicAPI } = await import("@/lib/public-api");
  vi.spyOn(publicAPI, "loyaltyQuote").mockRejectedValueOnce(new Error("Verify wallet ownership"));
  await addToCart([alpha], "addr_buyer");
  const link = await screen.findByRole("link", { name: "Manage fee verification and holder benefits" });
  expect(link).toHaveAttribute("href", "/discounts");
  link.addEventListener("click", event => event.preventDefault());
  fireEvent.click(link);
  await waitFor(() => expect(screen.queryByRole("link", { name: "Manage fee verification and holder benefits" })).not.toBeInTheDocument());
});
