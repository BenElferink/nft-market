import { afterEach, describe, expect, it } from "vitest";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { VENUE_ADDRESSES, type Listing, type TxIntent } from "@aggro/types";
import { unlistIntent } from "@aggro/tx";
import { addressFromPaymentStake } from "@aggro/tx/scripts";
import { CartProvider } from "@/lib/cart";
import { AssetMarketControls } from "./asset-market-controls";
import { MockWalletSession } from "./wallet-session";
import { ToastProvider } from "./toast";

afterEach(cleanup);

const listing: Listing = {
  id: "t1",
  venue: "jpg-v3",
  chain: "cardano",
  utxo: { txHash: "aa", index: 0 },
  asset: { quantity: "1",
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

const intent = { kind: "buy", venue: "jpg-v3", description: "Buy", payouts: [], notes: [] } as TxIntent;

describe("AssetMarketControls", () => {
  const owner = addressFromPaymentStake("33".repeat(28), null, "mainnet");
  const recovery: Listing = { ...listing, id: "legacy-recovery", venue: "jpg-v2", marketProfile: "jpg-legacy-buysell", marketAddress: VENUE_ADDRESSES["jpg-v2-buysell"], seller: owner };

  it("shows verified owner recovery when buying this contract is disabled", () => {
    render(<ToastProvider><MockWalletSession address={owner} chain="cardano"><AssetMarketControls listing={recovery} listed unlist={unlistIntent([recovery])} /></MockWalletSession></ToastProvider>);
    expect(screen.getByRole("button", { name: "Unlist" })).toBeEnabled();
    expect(screen.queryByRole("button", { name: "Buy" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Migrate to Aggro" })).not.toBeInTheDocument();
    expect(screen.queryByTestId("asset-venue-unavailable")).not.toBeInTheDocument();
  });

  it("keeps unavailable buy and cart actions disabled for a recovery-only guest", () => {
    render(<ToastProvider><CartProvider><AssetMarketControls listing={recovery} listed unlist={unlistIntent([recovery])} /></CartProvider></ToastProvider>);
    expect(screen.getByRole("button", { name: "Buy" })).toBeDisabled();
    expect(screen.getByTestId("add-to-cart")).toBeDisabled();
    expect(screen.queryByRole("button", { name: "Unlist" })).not.toBeInTheDocument();
  });

  it("describes unsupported venue trading without mislabeling a listed asset", () => {
    render(<AssetMarketControls listing={listing} listed />);
    expect(screen.getByTestId("asset-venue-unavailable")).toHaveTextContent("Listed on JPG Store.");
    expect(screen.queryByTestId("asset-unlisted")).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Buy" })).not.toBeInTheDocument();
  });
  it("keeps an unlisted asset quiet for a guest", () => {
    render(
      <ToastProvider>
        <AssetMarketControls listing={{ ...listing, seller: "", priceLovelace: "0" }} listed={false} />
      </ToastProvider>,
    );
    expect(screen.getByTestId("asset-unlisted")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "List" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Buy" })).not.toBeInTheDocument();
  });

  it("lists when the connected wallet holds the nft", () => {
    render(
      <ToastProvider>
        <MockWalletSession address="addr_buyer" chain="cardano" heldUnits={[listing.asset.unit]}>
          <AssetMarketControls listing={listing} listed buy={intent} unlist={intent} />
        </MockWalletSession>
      </ToastProvider>,
    );
    expect(screen.getByRole("button", { name: "List" })).toBeDisabled();
    const price = screen.getByLabelText("List price");
    expect(price).toBeInTheDocument();
    expect(screen.getByText("Choose a list price to review pricing and fees.")).toHaveClass("text-muted");
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    expect(price).not.toHaveAttribute("aria-invalid");
    fireEvent.blur(price);
    expect(screen.getByRole("alert")).toHaveTextContent("Enter an amount.");
    expect(price).toHaveAttribute("aria-invalid", "true");
    expect(price).toHaveAttribute("aria-describedby", screen.getByRole("alert").id);
    fireEvent.change(price, { target: { value: "12" } });
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "List" })).toBeEnabled();
    fireEvent.change(price, { target: { value: "abc" } });
    expect(screen.getByRole("alert")).toHaveTextContent(/up to 6 decimals/i);
    expect(screen.getByRole("button", { name: "List" })).toBeDisabled();
    fireEvent.change(price, { target: { value: "" } });
    expect(screen.getByRole("alert")).toHaveTextContent("Enter an amount.");
    expect(screen.queryByRole("button", { name: "Buy" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Unlist" })).not.toBeInTheDocument();
  });
});
