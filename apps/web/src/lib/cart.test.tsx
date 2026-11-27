import * as recovery from "./pending-transaction";
import * as spentListings from "./spent-listings";
import { beforeEach } from "vitest";
import { mockBaseLoyalty } from "@/test/loyalty-fixtures";
beforeEach(mockBaseLoyalty);
import type { ReactNode } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { AddToCart, CART_STORAGE_KEY, CartLink, CartProvider, cartAcceptsListing, useCart } from "./cart";
import { MockWalletSession, useWalletSession, WalletSessionContext } from "@/components/wallet-session";
import { ToastProvider } from "@/components/toast";
import type { Listing, TxIntent } from "@aggro/types";
import type { SubmitIntentResult } from "@/lib/submit-intent";
import { evaluateSubmit } from "@/lib/submit-intent";
import { SERVICE_ADDRESS, VENUE_ADDRESSES } from "@aggro/types";
import { buyIntent, legacyFeePolicy } from "@aggro/tx";
import * as approved from "@aggro/tx/approved-release";
import * as feeQuote from "@/lib/use-fee-quote";

afterEach(() => { cleanup(); vi.unstubAllGlobals(); vi.restoreAllMocks(); });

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

function ProviderToken({ token, children }: { token: object; children: ReactNode }) {
  const session = useWalletSession();
  return <WalletSessionContext.Provider value={{ ...session, sessionToken: token }}>{children}</WalletSessionContext.Provider>;
}

