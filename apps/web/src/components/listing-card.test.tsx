import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen, within } from "@testing-library/react";
import { ListingCard, ListingCardActions } from "./listing-card";
import { CartProvider } from "@/lib/cart";
import { MockWalletSession } from "@/components/wallet-session";
import { ToastProvider } from "@/components/toast";
import jpgBatch from "../../e2e/fixtures/jpg-batch-orders.json";
import tokenRiot from "../../e2e/fixtures/complete-value-orders.json";
import { assetPath, VENUE_ADDRESSES, type Listing } from "@aggro/types";
import { addressFromPaymentStake } from "@aggro/tx/scripts";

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

describe("ListingCard action row height", () => {
  // jsdom has no layout, so the guarantee is asserted on the classes that fix the row's height: one
  // non-wrapping row with a reserved minimum, whatever the wallet session or listing state renders in it.
  const states: [string, Listing, string | null][] = [
    ["listed, no wallet", listing, null],
    ["listed, other wallet", listing, "addr_test_other"],
  ];
  it.each(states)("reserves one fixed row (%s)", (_name, item, address) => {
    const actions = <ListingCardActions listing={item} />;
    render(<ToastProvider><CartProvider>{address
      ? <MockWalletSession address={address} chain="cardano" networkId={1}>{actions}</MockWalletSession>
      : actions}</CartProvider></ToastProvider>);
    const row = screen.getByTestId("listing-card-actions");
    expect(row).toHaveClass("min-h-[var(--card-actions-height)]", "flex-nowrap");
    expect(row).not.toHaveClass("flex-wrap");
    for (const control of within(row).queryAllByRole("button")) expect(control).not.toHaveClass("py-2", "py-2.5");
  });
});

describe("ListingCard in a grid", () => {
  const card = (item: Listing, props: Partial<Parameters<typeof ListingCard>[0]> = {}) =>
    render(<ToastProvider><CartProvider><ListingCard listing={item} showMigrate {...props} /></CartProvider></ToastProvider>);
  const policy = "b".repeat(56);
  const order = { offered: [{ unit: listing.asset.unit, quantity: "1" }], obligations: [] } as unknown as NonNullable<Listing["marketOrder"]>;
  const cnft: Listing = { ...listing, venue: "cnftio", priceLovelace: "99000000", marketOrder: order };

  it("quotes a CNFT.io order in one line, without the order breakdown", () => {
    card(cnft);
    expect(screen.getByText("Current ask")).toBeInTheDocument();
    expect(screen.getByTestId("listing-card-amount")).toHaveTextContent("₳99");
    expect(screen.queryByText(/Complete order|raw units|Order total|ADA consideration|Asset name/)).not.toBeInTheDocument();
    expect(screen.getByTestId("listing-card-actions")).toBeInTheDocument();
  });

  it("says how many asset types a bundle order carries", () => {
    card({ ...cnft, marketOrder: { ...order, offered: [...order.offered, { unit: `${policy}02`, quantity: "1" }] } });
    expect(screen.getByText("Current ask · 2 asset types")).toBeInTheDocument();
  });

  it.each([
    ["a native price", { priceLovelace: "0", nativePrice: { policyId: policy, assetName: "4142", quantity: "500", anyToken: false } }, "500 raw units of AB"],
    ["ADA plus native assets", { priceLovelace: "3000000", priceAssets: [{ unit: `${policy}01`, quantity: "5" }, { unit: `${policy}02`, quantity: "6" }] }, "₳3 + 2 native assets"],
  ])("summarizes %s in one truncated line", (_name, price, text) => {
    card({ ...listing, venue: "jpg-v2", ...price });
    const amount = screen.getByTestId("listing-card-amount");
    expect(amount.textContent).toBe(text);
    expect(amount).toHaveClass("truncate");
    expect(amount).toHaveAttribute("title", text);
  });

  it("keeps the complete terms on a review surface", () => {
    card(cnft, { fullTerms: true });
    expect(screen.getByText(/Complete order/)).toBeInTheDocument();
  });

  it("puts the venue beside the names and the actions beside the price", () => {
    card(cnft);
    expect(screen.getByTestId("venue-badge").parentElement!.previousElementSibling).toContainElement(screen.getByRole("link", { name: "Hero" }));
    expect(screen.getByTestId("listing-card-actions").previousElementSibling).toContainElement(screen.getByTestId("listing-card-amount"));
    expect(screen.getByText("Current ask")).toContainElement(screen.getByTestId("listed-ago"));
  });

  it("reserves no action row on an unlisted card", () => {
    card({ ...listing, seller: "", priceLovelace: "0" });
    expect(screen.queryByText("No current ask")).not.toBeInTheDocument();
    expect(screen.queryByTestId("listing-card-amount")).not.toBeInTheDocument();
    // The chain sits beside the asset and collection names, not in a row of its own.
    expect(screen.getByTestId("chain-badge").parentElement!.previousElementSibling).toContainElement(screen.getByRole("link", { name: "Hero" }));
    expect(screen.queryByTestId("listing-card-actions")).not.toBeInTheDocument();
    expect(screen.getByTestId("listing-card").querySelector(".empty\\:hidden")).toBeEmptyDOMElement();
  });
});

