import { afterEach, describe, expect, it } from "vitest";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { ListingActions } from "./listing-actions";
import { MockWalletSession } from "@/components/wallet-session";
import { ToastProvider } from "@/components/toast";
import { CartProvider } from "@/lib/cart";
import type { ChainId, Listing, TxIntent } from "@aggro/types";

afterEach(cleanup);

const listing: Listing = {
  id: "t1",
  venue: "aggro",
  utxo: { txHash: "aa", index: 0 },
  asset: {
    policyId: "a".repeat(56),
    assetName: "01",
    unit: `${"a".repeat(56)}01`,
  },
  name: "Hero",
  image: "",
  priceLovelace: "42000000",
  seller: "addr_seller",
  collectionPolicyId: "a".repeat(56),
};

const intent: TxIntent = {
  kind: "buy",
  venue: "aggro",
  description: "Buy Hero",
  aggroService: true,
  payouts: [],
  notes: [],
};

const unlist: TxIntent = { ...intent, kind: "unlist", description: "Unlist Hero" };
const migrate: TxIntent = { ...intent, kind: "migrate", description: "Migrate Hero" };

function renderActions(
  address: string | null = null,
  chain: ChainId | null = null,
  networkId: 0 | 1 | null = null,
) {
  return render(
    <ToastProvider>
      <CartProvider>
        <MockWalletSession address={address} chain={chain} networkId={networkId}>
          <ListingActions listing={listing} buy={intent} unlist={unlist} migrate={migrate} />
        </MockWalletSession>
      </CartProvider>
    </ToastProvider>,
  );
}

describe("ListingActions", () => {
  it("lets a guest buy and hides unlist", () => {
    renderActions();
    expect(screen.getByRole("button", { name: "Buy" })).toHaveClass("btn-primary");
    expect(screen.getByRole("button", { name: /add to cart/i })).toHaveClass("btn-ghost");
    expect(screen.getByRole("button", { name: /add to cart/i })).not.toHaveClass("btn-ghost-invert");
    expect(screen.queryByRole("button", { name: "Unlist" })).not.toBeInTheDocument();
  });

  it("opens a fee review drawer from Buy", async () => {
    renderActions();
    fireEvent.click(screen.getByRole("button", { name: "Buy" }));
    await waitFor(() => expect(screen.getByTestId("tx-confirm-drawer")).toBeInTheDocument());
    expect(screen.getByTestId("fee-breakdown")).toBeInTheDocument();
    expect(screen.getByTestId("fee-breakdown")).toHaveTextContent("Transaction breakdown");
    expect(screen.getByTestId("tx-confirm")).toHaveTextContent("Confirm buy");
  });

  it("explains a mainnet wallet on the preview market instead of closing", async () => {
    renderActions(
      "addr1q9p9yq4lz834729chxsdwa7utfp5wr754zkn6hltxz42m594guty04nldwlxnhw8xcgd5pndaaqzzu5qzyvnc8tlgdsqtazkyh",
      "cardano",
      1,
    );
    fireEvent.click(screen.getByRole("button", { name: "Buy" }));
    await waitFor(() => expect(screen.getByTestId("tx-confirm")).toBeInTheDocument());
    fireEvent.click(screen.getByTestId("tx-confirm"));
    await waitFor(() => expect(screen.getByTestId("tx-confirm-error")).toBeInTheDocument());
    expect(screen.getByTestId("tx-confirm-error")).toHaveTextContent(/mainnet/i);
    expect(screen.getByTestId("toast")).toHaveTextContent(/preview/i);
    expect(screen.getByTestId("tx-confirm-drawer")).toBeInTheDocument();
  });

  it("lets the seller unlist and hides buy", () => {
    renderActions("addr_seller", "cardano");
    expect(screen.getByRole("button", { name: "Unlist" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Buy" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /cart/i })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Migrate to Aggro" })).not.toBeInTheDocument();
  });

  it("lets the seller migrate a third-party listing onto Aggro", () => {
    render(
      <ToastProvider>
        <CartProvider>
          <MockWalletSession address="addr_seller" chain="cardano">
            <ListingActions
              listing={{ ...listing, venue: "jpg-v3" }}
              buy={intent}
              unlist={unlist}
              migrate={migrate}
            />
          </MockWalletSession>
        </CartProvider>
      </ToastProvider>,
    );
    expect(screen.getByRole("button", { name: "Migrate to Aggro" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Unlist" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Buy" })).not.toBeInTheDocument();
  });

  it("is view-only on the wrong chain and offers a chain-specific connect", () => {
    renderActions("bc1qaggro000000000000000000000000000000", "midnight");
    expect(screen.getByRole("button", { name: /connect cardano wallet/i })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Buy" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Unlist" })).not.toBeInTheDocument();
  });

  it("shows a reserved-chain Soon control instead of Buy", () => {
    render(
      <ToastProvider>
        <CartProvider>
          <MockWalletSession>
            <ListingActions
              listing={{ ...listing, chain: "midnight" }}
              buy={intent}
              unlist={unlist}
              migrate={migrate}
            />
          </MockWalletSession>
        </CartProvider>
      </ToastProvider>,
    );
    expect(screen.getByRole("button", { name: /midnight soon/i })).toBeDisabled();
    expect(screen.getByTestId("listing-actions")).toHaveTextContent(/coming/i);
    expect(screen.queryByRole("button", { name: "Buy" })).not.toBeInTheDocument();
  });

  it("disables Buy on a burned asset", () => {
    render(
      <ToastProvider>
        <CartProvider>
          <ListingActions
            listing={{ ...listing, asset: { ...listing.asset, quantity: "0" } }}
            buy={intent}
            unlist={unlist}
          />
        </CartProvider>
      </ToastProvider>,
    );
    const buy = screen.getByRole("button", { name: "Buy" });
    expect(buy).toBeDisabled();
    expect(buy).toHaveAttribute("title", "This asset is burned");
    expect(screen.getByRole("button", { name: /add to cart/i })).toBeDisabled();
  });
});