async function addToCart(
  listings: Listing[],
  address?: string,
  submitIntent?: (intent: TxIntent) => Promise<SubmitIntentResult>,
) {
  const view = render(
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
  return view;
}

describe("cart breakdown", () => {
  it("discloses the receipt alongside prepared legacy cart terms before signing", async () => {
    const legacy: Listing = { ...alpha, venue: "jpg-v2", marketProfile: "jpg-legacy-buysell", marketAddress: VENUE_ADDRESSES["jpg-v2-buysell"] };
    const reviewed: TxIntent = { kind: "buy", venue: "jpg-v2", aggroService: true, payouts: [{ address: "addr_buyer", label: "ADA with your NFT", lovelace: "1500000" }], notes: [], description: "Legacy purchase", build: { action: "buy", listings: [legacy] } };
    vi.spyOn(feeQuote, "useFeeQuote").mockReturnValue({ intent: reviewed, refresh: vi.fn(), error: undefined, errorStage: undefined, needsWallet: false, loading: false });
    const raw = JSON.stringify([legacy]);
    localStorage.setItem(CART_STORAGE_KEY, raw);
    window.dispatchEvent(new StorageEvent("storage", { key: CART_STORAGE_KEY, newValue: raw }));
    render(wrap(null, "addr_buyer"));
    fireEvent.click(screen.getByRole("button", { name: /^cart/i }));
    const drawer = await screen.findByTestId("cart-drawer");
    expect(within(drawer).getByTestId("fee-receipt-notice")).toHaveTextContent("persistent Aggro fee receipt");
    expect(within(drawer).getByTestId("fee-breakdown")).toHaveTextContent("ADA with your NFT");
  });

  it("rejects current and recovered receipt targets while retaining ordinary cart assets", async () => {
    const key = "ab".repeat(28), policyId = legacyFeePolicy(key), assetName = "01".repeat(32);
    vi.spyOn(approved, "approvedFeeAuthorizationKeys").mockReturnValue([key]);
    const receipt = { ...alpha, id: "receipt", name: "Receipt", asset: { policyId, assetName, unit: policyId + assetName, quantity: "1" } };
    const raw = JSON.stringify([receipt, alpha]);
    localStorage.setItem(CART_STORAGE_KEY, raw);
    window.dispatchEvent(new StorageEvent("storage", { key: CART_STORAGE_KEY, newValue: raw }));
    render(wrap(<AddToCart listing={receipt} />));
    expect(screen.getByTestId("add-to-cart")).toBeDisabled();
    fireEvent.click(screen.getByRole("button", { name: /^cart/i }));
    const drawer = await screen.findByTestId("cart-drawer");
    expect(drawer).toHaveTextContent("Alpha");
    expect(drawer).not.toHaveTextContent("Receipt");
  });

  it("shows collection royalties for the listing's policy", async () => {
    await addToCart([alpha]);
    expect(screen.getByTestId("fee-breakdown")).toHaveTextContent("Collection royalties");
    expect(screen.getByTestId("fee-breakdown")).toHaveTextContent("₳4.4");
    expect(screen.getByTestId("fee-breakdown")).toHaveTextContent("Seller");
    expect(screen.getByTestId("fee-breakdown")).not.toHaveTextContent("addr_hero");
    expect(screen.getByTestId("tx-breakdown-total")).toHaveTextContent("₳95");
    expect(screen.getByTestId("fee-breakdown")).toHaveTextContent("₳83.6");
    expect(screen.getByTestId("fee-breakdown")).not.toHaveTextContent("Seller 1% tax");
    expect(screen.getByTestId("fee-breakdown")).toHaveTextContent("₳5");
  });

  it("applies each collection's royalty across two collections", async () => {
    await addToCart([alpha, relic]);
    const preview = screen.getByTestId("fee-breakdown");
    expect(preview).toHaveTextContent("Seller");
    expect(preview).toHaveTextContent("₳83.6");
    expect(preview).toHaveTextContent("₳53.9");
    expect(preview).toHaveTextContent("Collection royalties");
    expect(preview).toHaveTextContent("₳4.4");
    expect(preview).toHaveTextContent("₳1.1");
    expect(screen.getAllByTestId("order-review")).toHaveLength(2);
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
    expect(screen.getByTestId("fee-breakdown")).not.toHaveTextContent("Collection royalties");
    expect(screen.getByTestId("tx-breakdown-total")).toHaveTextContent("₳172");
    expect(screen.getByTestId("fee-breakdown")).toHaveTextContent("Seller");
    expect(screen.getByTestId("fee-breakdown")).toHaveTextContent("₳88");
    expect(screen.getByTestId("fee-breakdown")).toHaveTextContent("₳55");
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
    expect(screen.getAllByTestId("add-to-cart").every((button) => `${button.textContent}${button.getAttribute("aria-label")}`.includes("Remove from cart"))).toBe(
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
      utxo: { txHash: alpha.utxo.txHash, index },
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

  it("keeps a cart saved before ipfs:// references, whose image is a gateway URL", async () => {
    const cid = "QmSRFNTxHizrcoXuNb2oKbkSgKpt6npXw8PN7WEh6hLSbQ";
    const old = { ...alpha, image: `https://gateway.pinata.cloud/ipfs/${cid}/a.png?filename=a.png` };
    const raw = JSON.stringify([old, { ...alpha, id: "ref", utxo: { txHash: "cd".repeat(32), index: 1 }, image: `ipfs://${cid}/b.png` }]);
    localStorage.setItem(CART_STORAGE_KEY, raw);
    window.dispatchEvent(new StorageEvent("storage", { key: CART_STORAGE_KEY, newValue: raw }));
    render(wrap(null));
    await waitFor(() => expect(screen.getByRole("button", { name: /cart, \d+ items?/i })).toBeInTheDocument());
    fireEvent.click(screen.getByRole("button", { name: /^cart/i }));
    const drawer = await screen.findByTestId("cart-drawer");
    // The saved rows still render, and their media goes through the API only.
    expect(drawer).toHaveTextContent("Alpha");
    expect(drawer.querySelector(`img[src*="gateway.pinata.cloud"]`)).toBeNull();
    expect(JSON.parse(localStorage.getItem(CART_STORAGE_KEY)!)[0].image).toBe(old.image);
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

describe("explicit cart source reviews", () => {
  it.each(["provider", "address-set"])("ignores an old cart completion after a same-address %s change", async change => {
    let token = {}, addresses = ["addr_buyer"];
    let finish!: (result: SubmitIntentResult) => void;
    const submit = vi.fn(() => new Promise<SubmitIntentResult>(resolve => { finish = resolve; }));
    const hide = vi.spyOn(spentListings, "hideIntentListings");
    const view = () => <ToastProvider><MockWalletSession address="addr_buyer" addresses={addresses} chain="cardano" networkId={1} submitIntent={submit}><ProviderToken token={token}><CartProvider collections={collections}><CartLink /><AddToCart listing={alpha} /></CartProvider></ProviderToken></MockWalletSession></ToastProvider>;
    const { rerender } = render(view());
    fireEvent.click(screen.getByTestId("add-to-cart"));
    fireEvent.click(screen.getByRole("button", { name: /^cart/i }));
    await waitFor(() => expect(screen.getByTestId("cart-sign")).toBeEnabled());
    fireEvent.click(screen.getByTestId("cart-sign"));
    await waitFor(() => expect(submit).toHaveBeenCalledOnce());
    if (change === "provider") token = {};
    else addresses = ["addr_buyer", "addr_another_owner"];
    rerender(view());
    await act(async () => { finish({ status: "ok", message: "Previous session completed" }); });
    expect(localStorage.getItem(CART_STORAGE_KEY)).toContain(alpha.id);
    expect(screen.getByTestId("cart-drawer")).toBeInTheDocument();
    expect(hide).not.toHaveBeenCalled();
  });

  it("keeps an incompatible cart intact until the user selects a compatible subset", async () => {
    const legacy: Listing = { ...relic, venue: "jpg-v2", marketProfile: "jpg-legacy-buysell", marketAddress: VENUE_ADDRESSES["jpg-v2-buysell"] };
    const submit = vi.fn<(intent: TxIntent) => Promise<SubmitIntentResult>>(async () => ({ status: "ok", message: "Selected purchase confirmed" }));
    await addToCart([alpha, legacy], "addr_buyer", submit);
    expect(screen.getByTestId("cart-sign")).toBeDisabled();
    expect(screen.getByRole("alert")).toHaveTextContent(/separate transaction/);
    expect(submit).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole("checkbox", { name: "Select Relic #1" }));
    await waitFor(() => expect(screen.getByTestId("cart-sign")).toBeEnabled());
    expect(screen.getByTestId("cart-selection")).toHaveTextContent("1 of 2 sources selected");
    fireEvent.click(screen.getByTestId("cart-sign"));
    await waitFor(() => expect(submit).toHaveBeenCalledOnce());
    expect(submit.mock.calls[0][0]).toMatchObject({ build: { action: "buy", listings: [alpha] } });
    expect(JSON.parse(localStorage.getItem(CART_STORAGE_KEY)!)).toEqual([legacy]);
  });

  it("does not add a new source to an open review automatically", async () => {
    await addToCart([alpha], "addr_buyer");
    act(() => {
      const raw = JSON.stringify([alpha, relic]);
      localStorage.setItem(CART_STORAGE_KEY, raw);
      window.dispatchEvent(new StorageEvent("storage", { key: CART_STORAGE_KEY, newValue: raw }));
    });
    expect(screen.getByRole("checkbox", { name: "Select Alpha" })).toBeChecked();
    expect(screen.getByRole("checkbox", { name: "Select Relic #1" })).not.toBeChecked();
    expect(screen.getByTestId("cart-selection")).toHaveTextContent("1 of 2 sources selected");
    expect(screen.getAllByTestId("order-review")).toHaveLength(1);
  });

  it("requires selection of a replaced output even when its display ID is unchanged", async () => {
    await addToCart([alpha], "addr_buyer");
    act(() => {
      const raw = JSON.stringify([{ ...alpha, utxo: { txHash: "replacement", index: 1 }, priceLovelace: "90000000" }]);
      localStorage.setItem(CART_STORAGE_KEY, raw);
      window.dispatchEvent(new StorageEvent("storage", { key: CART_STORAGE_KEY, newValue: raw }));
    });
    expect(screen.getByRole("checkbox", { name: "Select Alpha" })).not.toBeChecked();
    expect(screen.getByTestId("cart-selection")).toHaveTextContent("selected source changed");
    expect(screen.getByTestId("cart-sign")).toBeDisabled();
    fireEvent.click(screen.getByRole("checkbox", { name: "Select Alpha" }));
    await waitFor(() => expect(screen.getByTestId("cart-sign")).toBeEnabled());
    expect(screen.getByTestId("order-review")).toHaveAttribute("data-source", "replacement#1");
  });

  it("blocks the entire multi-source review after replacement until a new explicit selection", async () => {
    const submit = vi.fn<(intent: TxIntent) => Promise<SubmitIntentResult>>(async () => ({ status: "error", message: "Stop at mock wallet" }));
    await addToCart([alpha, relic], "addr_buyer", submit);
    const replace = (txHash: string) => act(() => {
      const raw = JSON.stringify([{ ...alpha, utxo: { txHash, index: 1 } }, relic]);
      localStorage.setItem(CART_STORAGE_KEY, raw);
      window.dispatchEvent(new StorageEvent("storage", { key: CART_STORAGE_KEY, newValue: raw }));
    });
    replace("replacement");
    expect(screen.getByRole("checkbox", { name: "Select Relic #1" })).toBeChecked();
    expect(screen.getByRole("checkbox", { name: "Select Alpha" })).not.toBeChecked();
    expect(screen.getByTestId("cart-sign")).toBeDisabled();
    expect(screen.queryByTestId("fee-breakdown")).not.toBeInTheDocument();
    expect(submit).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole("checkbox", { name: "Select Alpha" }));
    await waitFor(() => expect(screen.getByTestId("cart-sign")).toBeEnabled());
    expect(screen.getByTestId("cart-selection")).not.toHaveTextContent("changed");
    expect(screen.getAllByTestId("order-review")).toHaveLength(2);
    fireEvent.click(screen.getByTestId("cart-sign"));
    await waitFor(() => expect(submit).toHaveBeenCalledOnce());
    expect(submit.mock.calls[0][0].build).toMatchObject({ action: "buy", listings: [{ utxo: { txHash: "replacement", index: 1 } }, relic] });
    replace("replacement-again");
    expect(screen.getByTestId("cart-sign")).toBeDisabled();
    fireEvent.click(screen.getByRole("button", { name: "Close drawer" }));
    fireEvent.click(screen.getByRole("button", { name: /^cart/i }));
    await waitFor(() => expect(screen.getByTestId("cart-sign")).toBeEnabled());
    expect(screen.getByTestId("cart-selection")).not.toHaveTextContent("changed");
    expect(screen.getByRole("checkbox", { name: "Select Alpha" })).toBeChecked();
    expect(submit).toHaveBeenCalledOnce();
  });

  it("retains a replacement output after the original signed output confirms", async () => {
    const hide = vi.spyOn(spentListings, "hideIntentListings");
    let finish!: (result: SubmitIntentResult) => void;
    const submit = vi.fn(() => new Promise<SubmitIntentResult>(resolve => { finish = resolve; }));
    await addToCart([alpha], "addr_buyer", submit);
    fireEvent.click(screen.getByTestId("cart-sign"));
    await waitFor(() => expect(submit).toHaveBeenCalledOnce());
    const replacement = { ...alpha, utxo: { txHash: "replacement", index: 1 } };
    act(() => {
      const raw = JSON.stringify([replacement, relic]);
      localStorage.setItem(CART_STORAGE_KEY, raw);
      window.dispatchEvent(new StorageEvent("storage", { key: CART_STORAGE_KEY, newValue: raw }));
    });
    await act(async () => { finish({ status: "ok", message: "Original purchase confirmed" }); });
    expect(JSON.parse(localStorage.getItem(CART_STORAGE_KEY)!)).toEqual([replacement, relic]);
    expect(hide.mock.calls.at(-1)?.[0].build).toMatchObject({ action: "buy", listings: [] });
    expect(screen.getByRole("checkbox", { name: "Select Relic #1" })).not.toBeChecked();
    expect(screen.getByTestId("cart-sign")).toBeDisabled();
  });

  it("lets the user exclude their own or unverified source before reviewing a purchase", async () => {
    const unverified: Listing = { ...relic, venue: "jamonbread", marketProfile: "unverified", seller: "addr_other" };
    const raw = JSON.stringify([alpha, unverified]);
    localStorage.setItem(CART_STORAGE_KEY, raw);
    window.dispatchEvent(new StorageEvent("storage", { key: CART_STORAGE_KEY, newValue: raw }));
    render(wrap(null, "addr_seller"));
    fireEvent.click(screen.getByRole("button", { name: /^cart/i }));
    expect(screen.getByTestId("cart-sign")).toBeDisabled();
    fireEvent.click(screen.getByRole("checkbox", { name: "Select Alpha" }));
    expect(screen.getByRole("checkbox", { name: "Select Alpha" })).toBeDisabled();
    fireEvent.click(screen.getByRole("checkbox", { name: "Select Relic #1" }));
    expect(screen.getByRole("checkbox", { name: "Select Relic #1" })).toBeDisabled();
    expect(screen.getByTestId("cart-selection")).toHaveTextContent("0 of 2");
    expect(screen.getByTestId("cart-sign")).toBeDisabled();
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


it("preserves pending checkout and retries only the saved signature", async () => {
  const hash = "d".repeat(64);
  const confirmed = vi.spyOn(recovery, "pendingConfirmed").mockResolvedValue(false);
  const retry = vi.spyOn(recovery, "retryPending").mockResolvedValue("Original signed transaction resent. Waiting for confirmation.");
  const hide = vi.spyOn(spentListings, "hideIntentListings");
  const submit = vi.fn(async (intent: TxIntent): Promise<SubmitIntentResult> => {
    recovery.rememberPending({ kind: "market", hash, wallet: "addr_buyer", request: { intent, cbor: "00", witnesses: "00" } });
    return { status: "pending", hash, message: recovery.pendingMessage(hash) };
  });
  await addToCart([alpha], "addr_buyer", submit);
  fireEvent.click(screen.getByTestId("cart-sign"));
  await waitFor(() => expect(screen.getByTestId("cart-pending")).toHaveTextContent(hash));
  expect(screen.getByTestId("cart-pending")).toHaveTextContent("do not sign a replacement");
  expect(localStorage.getItem(CART_STORAGE_KEY)).toContain(alpha.id);
  expect(hide).not.toHaveBeenCalled();
  expect(screen.getByTestId("cart-sign")).toHaveTextContent("Check transaction status");
  fireEvent.click(screen.getByTestId("cart-sign"));
  await waitFor(() => expect(confirmed).toHaveBeenCalledOnce());
  expect(submit).toHaveBeenCalledOnce();
  fireEvent.click(screen.getByRole("button", { name: "Retry previous signed transaction" }));
  await waitFor(() => expect(retry).toHaveBeenCalledOnce());
  expect(retry.mock.calls[0][0]).toEqual(recovery.pendingTransaction("addr_buyer"));
  expect(submit).toHaveBeenCalledOnce();
  expect(screen.getByTestId("cart-drawer")).toBeInTheDocument();
  expect(localStorage.getItem(CART_STORAGE_KEY)).toContain(alpha.id);
});

it("shows an earlier saved purchase that becomes pending after the cart opens", async () => {
  const hash = "21".repeat(32);
  const original = buyIntent([relic], 0n);
  const sign = vi.fn(async () => "aabb");
  const build = vi.fn(async () => ({ cbor: "deadbeef", hash: "22".repeat(32) }));
  const submit = vi.fn(async (intent: TxIntent) => {
    recovery.rememberPending({ kind: "market", hash, wallet: SERVICE_ADDRESS, request: { intent: original, cbor: "00", witnesses: "00" } });
    return evaluateSubmit({
      intent, connected: true, address: SERVICE_ADDRESS, networkId: 1,
      walletApi: { signTx: sign },
      hooks: { buildUnsigned: build, transactionStatus: async () => ({ confirmed: false }) },
    });
  });
  await addToCart([alpha], SERVICE_ADDRESS, submit);
  expect(screen.getByTestId("order-review")).toHaveTextContent("Alpha");
  fireEvent.click(screen.getByTestId("cart-sign"));
  await waitFor(() => expect(screen.getByTestId("cart-pending")).toHaveTextContent(hash));
  expect(screen.getByTestId("order-review")).toHaveTextContent("Relic #1");
  expect(screen.getByTestId("fee-breakdown")).not.toHaveTextContent("Alpha");
  expect(screen.getByTestId("tx-breakdown-total")).toHaveTextContent("₳62");
  expect(build).not.toHaveBeenCalled();
  expect(sign).not.toHaveBeenCalled();
  expect(localStorage.getItem(CART_STORAGE_KEY)).toContain(alpha.id);
});

it.each(["registry", "missing"] as const)("hides the new review when a pending result has %s recovery", async (kind) => {
  const hash = "23".repeat(32);
  const submit = vi.fn(async (): Promise<SubmitIntentResult> => {
    if (kind === "registry") recovery.rememberPending({ kind, hash, wallet: "addr_buyer", request: { cbor: "00", witnesses: "00" } });
    return { status: "pending", hash, message: recovery.pendingMessage(hash) };
  });
  await addToCart([alpha], "addr_buyer", submit);
  fireEvent.click(screen.getByTestId("cart-sign"));
  await screen.findByTestId("cart-pending");
  expect(screen.queryByTestId("fee-breakdown")).not.toBeInTheDocument();
  expect(screen.getByTestId("cart-sign")).toHaveTextContent("Check transaction status");
  expect(localStorage.getItem(CART_STORAGE_KEY)).toContain(alpha.id);
});

it("keeps a newer saved hash and purchase together when a pending result arrives late", async () => {
  const hash = "24".repeat(32), older = "25".repeat(32);
  const original = buyIntent([relic], 0n);
  const submit = vi.fn(async (): Promise<SubmitIntentResult> => {
    recovery.rememberPending({ kind: "market", hash, wallet: "addr_buyer", request: { intent: original, cbor: "00", witnesses: "00" } });
    return { status: "pending", hash: older, message: recovery.pendingMessage(older) };
  });
  await addToCart([alpha], "addr_buyer", submit);
  fireEvent.click(screen.getByTestId("cart-sign"));
  await screen.findByTestId("cart-pending");
  expect(screen.getByTestId("cart-pending")).toHaveTextContent(hash);
  expect(screen.getByTestId("cart-pending")).not.toHaveTextContent(older);
  expect(screen.getByTestId("order-review")).toHaveTextContent("Relic #1");
  expect(screen.getByTestId("fee-breakdown")).not.toHaveTextContent("Alpha");
});

it("keeps an acknowledged real submission in the cart until its exact ledger confirmation", async () => {
  const { publicAPI } = await import("./public-api");
  const hash = "11".repeat(32);
  const status = vi.spyOn(publicAPI, "transactionStatus").mockResolvedValue({ txHash: hash, confirmed: false });
  vi.spyOn(publicAPI, "recoverTransaction").mockResolvedValue({ txHash: hash, expiredUnspent: false });
  const sign = vi.fn(async () => "aabb");
  const send = vi.fn(async () => ({ hash }));
  const submit = vi.fn((intent: TxIntent) => evaluateSubmit({
    intent, connected: true, address: SERVICE_ADDRESS, networkId: 1, walletApi: { signTx: sign },
    hooks: {
      buildUnsigned: async () => ({ cbor: "deadbeef", hash }),
      validateUnsigned: async () => ({ bodyHash: hash, expiresAtSlot: "999999", requiredKeys: ["aa".repeat(28)], confirmation: { serviceLovelace: "5000000", sellerLovelace: "83600000", royaltyLovelace: "4400000", nftDepositLovelace: "2000000", askLovelace: "0", bidLovelace: "0" } }),
      submitSigned: send,
    },
  }));
  await addToCart([alpha], SERVICE_ADDRESS, submit);
  fireEvent.click(screen.getByTestId("cart-sign"));
  await screen.findByTestId("cart-pending");
  expect(localStorage.getItem(CART_STORAGE_KEY)).toContain(alpha.id);
  expect(recovery.pendingTransaction(SERVICE_ADDRESS)?.request).toMatchObject({ cbor: "deadbeef", witnesses: "aabb", bodyHash: hash });
  act(() => {
    localStorage.setItem(CART_STORAGE_KEY, JSON.stringify([alpha, relic]));
    window.dispatchEvent(new StorageEvent("storage", { key: CART_STORAGE_KEY }));
  });
  status.mockResolvedValue({ txHash: hash, confirmed: true });
  fireEvent.click(screen.getByTestId("cart-sign"));
  await waitFor(() => expect(localStorage.getItem(CART_STORAGE_KEY)).not.toContain(alpha.id));
  expect(localStorage.getItem(CART_STORAGE_KEY)).toContain(relic.id);
  expect(sign).toHaveBeenCalledOnce();
  expect(send).toHaveBeenCalledOnce();
});

it("removes a confirmed signed purchase and closes the cart", async () => {
  const hash = "e".repeat(64);
  vi.spyOn(recovery, "pendingConfirmed").mockImplementation(async (entry) => {
    recovery.forgetPending(entry.wallet, entry.hash);
    return true;
  });
  const submit = vi.fn(async (intent: TxIntent): Promise<SubmitIntentResult> => {
    recovery.rememberPending({ kind: "market", hash, wallet: "addr_buyer", request: { intent, cbor: "00" } });
    return { status: "pending", hash, message: recovery.pendingMessage(hash) };
  });
  await addToCart([alpha], "addr_buyer", submit);
  fireEvent.click(screen.getByTestId("cart-sign"));
  await waitFor(() => expect(screen.getByTestId("cart-sign")).toHaveTextContent("Check transaction status"));
  fireEvent.click(screen.getByTestId("cart-sign"));
  await waitFor(() => expect(screen.queryByTestId("cart-drawer")).not.toBeInTheDocument());
  expect(localStorage.getItem(CART_STORAGE_KEY)).toBe("[]");
  expect(submit).toHaveBeenCalledOnce();
});

it("restores recovery after remount and retains unrelated additions after confirmation", async () => {
  const hash = "f".repeat(64);
  const submit = vi.fn(async (intent: TxIntent): Promise<SubmitIntentResult> => {
    recovery.rememberPending({ kind: "market", hash, wallet: "addr_buyer", request: { intent, cbor: "00" } });
    return { status: "pending", hash, message: recovery.pendingMessage(hash) };
  });
  await addToCart([alpha], "addr_buyer", submit);
  fireEvent.click(screen.getByTestId("cart-sign"));
  await screen.findByTestId("cart-pending");
  cleanup();
  vi.spyOn(recovery, "pendingConfirmed").mockImplementation(async (entry) => {
    recovery.forgetPending(entry.wallet, entry.hash); return true;
  });
  render(wrap(<AddToCart listing={relic} />, "addr_buyer", submit));
  fireEvent.click(screen.getByTestId("add-to-cart"));
  fireEvent.click(screen.getByRole("button", { name: /^cart/i }));
  await waitFor(() => expect(screen.getByTestId("cart-sign")).toHaveTextContent("Check transaction status"));
  fireEvent.click(screen.getByTestId("cart-sign"));
  await waitFor(() => expect(localStorage.getItem(CART_STORAGE_KEY)).not.toContain(alpha.id));
  expect(localStorage.getItem(CART_STORAGE_KEY)).toContain(relic.id);
  expect(screen.getByTestId("cart-drawer")).toBeInTheDocument();
  expect(submit).toHaveBeenCalledOnce();
});

it("keeps ambiguous retry failures recoverable and releases only on proven expiry", async () => {
  const hash = "a".repeat(64);
  const confirmed = vi.spyOn(recovery, "pendingConfirmed").mockResolvedValue(false);
  vi.spyOn(recovery, "retryPending").mockRejectedValue(new Error("Inputs already spent; ledger status is still unknown."));
  const submit = vi.fn(async (intent: TxIntent): Promise<SubmitIntentResult> => {
    recovery.rememberPending({ kind: "market", hash, wallet: "addr_buyer", request: { intent, cbor: "00" } });
    return { status: "pending", hash, message: recovery.pendingMessage(hash) };
  });
  await addToCart([alpha], "addr_buyer", submit);
  fireEvent.click(screen.getByTestId("cart-sign"));
  await screen.findByTestId("cart-pending");
  fireEvent.click(screen.getByRole("button", { name: "Retry previous signed transaction" }));
  await waitFor(() => expect(screen.getByRole("alert")).toHaveTextContent("Inputs already spent"));
  expect(recovery.pendingTransaction("addr_buyer")?.hash).toBe(hash);
  expect(screen.getByTestId("cart-sign")).toHaveTextContent("Check transaction status");
  confirmed.mockImplementationOnce(async (entry) => {
    recovery.forgetPending(entry.wallet, entry.hash);
    throw new recovery.ExpiredSubmissionError();
  });
  fireEvent.click(screen.getByTestId("cart-sign"));
  await waitFor(() => expect(screen.getByRole("alert")).toHaveTextContent("expired with all inputs still unspent"));
  expect(screen.queryByTestId("cart-pending")).not.toBeInTheDocument();
  expect(localStorage.getItem(CART_STORAGE_KEY)).toContain(alpha.id);
  expect(submit).toHaveBeenCalledOnce();
  expect(screen.getByTestId("cart-sign")).toHaveTextContent("Sign bulk buy");
});


it("ignores a previous wallet's late confirmation after a switch", async () => {
  const hash = "b".repeat(64);
  let resolveStatus!: (confirmed: boolean) => void;
  const status = new Promise<boolean>((resolve) => { resolveStatus = resolve; });
  vi.spyOn(recovery, "pendingConfirmed").mockImplementation(() => status);
  const hide = vi.spyOn(spentListings, "hideIntentListings");
  const submit = vi.fn(async (intent: TxIntent): Promise<SubmitIntentResult> => {
    recovery.rememberPending({ kind: "market", hash, wallet: "addr_buyer", request: { intent, cbor: "00" } });
    return { status: "pending", hash, message: recovery.pendingMessage(hash) };
  });
  const view = await addToCart([alpha], "addr_buyer", submit);
  fireEvent.click(screen.getByTestId("cart-sign"));
  await screen.findByTestId("cart-pending");
  fireEvent.click(screen.getByTestId("cart-sign"));
  view.rerender(wrap(<AddToCart listing={alpha} />, "addr_other", submit));
  await waitFor(() => expect(screen.queryByTestId("cart-pending")).not.toBeInTheDocument());
  resolveStatus(true);
  await waitFor(() => expect(screen.getByTestId("cart-sign")).not.toBeDisabled());
  expect(localStorage.getItem(CART_STORAGE_KEY)).toContain(alpha.id);
  expect(hide).not.toHaveBeenCalled();
  expect(screen.getByTestId("cart-drawer")).toBeInTheDocument();
  expect(submit).toHaveBeenCalledOnce();
});

it("ignores a delayed checkout result after the same address changes network", async () => {
  let resolveSubmit!: (result: SubmitIntentResult) => void;
  const result = new Promise<SubmitIntentResult>(resolve => { resolveSubmit = resolve; });
  const submit = vi.fn(() => result);
  const hide = vi.spyOn(spentListings, "hideIntentListings");
  const view = await addToCart([alpha], "addr_buyer", submit);
  fireEvent.click(screen.getByTestId("cart-sign"));
  await waitFor(() => expect(submit).toHaveBeenCalledOnce());
  view.rerender(
    <ToastProvider>
      <MockWalletSession address="addr_buyer" chain="cardano" networkId={0} submitIntent={submit}>
        <CartProvider collections={collections}><CartLink /><AddToCart listing={alpha} /></CartProvider>
      </MockWalletSession>
    </ToastProvider>,
  );
  await act(async () => { resolveSubmit({ status: "ok", message: "Bought Alpha" }); });
  expect(localStorage.getItem(CART_STORAGE_KEY)).toContain(alpha.id);
  expect(hide).not.toHaveBeenCalled();
  expect(screen.getByTestId("cart-drawer")).toBeInTheDocument();
  expect(submit).toHaveBeenCalledOnce();
});

it("ignores a stale signature retry even when the same wallet reconnects", async () => {
  const hash = "c".repeat(64);
  let resolveRetry!: (message: string) => void;
  const retry = new Promise<string>((resolve) => { resolveRetry = resolve; });
  vi.spyOn(recovery, "retryPending").mockImplementation(() => retry);
  const submit = vi.fn(async (intent: TxIntent): Promise<SubmitIntentResult> => {
    recovery.rememberPending({ kind: "market", hash, wallet: "addr_buyer", request: { intent, cbor: "00" } });
    return { status: "pending", hash, message: recovery.pendingMessage(hash) };
  });
  const view = await addToCart([alpha], "addr_buyer", submit);
  fireEvent.click(screen.getByTestId("cart-sign"));
  await screen.findByTestId("cart-pending");
  fireEvent.click(screen.getByRole("button", { name: "Retry previous signed transaction" }));
  view.rerender(wrap(<AddToCart listing={alpha} />, "addr_other", submit));
  view.rerender(wrap(<AddToCart listing={alpha} />, "addr_buyer", submit));
  await screen.findByTestId("cart-pending");
  resolveRetry("Stale retry message must not be applied");
  await waitFor(() => expect(screen.getByTestId("cart-sign")).not.toBeDisabled());
  expect(screen.getByTestId("cart-pending")).not.toHaveTextContent("Stale retry message");
  expect(screen.getByTestId("cart-pending")).toHaveTextContent(hash);
  expect(localStorage.getItem(CART_STORAGE_KEY)).toContain(alpha.id);
  expect(submit).toHaveBeenCalledOnce();
});


it("retains listings added by another tab while a successful checkout is in flight", async () => {
  let resolveSubmit!: (result: SubmitIntentResult) => void;
  const result = new Promise<SubmitIntentResult>((resolve) => { resolveSubmit = resolve; });
  const submit = vi.fn(() => result);
  await addToCart([alpha], "addr_buyer", submit);
  fireEvent.click(screen.getByTestId("cart-sign"));
  await waitFor(() => expect(submit).toHaveBeenCalledOnce());
  const expanded = JSON.stringify([alpha, relic]);
  localStorage.setItem(CART_STORAGE_KEY, expanded);
  window.dispatchEvent(new StorageEvent("storage", { key: CART_STORAGE_KEY, newValue: expanded }));
  await waitFor(() => expect(screen.getByTestId("cart-drawer")).toHaveTextContent("Relic #1"));
  resolveSubmit({ status: "ok", message: "Bought Alpha" });
  await waitFor(() => expect(localStorage.getItem(CART_STORAGE_KEY)).not.toContain(alpha.id));
  expect(localStorage.getItem(CART_STORAGE_KEY)).toContain(relic.id);
  expect(screen.getByTestId("cart-drawer")).toBeInTheDocument();
  expect(submit).toHaveBeenCalledOnce();
});

describe("shared cart card collection identity", () => {
  it("uses collection titles resolved after the initial shell payload", async () => {
    const { publicAPI } = await import("@/lib/public-api");
    const lookup = vi.spyOn(publicAPI, "collectionBatch").mockResolvedValue({ collections: [{
      ...collections[0], chain: "cardano", title: "Fetched Orbit", description: "", logo: "", banner: "", socials: {},
    }] });
    render(<ToastProvider><CartProvider><CartLink /><AddToCart listing={{ ...alpha, id: "metadata-title-fetched" }} /></CartProvider></ToastProvider>);
    fireEvent.click(screen.getByTestId("add-to-cart"));
    fireEvent.click(screen.getByRole("button", { name: /^Cart/i }));
    const card = await screen.findByTestId("listing-card");
    const collectionLink = await within(card).findByRole("link", { name: "Fetched Orbit", exact: true });
    expect(collectionLink).toHaveAttribute("href", `/collections/cardano/${alpha.collectionPolicyId}`);
    expect(lookup).toHaveBeenCalled();
    expect(card).toHaveAttribute("data-asset-card", "true");
  });

  it("does not borrow a same-policy collection title from another chain", async () => {
    const context = [
      { ...collections[0], chain: "midnight" as const, title: "Other chain" },
      { ...collections[0], chain: "cardano" as const, title: "Cardano Orbit" },
    ];
    render(<ToastProvider><CartProvider collections={context}><CartLink /><AddToCart listing={{ ...alpha, id: "metadata-title-chain" }} /></CartProvider></ToastProvider>);
    fireEvent.click(screen.getByTestId("add-to-cart"));
    fireEvent.click(screen.getByRole("button", { name: /^Cart/i }));
    const card = await screen.findByTestId("listing-card");
    expect(within(card).getByRole("link", { name: "Cardano Orbit", exact: true })).toHaveAttribute("href", `/collections/cardano/${alpha.collectionPolicyId}`);
    expect(within(card).queryByRole("link", { name: "Other chain" })).not.toBeInTheDocument();
  });
});


describe("cart native/recovery admission", () => {
  it.each(["jpg-v3-ask","wayup-ask"])("keeps %s complete raw baskets in cart as one source order", async profile=>{
    const row:Listing={...alpha,id:"basket-"+profile,venue:profile==="jpg-v3-ask"?"jpg-v3":"wayup",marketProfile:profile,marketOrder:{version:1,orderId:profile+":"+alpha.utxo.txHash+"#"+alpha.utxo.index,network:"mainnet",profile,source:{ref:alpha.utxo,address:alpha.seller,datumHash:"11".repeat(32),value:{lovelace:"2000000",assets:[{unit:alpha.asset.unit,quantity:"17"}]}},makerAuthority:"22".repeat(28),refundAddress:alpha.seller,offered:[{unit:alpha.asset.unit,quantity:"17"}],obligations:[{payoutIndex:0,address:alpha.seller,exact:{lovelace:alpha.priceLovelace}}]}};
    expect(cartAcceptsListing(row)).toBe(true);
    render(wrap(<AddToCart listing={row}/>));
    fireEvent.click(screen.getByTestId("add-to-cart"));
    expect(JSON.parse(localStorage.getItem(CART_STORAGE_KEY)!)).toEqual([row]);
    expect(cartAcceptsListing({...row,marketProfile:"jpg-v2-swap"})).toBe(false);
    expect(cartAcceptsListing({...row,marketOrder:{...row.marketOrder!,obligations:[{...row.marketOrder!.obligations[0]!,wildcards:[{policyId:alpha.asset.policyId,quantity:"1"}]}]}})).toBe(false);
  });

  const denied: Listing[] = [
    { ...alpha, id: "recovery", recoveryOnly: true, priceLovelace: "0" },
    { ...alpha, id: "native", nativePrice: { policyId: "b".repeat(56), assetName: "", quantity: "500", anyToken: false }, priceLovelace: "0" },
    { ...alpha, id: "wildcard", nativePrice: { policyId: "b".repeat(56), assetName: "", quantity: "500", anyToken: true } },
    { ...alpha, id: "mixed", priceAssets: [{ unit: "b".repeat(56), quantity: "9007199254740993" }] },
    { ...alpha, id: "stub", priceLovelace: "0" },
  ];

  it.each(denied)("rejects $id through both the control and direct provider admission", row => {
    function DirectAdd() { const cart = useCart(); return <button onClick={() => cart.add(row)}>Direct add</button>; }
    expect(cartAcceptsListing(row)).toBe(false);
    render(wrap(<><AddToCart listing={row} /><DirectAdd /></>));
    expect(screen.getByTestId("add-to-cart")).toBeDisabled();
    fireEvent.click(screen.getByText("Direct add"));
    expect(screen.getByRole("button", { name: "Cart" })).toBeInTheDocument();
    expect(screen.queryByTestId("toast")).not.toBeInTheDocument();
  });

  it("removes native/mixed/recovery/stub rows on persisted restore without stripping ordinary metadata", async () => {
    const ordinary: Listing = { ...alpha, marketOwnerKey: "ab".repeat(28), description: "Preserve metadata", traits: [{ trait: "Role", value: "Owner" }] };
    const raw = JSON.stringify([...denied, ordinary]);
    localStorage.setItem(CART_STORAGE_KEY, raw);
    window.dispatchEvent(new StorageEvent("storage", { key: CART_STORAGE_KEY, newValue: raw }));
    function Inspect() { return <output data-testid="cart-raw">{JSON.stringify(useCart().items)}</output>; }
    render(wrap(<Inspect />));
    expect(JSON.parse(screen.getByTestId("cart-raw").textContent!)).toEqual([ordinary]);
    fireEvent.click(screen.getByRole("button", { name: /^cart/i }));
    const drawer = await screen.findByTestId("cart-drawer");
    expect(within(drawer).getAllByTestId("cart-source")).toHaveLength(1);
    expect(within(drawer).getByRole("checkbox", { name: "Select Alpha" })).toBeChecked();
  });
});
