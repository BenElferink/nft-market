import type { ReactNode } from "react";
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { Listing, TxIntent } from "@aggro/types";
import { actor, alternate, maker, unit, jpgGeneralBatchUIFixture, walletRow } from "../../../../packages/tx/test-fixtures/jpg-general-batch-ui";
import { MockWalletSession } from "./wallet-session";
import { ToastProvider } from "./toast";
import { AddToCart, CART_STORAGE_KEY, CartLink, CartProvider, cartAcceptsListing } from "@/lib/cart";
import * as feeQuote from "@/lib/use-fee-quote";
import { useJpgBatchPaymentSelection } from "./jpg-batch-payment-selection";
import { JpgBatchCancelActions } from "./jpg-batch-cancel-actions";

vi.mock("./tx-confirm-drawer", () => ({ TxConfirmDrawer: ({ open, intent }: { open: boolean; intent: TxIntent | null }) => open ? <pre data-testid="jpg-cancel-review">{JSON.stringify(intent)}</pre> : null }));
beforeEach(() => { vi.stubEnv("NEXT_PUBLIC_NETWORK", "mainnet"); localStorage.clear(); window.dispatchEvent(new StorageEvent("storage", { key: CART_STORAGE_KEY, newValue: null })); });
afterEach(() => { cleanup(); vi.restoreAllMocks(); vi.unstubAllEnvs(); });
const rows = jpgGeneralBatchUIFixture;
function wallet(children: ReactNode, refresh: () => Promise<string[]>, address: string | null = actor, networkId: 0 | 1 = 1) {
  return <MockWalletSession address={address} addresses={address ? [address] : []} chain={address ? "cardano" : null} networkId={address ? networkId : null} heldUnits={[unit]} refreshUtxos={refresh}>{children}</MockWalletSession>;
}
function Choices({ listings }: { listings: Listing[] }) {
  const state = useJpgBatchPaymentSelection(listings, true);
  return <>{state.control}<button type="button" disabled={!state.ready}>Review batch choices</button><output data-testid="jpg-payment-wire">{JSON.stringify(state.selections)}</output></>;
}
async function chooseBoth() {
  fireEvent.click(screen.getByRole("button", { name: "Refresh batch wallet quantities" }));
  const boxes = await screen.findAllByRole("textbox", { name: /Raw quantity of empty name/ });
  expect(boxes).toHaveLength(2);
  fireEvent.change(boxes[0]!, { target: { value: "3" } });
  fireEvent.change(boxes[1]!, { target: { value: "3" } });
}

