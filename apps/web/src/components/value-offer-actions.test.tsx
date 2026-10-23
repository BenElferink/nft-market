import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { Offer, TxIntent } from "@aggro/types";
import { MockWalletSession } from "./wallet-session";
import { ValueOfferActions } from "./value-offer-actions";
import { actor, alternate, maker, unit, offer, walletRow } from "../../../../packages/tx/test-fixtures/value-offer-ui";
vi.mock("./trading-status", () => ({ useTradingUnavailable: () => null }));
vi.mock("./tx-confirm-drawer", () => ({ TxConfirmDrawer: ({ open, intent }: {
        open: boolean;
        intent: TxIntent | null;
    }) => open ? <pre data-testid="complete-offer-review">{JSON.stringify(intent)}</pre> : null }));
function view(o: Offer, refresh: () => Promise<string[]>, address: string | null = actor, networkId: 0 | 1 = 1) { return <MockWalletSession address={address} addresses={address ? [address] : []} heldUnits={[unit]} chain={address ? "cardano" : null} networkId={networkId} refreshUtxos={refresh}><ValueOfferActions offer={o}/></MockWalletSession>; }
afterEach(cleanup);
describe("complete Value offer controls", () => {
    it("shows full raw targets, requires fresh balances and combines exact plus wildcard quantities", async () => {
        const refresh = vi.fn(async () => [walletRow(9n)]), o = offer();
        render(view(o, refresh));
        expect(screen.getByRole("list", { name: "Complete ordered offer obligations" })).toHaveTextContent("7 raw units");
        expect(screen.getByRole("button", { name: "Review complete offer" })).toBeDisabled();
        fireEvent.click(screen.getByRole("button", { name: "Refresh wallet quantities" }));
        await waitFor(() => expect(refresh).toHaveBeenCalledTimes(1));
        const input = await screen.findByRole("textbox", { name: /Raw quantity of empty name/ });
        fireEvent.change(input, { target: { value: "3" } });
        expect(screen.getByRole("button", { name: "Review complete offer" })).toBeDisabled();
        expect(screen.getByText(/does not hold every requested raw quantity/)).toBeVisible();
    });
    it("opens service-free complete review and clears the selection when original source changes", async () => {
        const o = offer(), refresh = vi.fn(async () => [walletRow(10n)]), result = render(view(o, refresh));
        fireEvent.click(screen.getByRole("button", { name: "Refresh wallet quantities" }));
        const input = await screen.findByRole("textbox", { name: /Raw quantity of empty name/ });
        fireEvent.change(input, { target: { value: "3" } });
        expect(screen.getByRole("button", { name: "Review complete offer" })).toBeEnabled();
        fireEvent.click(screen.getByRole("button", { name: "Review complete offer" }));
        const intent = JSON.parse(screen.getByTestId("complete-offer-review").textContent!) as TxIntent;
        expect(intent.aggroService).toBe(false);
        expect(intent.build?.action === "accept-offer" && intent.build.selectedPayments?.[0]?.assets[0]?.quantity).toBe("3");
        expect(intent.payouts.find(p => p.assets)?.assets).toEqual([{ unit, quantity: "10" }]);
        result.rerender(view({ ...o, marketOrder: { ...o.marketOrder!, source: { ...o.marketOrder!.source, datumHash: "11".repeat(32) } } }, refresh));
        expect(screen.queryByTestId("complete-offer-review")).not.toBeInTheDocument();
        expect(screen.getByRole("button", { name: "Review complete offer" })).toBeDisabled();
    });
    it("ignores an async balance from an obsolete wallet and resets through away-and-back switches", async () => {
        let resolve!: (rows: string[]) => void;
        const pending = new Promise<string[]>(r => { resolve = r; }), refresh = vi.fn(() => pending), o = offer(), result = render(view(o, refresh));
        fireEvent.click(screen.getByRole("button", { name: "Refresh wallet quantities" }));
        result.rerender(view(o, refresh, alternate));
        await act(async () => { resolve([walletRow(10n)]); await pending; });
        expect(screen.getByRole("button", { name: "Review complete offer" })).toBeDisabled();
        result.rerender(view(o, refresh));
        expect(screen.getByRole("button", { name: "Review complete offer" })).toBeDisabled();
    });
    it("keeps owner cancellation disabled until wallet funding is refreshed and returns complete source ADA", async () => {
        const o = offer(), refresh = vi.fn(async () => [walletRow(1n, maker)]);
        render(view(o, refresh, maker));
        expect(screen.getByRole("button", { name: "Cancel complete offer" })).toBeDisabled();
        fireEvent.click(screen.getByRole("button", { name: "Refresh wallet quantities" }));
        await waitFor(() => expect(screen.getByRole("button", { name: "Cancel complete offer" })).toBeEnabled());
        fireEvent.click(screen.getByRole("button", { name: "Cancel complete offer" }));
        const intent = JSON.parse(screen.getByTestId("complete-offer-review").textContent!) as TxIntent;
        expect(intent.kind).toBe("cancel-offer");
        expect(intent.payouts[0]!.lovelace).toBe("100000000");
        expect(intent.aggroService).toBe(false);
    });
});