describe("Complex-contract orders on a card, connected wallet", () => {
  const buyer = addressFromPaymentStake("77".repeat(28), "88".repeat(28), "mainnet");
  const maker = addressFromPaymentStake("11".repeat(28), "22".repeat(28), "mainnet");
  const unit = "aa".repeat(28) + "4142", address = "addr1w89s3lfv7gkugker5llecq6x3k2vjvfnvp4692laeqe6w6s93vj3j";
  const ref = { txHash: "32".repeat(32), index: 0 };
  const cnft: Listing = { ...listing, venue: "cnftio", utxo: ref, seller: maker, priceLovelace: "3000000", marketProfile: "cnft-v3-direct", marketAddress: address,
    asset: { unit, policyId: unit.slice(0, 56), assetName: "4142", quantity: "1" },
    marketOrder: { version: 1, orderId: `cnft-v3-direct:${ref.txHash}#0`, network: "mainnet", profile: "cnft-v3-direct", source: { ref, address, datumHash: "66".repeat(32), value: { lovelace: "3000000", assets: [{ unit, quantity: "1" }] } }, makerAuthority: "11".repeat(28), refundAddress: maker, offered: [{ unit, quantity: "1" }], obligations: [{ payoutIndex: 0, address: maker, exact: { lovelace: "3000000" } }] } };

  it.each<[string, Listing, boolean]>([
    ["CNFT.io", cnft, false],
    ["JPG Store value swap", jpgBatch.listings[0] as Listing, true],
    ["Token Riot", tokenRiot.listing as unknown as Listing, false],
  ])("%s: Buy hands the whole order to the review and the cart follows the contract", (_name, item, carts) => {
    const onBuy = vi.fn();
    render(<ToastProvider><MockWalletSession address={buyer} chain="cardano" networkId={1}><CartProvider>
      <ListingCard listing={{ ...item, id: crypto.randomUUID() }} onBuy={onBuy} showMigrate />
    </CartProvider></MockWalletSession></ToastProvider>);
    const buy = screen.getByRole("button", { name: "Buy" });
    expect(buy).toBeEnabled();
    fireEvent.click(buy);
    expect(onBuy).toHaveBeenCalledWith(expect.objectContaining({ marketProfile: item.marketProfile, marketOrder: item.marketOrder }));
    const cart = screen.getByTestId("add-to-cart");
    expect((cart as HTMLButtonElement).disabled).toBe(!carts);
    if (carts) {
      fireEvent.click(cart);
      expect(screen.getByRole("button", { name: /remove from cart|in cart/i })).toBeInTheDocument();
    }
  });
});

