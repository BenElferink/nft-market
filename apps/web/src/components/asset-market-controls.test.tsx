import { afterEach, describe, expect, it, vi } from "vitest";
import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import { VENUE_ADDRESSES, type Listing, type TxIntent } from "@aggro/types";
import { unlistIntent } from "@aggro/tx";
import { addressFromPaymentStake } from "@aggro/tx/scripts";
import { CartProvider } from "@/lib/cart";
import { AssetMarketControls } from "./asset-market-controls";
import { MockWalletSession } from "./wallet-session";
import { ToastProvider } from "./toast";
import { hideIntentListings } from "@/lib/spent-listings";

const staged = vi.hoisted(() => ({ active: false, mounts: 0 }));
vi.mock("@/components/staged-migration-control", async () => {
  const { useEffect } = await import("react");
  return {
    StagedMigrationControl({ listing, preferMigrate, onActiveChange }: { listing: Listing; preferMigrate?: boolean; onActiveChange?: (active: boolean) => void }) {
      const active = staged.active;
      useEffect(() => { staged.mounts += 1; }, []);
      useEffect(() => { onActiveChange?.(active); }, [active, onActiveChange]);
      return <div data-testid="staged-entry" data-unit={listing.asset.unit} data-preferred={preferMigrate}>Staged recovery</div>;
    },
  };
});

afterEach(() => { cleanup(); staged.active = false; staged.mounts = 0; });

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

  it("shows recovery controls for a verified legacy owner", () => {
    render(<ToastProvider><MockWalletSession address={owner} chain="cardano"><AssetMarketControls listing={recovery} listed unlist={unlistIntent([recovery])} /></MockWalletSession></ToastProvider>);
    expect(screen.getByRole("button", { name: "Unlist" })).toBeEnabled();
    expect(screen.queryByRole("button", { name: "Buy" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Migrate to Aggro" })).not.toBeInTheDocument();
    expect(screen.queryByTestId("asset-venue-unavailable")).not.toBeInTheDocument();
  });

  it("keeps staged recovery mounted after source confirmation and an unlisted refresh", () => {
    const source = { ...recovery, id: crypto.randomUUID() };
    const unlisted = { ...source, id: "held:" + source.asset.unit, priceLovelace: "0", seller: "" };
    const view = (row: Listing, listed: boolean) => <ToastProvider><MockWalletSession address={owner} chain="cardano" networkId={1}>
      <AssetMarketControls listing={row} listed={listed} unlist={listed ? unlistIntent([source]) : undefined} preferMigrate />
    </MockWalletSession></ToastProvider>;
    const { rerender } = render(view(source, true));
    expect(screen.getByTestId("staged-entry")).toHaveAttribute("data-preferred", "true");
    act(() => hideIntentListings(unlistIntent([source])));
    expect(screen.getByRole("status")).toHaveTextContent("Waiting for the market to update");
    expect(screen.getByTestId("staged-entry")).toHaveAttribute("data-unit", source.asset.unit);
    rerender(view(unlisted, false));
    expect(screen.getByTestId("asset-unlisted")).toBeInTheDocument();
    expect(screen.getByTestId("staged-entry")).toHaveAttribute("data-unit", source.asset.unit);
    expect(staged.mounts).toBe(1);
  });

  it("suppresses the ordinary list form while a recovered staged listing is unfinished", () => {
    staged.active = true;
    const row = { ...listing, id: crypto.randomUUID(), venue: "aggro" as const, seller: "", priceLovelace: "0" };
    const view = <ToastProvider><MockWalletSession address="addr_buyer" chain="cardano" networkId={1} heldUnits={[row.asset.unit]}>
      <AssetMarketControls listing={row} listed={false} />
    </MockWalletSession></ToastProvider>;
    const { rerender } = render(view);
    expect(screen.getByTestId("staged-entry")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "List", exact: true })).not.toBeInTheDocument();
    staged.active = false;
    rerender(<ToastProvider><MockWalletSession address="addr_buyer" chain="cardano" networkId={1} heldUnits={[row.asset.unit]}>
      <AssetMarketControls listing={row} listed={false} />
    </MockWalletSession></ToastProvider>);
    expect(screen.getByRole("button", { name: "List", exact: true })).toBeInTheDocument();
  });

  it("keeps buy and cart disabled when no purchase intent was supplied", () => {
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
