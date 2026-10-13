import { afterEach, describe, expect, it } from "vitest";
import { cleanup, render, screen } from "@testing-library/react";
import type { Listing, TxIntent } from "@aggro/types";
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
    expect(screen.getByLabelText("List price")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Buy" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Unlist" })).not.toBeInTheDocument();
  });
});