describe("JPG two-source action entrypoints", () => {
  it("adds distinct raw-unit sources to the real cart and binds separate wildcard rows before requesting a quote", async () => {
    const sources = rows(), captured: Array<TxIntent | null> = [];
    vi.spyOn(feeQuote, "useFeeQuote").mockImplementation(intent => { captured.push(intent); return { intent: null, refresh: vi.fn(), error: undefined, errorStage: undefined, needsWallet: false, loading: false }; });
    render(wallet(<ToastProvider><CartProvider><CartLink />{sources.map(row => <AddToCart key={row.id} listing={row} />)}</CartProvider></ToastProvider>, async () => [walletRow(20n)]));
    for (const button of screen.getAllByTestId("add-to-cart")) { expect(button).toBeEnabled(); fireEvent.click(button); }
    fireEvent.click(screen.getByRole("button", { name: /^cart/i }));
    const drawer = await screen.findByTestId("cart-drawer");
    expect(within(drawer).getAllByTestId("cart-source")).toHaveLength(2);
    expect(within(drawer).getByTestId("cart-sign")).toBeDisabled();
    expect(captured.at(-1)).toBeNull();
    await chooseBoth();
    await waitFor(() => expect(captured.at(-1)?.build?.action).toBe("buy"));
    const build = captured.at(-1)!.build!;
    expect(build.action === "buy" && build.listings.map(row => row.utxo)).toEqual(sources.map(row => row.utxo));
    expect(build.action === "buy" && build.selectedPayments?.map(row => row.payoutIndex)).toEqual([0, 1]);
    expect(within(drawer).getByTestId("cart-sign")).toBeEnabled();
    fireEvent.click(within(drawer).getByRole("checkbox", { name: "Select Complete source 1" }));
    expect(within(drawer).getByTestId("cart-sign")).toBeDisabled();
    expect(captured.at(-1)).toBeNull();
  });
  it("requires the sum of both named and wildcard payments instead of reusing one source's wallet quantity", async () => {
    render(wallet(<Choices listings={rows()} />, async () => [walletRow(19n)]));
    await chooseBoth();
    expect(screen.getByRole("button", { name: "Review batch choices" })).toBeDisabled();
    expect(screen.getByText(/must fund both sources/)).toBeVisible();
  });
  it("resets choices on refresh, source changes, and wallet changes including an away-and-back switch", async () => {
    const sources = rows(), refresh = vi.fn(async () => [walletRow(20n)]), result = render(wallet(<Choices listings={sources} />, refresh));
    await chooseBoth(); expect(screen.getByRole("button", { name: "Review batch choices" })).toBeEnabled();
    fireEvent.click(screen.getByRole("button", { name: "Refresh batch wallet quantities" }));
    await waitFor(() => expect(refresh).toHaveBeenCalledTimes(2));
    await waitFor(() => expect(screen.getAllByRole("textbox").every(input => (input as HTMLInputElement).value === "")).toBe(true));
    const boxes = screen.getAllByRole("textbox"); fireEvent.change(boxes[0]!, { target: { value: "3" } }); fireEvent.change(boxes[1]!, { target: { value: "3" } });
    result.rerender(wallet(<Choices listings={sources} />, refresh, alternate));
    result.rerender(wallet(<Choices listings={sources} />, refresh));
    expect(screen.getByRole("button", { name: "Review batch choices" })).toBeDisabled();
    expect(screen.queryByRole("textbox")).not.toBeInTheDocument();
    await chooseBoth();
    result.rerender(wallet(<Choices listings={[sources[1]!, sources[0]!]} />, refresh));
    expect(screen.getByRole("button", { name: "Review batch choices" })).toBeDisabled();
  });
  it("does not apply a delayed wallet result to another identity", async () => {
    let resolve!: (value: string[]) => void;
    const sources = rows(), result = render(wallet(<Choices listings={sources} />, () => new Promise<string[]>(r => { resolve = r; })));
    fireEvent.click(screen.getByRole("button", { name: "Refresh batch wallet quantities" }));
    result.rerender(wallet(<Choices listings={sources} />, async () => [walletRow(20n)], alternate));
    await act(async () => resolve([walletRow(20n)]));
    expect(screen.queryByRole("textbox")).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Review batch choices" })).toBeDisabled();
  });
  it("selects exactly two same-owner original sources for fee-free full-Value cancellation", () => {
    const sources = rows(), result = render(wallet(<JpgBatchCancelActions listings={sources} />, async () => [], maker));
    const button = screen.getByRole("button", { name: "Review two source recoveries" });
    expect(button).toBeDisabled();
    for (const checkbox of screen.getAllByRole("checkbox")) fireEvent.click(checkbox);
    expect(button).toBeEnabled(); fireEvent.click(button);
    const intent = JSON.parse(screen.getByTestId("jpg-cancel-review").textContent!) as TxIntent;
    expect(intent.aggroService).toBe(false);
    expect(intent.build?.action === "unlist" && intent.build.listings.map(l => l.marketOrder!.source)).toEqual(sources.map(l => l.marketOrder!.source));
    expect(intent.payouts.some(p => p.label === "Aggro service fee" && p.lovelace !== "0")).toBe(false);
    result.rerender(wallet(<JpgBatchCancelActions listings={sources} />, async () => [], maker, 0));
    expect(screen.queryByTestId("jpg-cancel-review")).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Review two source recoveries" })).toBeDisabled();
  });
  it("retains receipt, recovery-only, and unsupported native-profile cart admission", () => {
    const row = rows()[0]!;
    expect(cartAcceptsListing(row)).toBe(true);
    expect(cartAcceptsListing({ ...row, recoveryOnly: true })).toBe(false);
    expect(cartAcceptsListing({ ...row, marketProfile: "wayup-ask" })).toBe(false);
    row.marketOrder!.offered = [];
    expect(cartAcceptsListing(row)).toBe(false);
  });
});
