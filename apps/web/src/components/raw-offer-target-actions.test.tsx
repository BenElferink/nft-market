import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { Listing, TxIntent } from "@aggro/types";
import { AssetOffers } from "./asset-offers";
import { MockWalletSession } from "./wallet-session";
import { marketAssetRouteAvailable } from "@/lib/market-asset-route";
import { actor, maker, offer, unit, walletRow } from "../../../../packages/tx/test-fixtures/value-offer-ui";

vi.mock("./trading-status", () => ({ useTradingUnavailable: () => null }));
vi.mock("./tx-confirm-drawer", () => ({ TxConfirmDrawer: ({ open, intent }: { open: boolean; intent: TxIntent | null }) => open ? <pre data-testid="raw-target-review">{JSON.stringify(intent)}</pre> : null }));
afterEach(cleanup);

const stub: Listing = { id: "asset:" + unit, venue: "aggro", chain: "cardano", utxo: { txHash: "00".repeat(32), index: 0 }, seller: "", priceLovelace: "0", name: "Native offer target", image: "", asset: { unit, policyId: unit, assetName: "" }, collectionPolicyId: unit };
function view(address: string | null, refresh: () => Promise<string[]>, networkId: 0 | 1 = 1) {
  return <MockWalletSession address={address} addresses={address ? [address] : []} chain={address ? "cardano" : null} networkId={networkId} refreshUtxos={refresh}><AssetOffers listing={stub} offers={[offer()]} existingOnly /></MockWalletSession>;
}

describe("unknown-supply raw target reaches existing offer actions", () => {
  it("reviews the original exact and wildcard terms using wallet quantities without creating a source ask", async () => {
    const source = offer(), refresh = vi.fn(async () => [walletRow(10n)]);
    expect(marketAssetRouteAvailable(stub, [source])).toBe(true);
    render(view(actor, refresh));
    expect(screen.queryByTestId("offer-form")).not.toBeInTheDocument();
    expect(screen.queryByText(/burned/i)).not.toBeInTheDocument();
    expect(screen.getByRole("list", { name: "Complete ordered offer obligations" })).toHaveTextContent("7 raw units");
    fireEvent.click(screen.getByRole("button", { name: "Refresh wallet quantities" }));
    fireEvent.change(await screen.findByRole("textbox", { name: /Raw quantity of empty name/ }), { target: { value: "3" } });
    await waitFor(() => expect(screen.getByRole("button", { name: "Review complete offer" })).toBeEnabled());
    fireEvent.click(screen.getByRole("button", { name: "Review complete offer" }));
    const intent = JSON.parse(screen.getByTestId("raw-target-review").textContent ?? "") as TxIntent;
    expect(intent.aggroService).toBe(false);
    expect(intent.build).toMatchObject({ action: "accept-offer", offer: { marketOrder: source.marketOrder }, selectedPayments: [{ payoutIndex: 0, assets: [{ unit, quantity: "3" }] }] });
    expect(intent.build && "listing" in intent.build ? intent.build.listing : undefined).toBeUndefined();
    expect(intent.payouts.find(p => p.assets)?.assets).toEqual([{ unit, quantity: "10" }]);
  });

  it("retains original-maker cancellation while global supply stays absent", async () => {
    render(view(maker, async () => [walletRow(1n, maker)]));
    fireEvent.click(screen.getByRole("button", { name: "Refresh wallet quantities" }));
    await waitFor(() => expect(screen.getByRole("button", { name: "Cancel complete offer" })).toBeEnabled());
    fireEvent.click(screen.getByRole("button", { name: "Cancel complete offer" }));
    const intent = JSON.parse(screen.getByTestId("raw-target-review").textContent ?? "") as TxIntent;
    expect(intent.kind).toBe("cancel-offer");
    expect(intent.aggroService).toBe(false);
    expect(intent.payouts[0]?.lovelace).toBe("100000000");
    expect(stub.asset.quantity).toBeUndefined();
  });

  it.each([null, actor])("keeps guest and wrong-network review disabled for %s", address => {
    render(view(address, async () => [walletRow(10n)], 0));
    expect(screen.getByRole("button", { name: "Review complete offer" })).toBeDisabled();
    expect(screen.queryByTestId("offer-form")).not.toBeInTheDocument();
    expect(screen.queryByText(/burned/i)).not.toBeInTheDocument();
  });
});
