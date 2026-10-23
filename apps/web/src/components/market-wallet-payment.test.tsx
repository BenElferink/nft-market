import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { Listing, TxIntent } from "@aggro/types";
import { buyIntent } from "@aggro/tx";
import { actor, alternate, policy, valueListing, walletRow } from "../../../../packages/tx/test-fixtures/value-offer-ui";
import { MockWalletSession } from "./wallet-session";
import { ListingActions } from "./listing-actions";
import { ToastProvider } from "./toast";
import { CartProvider } from "@/lib/cart";
vi.mock("./tx-confirm-drawer", () => ({ TxConfirmDrawer: ({ open, intent }: {
        open: boolean;
        intent: TxIntent | null;
    }) => open ? <pre data-testid="raw-payment-review">{JSON.stringify(intent)}</pre> : null }));
afterEach(cleanup);
function view(listing: Listing, refresh: () => Promise<string[]>, address = actor) {
    return <ToastProvider><CartProvider><MockWalletSession address={address} addresses={[address]} heldUnits={[]} chain="cardano" networkId={1} refreshUtxos={refresh}><ListingActions listing={listing} buy={buyIntent([listing])}/></MockWalletSession></CartProvider></ToastProvider>;
}
describe("listing payments use fresh raw quantities", () => {
    it("allows fungible exact-plus-wildcard funding despite an empty NFT heldUnits set and resets after refresh", async () => {
        const refresh = vi.fn(async () => [walletRow(10n)]);
        render(view(valueListing(), refresh));
        expect(screen.getByRole("button", { name: "Buy", exact: true })).toBeDisabled();
        fireEvent.click(screen.getByRole("button", { name: "Refresh wallet quantities" }));
        const input = await screen.findByRole("textbox", { name: /Raw quantity of empty name/ });
        fireEvent.change(input, { target: { value: "3" } });
        expect(screen.getByRole("button", { name: "Buy", exact: true })).toBeEnabled();
        fireEvent.click(screen.getByRole("button", { name: "Buy", exact: true }));
        const reviewed = JSON.parse(screen.getByTestId("raw-payment-review").textContent!) as TxIntent;
        expect(reviewed.build?.action === "buy" && reviewed.build.selectedPayments?.[0]?.assets[0]?.quantity).toBe("3");
        fireEvent.click(screen.getByRole("button", { name: "Refresh wallet quantities" }));
        await waitFor(() => expect(refresh).toHaveBeenCalledTimes(2));
        await waitFor(() => expect(screen.getByRole("textbox", { name: /Raw quantity of empty name/ })).toHaveValue(""));
        expect(screen.getByRole("button", { name: "Buy", exact: true })).toBeDisabled();
    });
    it("rejects insufficient combined exact and wildcard quantities", async () => {
        render(view(valueListing(), async () => [walletRow(9n)]));
        fireEvent.click(screen.getByRole("button", { name: "Refresh wallet quantities" }));
        fireEvent.change(await screen.findByRole("textbox", { name: /Raw quantity of empty name/ }), { target: { value: "3" } });
        expect(screen.getByRole("button", { name: "Buy", exact: true })).toBeDisabled();
    });
    it("invalidates quantities and choices through wallet away-and-back and source changes", async () => {
        const listing = valueListing(), refresh = vi.fn(async () => [walletRow(10n)]), result = render(view(listing, refresh));
        fireEvent.click(screen.getByRole("button", { name: "Refresh wallet quantities" }));
        fireEvent.change(await screen.findByRole("textbox", { name: /Raw quantity of empty name/ }), { target: { value: "3" } });
        expect(screen.getByRole("button", { name: "Buy", exact: true })).toBeEnabled();
        result.rerender(view(listing, refresh, alternate)); expect(screen.getByRole("button", { name: "Buy", exact: true })).toBeDisabled();
        result.rerender(view(listing, refresh)); expect(screen.getByRole("button", { name: "Buy", exact: true })).toBeDisabled();
        result.rerender(view({ ...listing, marketOrder: { ...listing.marketOrder!, source: { ...listing.marketOrder!.source, datumHash: "11".repeat(32) } } }, refresh));
        expect(screen.getByRole("button", { name: "Buy", exact: true })).toBeDisabled(); expect(screen.queryByRole("textbox", { name: /Raw quantity of empty name/ })).not.toBeInTheDocument();
    });
    it("checks the older native wildcard's actual raw quantity as well", async () => {
        const base = valueListing(), listing: Listing = { ...base, marketOrder: undefined, priceAssets: undefined, priceLovelace: "0", nativePrice: { policyId: policy, assetName: "", quantity: "10", anyToken: true } };
        const refresh = vi.fn(async () => [walletRow(10n)]);
        render(view(listing, refresh));
        expect(screen.getByRole("button", { name: "Buy", exact: true })).toBeDisabled();
        fireEvent.click(screen.getByRole("button", { name: "Refresh wallet quantities" }));
        await waitFor(() => expect(screen.getByRole("combobox", { name: "Payment token" })).not.toBeDisabled());
        fireEvent.change(screen.getByRole("combobox", { name: "Payment token" }), { target: { value: policy } });
        expect(screen.getByRole("button", { name: "Buy", exact: true })).toBeEnabled();
    });
});