describe("ListingCard", () => {
  it.each([false, true])("links owned staged recovery to the asset flow with truthful terms (compact=%s)", (compact) => {
    const owner = addressFromPaymentStake("33".repeat(28), null, "mainnet");
    const external: Listing = { ...listing, venue: "jpg-v2", marketProfile: "jpg-legacy-buysell", marketAddress: VENUE_ADDRESSES["jpg-v2-buysell"], seller: owner };
    render(<ToastProvider><MockWalletSession address={owner} chain="cardano" networkId={1}>
      <ListingCardActions listing={external} showMigrate compact={compact} />
    </MockWalletSession></ToastProvider>);
    const migrate = screen.getByRole("link", { name: "Migrate", exact: true });
    expect(migrate).toHaveAttribute("href", assetPath(external.asset.unit, external.chain, { migrate: true }));
    expect(migrate).toHaveAttribute("title", "Recover from JPG Store, then review a separate Aggro listing");
    expect(screen.getByRole("link", { name: "Unlist", exact: true })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Buy", exact: true })).not.toBeInTheDocument();
  });

  it("leaves atomic migration links available with their original description", () => {
    const owner = addressFromPaymentStake("33".repeat(28), null, "mainnet");
    const external: Listing = { ...listing, marketProfile: "jpg-v3-ask", marketAddress: VENUE_ADDRESSES["jpg-v3"], seller: owner };
    render(<ToastProvider><MockWalletSession address={owner} chain="cardano"><ListingCardActions listing={external} showMigrate /></MockWalletSession></ToastProvider>);
    expect(screen.getByRole("link", { name: "Migrate", exact: true })).toHaveAttribute("title", "Migrate from JPG Store onto Aggro");
  });

  it("preserves exact large ask amounts and collection navigation", () => {
    render(<ToastProvider><CartProvider><ListingCard listing={{ ...listing, priceLovelace: "9007199254740993" }} collectionTitle="Hero collection" /></CartProvider></ToastProvider>);
    expect(screen.getByTestId("listing-card-amount")).toHaveTextContent("₳9007199254.740993");
    expect(screen.getByRole("link", { name: "Hero collection" })).toHaveAttribute("href", `/collections/cardano/${listing.collectionPolicyId}`);
    expect(screen.getByTestId("listed-ago")).toHaveAttribute("dateTime", listing.listedAt);
  });

  it("can omit chain metadata on an unlisted card", () => {
    render(<ToastProvider><CartProvider><ListingCard listing={{ ...listing, seller: "", priceLovelace: "0" }} showChain={false} /></CartProvider></ToastProvider>);
    expect(screen.getByTestId("unlisted-badge")).toHaveTextContent("Unlisted");
    expect(screen.queryByTestId("chain-badge")).not.toBeInTheDocument();
    expect(screen.queryByTestId("venue-badge")).not.toBeInTheDocument();
  });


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
    const card = screen.getByTestId("listing-card");
    expect(card).toHaveAttribute("data-asset-card", "true");
    expect(card.tagName).toBe("ARTICLE");
    expect(within(card).getByTestId("listed-badge")).toHaveTextContent("Listed");
    const badgeRow = within(card).getByTestId("asset-card-badges");
    expect(badgeRow).toHaveClass("badge-row");
    expect(within(badgeRow).getByTestId("listed-badge")).toHaveTextContent("Listed");
    expect(within(card).getByText("Current ask")).toBeInTheDocument();
    expect(within(card).getByRole("link", { name: "Hero", exact: true })).toHaveAttribute("href", assetPath(listing.asset.unit));
    expect(card.querySelector(`a[href='/collections/cardano/${listing.collectionPolicyId}']`)).not.toBeNull();
    expect(card.querySelector("a a, a button, a input")).toBeNull();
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
    expect(screen.getByText("₳42").closest(".tabular")).not.toBeNull();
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
    expect(screen.getByText("₳0.000001").closest(".tabular")).not.toBeNull();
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
    expect(screen.getByTestId("chain-badge")).toHaveAttribute("data-chain", "cardano");
    expect(screen.queryByRole("textbox")).not.toBeInTheDocument();
    expect(screen.getByTestId("listing-card")).toHaveAttribute("data-asset-card", "true");
    expect(screen.getByRole("link", { name: "Hero" })).toHaveAttribute(
      "href",
      `/asset/cardano/${listing.asset.unit}`,
    );
  });

  it("shows Soon on a reserved chain and View on a wrong-chain session", () => {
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
