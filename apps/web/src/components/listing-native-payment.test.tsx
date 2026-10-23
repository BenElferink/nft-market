import { nativeWalletRow as ordinaryWalletRow } from "../../../../packages/tx/test-fixtures/tokenriot-complete-ui";
import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { SERVICE_ADDRESS, VENUE_ADDRESSES, type Listing, type TxIntent } from "@aggro/types";
import { ListingActions } from "./listing-actions";
import { MockWalletSession } from "./wallet-session";
import { ToastProvider } from "./toast";
import { CartProvider } from "@/lib/cart";
import { ListingNativeConsideration } from "./native-assets";

vi.mock("./tx-confirm-drawer", () => ({ TxConfirmDrawer: ({ open, intent }: { open: boolean; intent: TxIntent | null }) => open ? <output data-testid="reviewed-token" data-listings={intent?.build?.action === "buy" ? JSON.stringify(intent.build.listings) : undefined}>{intent?.build?.action === "buy" ? intent.build.selectedPaymentUnit ?? "" : ""}</output> : null }));
afterEach(() => { cleanup(); vi.unstubAllEnvs(); });

const policy = "ab".repeat(28);
const listing: Listing = {
  id: "native-ask", venue: "tokenriot", chain: "cardano", marketProfile: "tokenriot-market", marketAddress: VENUE_ADDRESSES.tokenriot,
  utxo: { txHash: "11".repeat(32), index: 0 }, asset: { policyId: "cd".repeat(28), assetName: "41", unit: "cd".repeat(28) + "41", quantity: "1" },
  name: "Native ask", image: "", priceLovelace: "0", nativePrice: { policyId: policy, assetName: "", quantity: "100", anyToken: true }, seller: "source-owner", collectionPolicyId: "cd".repeat(28),
};
const buy: TxIntent = { kind: "buy", venue: "tokenriot", description: "Buy native ask", aggroService: true, payouts: [], notes: [], build: { action: "buy", listings: [listing] } };

function view(heldUnits: readonly string[], address: string | null = SERVICE_ADDRESS, networkId: 0 | 1 = 1) {
  return <ToastProvider><CartProvider><MockWalletSession address={address} chain={address ? "cardano" : null} networkId={address ? networkId : null} heldUnits={heldUnits} refreshUtxos={async()=>address ? [ordinaryWalletRow(heldUnits,address)] : []}><ListingActions listing={listing} buy={buy} /></MockWalletSession></CartProvider></ToastProvider>;
}

describe("explicit native payment selection", () => {
  it.each(["0", "12000000"])("preserves an exact JPG raw native price with %s lovelace through purchase review", priceLovelace => {
    vi.stubEnv("NEXT_PUBLIC_NETWORK", "mainnet");
    const jpg: Listing = {
      ...listing, id: "jpg-native-ask", venue: "jpg-v2", marketProfile: "jpg-v2-swap", marketAddress: VENUE_ADDRESSES["jpg-v2"],
      priceLovelace, nativePrice: priceLovelace === "0" ? { policyId: policy, assetName: "", quantity: "18446744073709551615", anyToken: false } : undefined,
      priceAssets: [{ unit: policy, quantity: "18446744073709551615" }],
    };
    const intent: TxIntent = { ...buy, venue: "jpg-v2", build: { action: "buy", listings: [jpg] } };
    render(<ToastProvider><CartProvider><MockWalletSession address={SERVICE_ADDRESS} chain="cardano" networkId={1} heldUnits={[policy]}>
      <ListingNativeConsideration listing={jpg} /><ListingActions listing={jpg} buy={intent} />
    </MockWalletSession></CartProvider></ToastProvider>);
    expect(screen.queryByRole("combobox")).not.toBeInTheDocument();
    expect(screen.getByText(/18446744073709551615/)).toBeInTheDocument();
    expect(screen.getByText(/Asset name \(hex\): \(empty\)/)).toBeInTheDocument();
    if (priceLovelace === "0") expect(screen.queryByText(/ADA consideration/)).not.toBeInTheDocument();
    else expect(screen.getByText("₳12 ADA consideration")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Buy" })).toBeEnabled();
    expect(screen.getByRole("button", { name: /add to cart/i })).toBeDisabled();
    fireEvent.click(screen.getByRole("button", { name: "Buy" }));
    expect(JSON.parse(screen.getByTestId("reviewed-token").getAttribute("data-listings")!)).toEqual([jpg]);
  });

  it("requires an explicit choice, supports empty asset names, and passes only that exact unit to review", async () => {
    vi.stubEnv("NEXT_PUBLIC_NETWORK", "mainnet");
    render(view([policy + "4142", "ef".repeat(28) + "41", policy]));
    const select = screen.getByRole("combobox", { name: "Payment token" });
    expect(select).toHaveValue("");
    expect(screen.getByRole("button", { name: "Buy" })).toBeDisabled();
    fireEvent.click(screen.getByRole("button", {name:"Refresh wallet quantities"}));
    await waitFor(()=>expect(screen.getAllByRole("option")).toHaveLength(3));
    expect(screen.getByRole("option", { name: /Empty asset name/ })).toHaveValue(policy);
    expect(screen.queryByRole("button", { name: /add to cart/i })).toBeDisabled();
    fireEvent.change(select, { target: { value: policy } });
    fireEvent.click(screen.getByRole("button", { name: "Buy" }));
    expect(screen.getByTestId("reviewed-token")).toHaveTextContent(policy);
  });
  it("invalidates the selected unit when the connected wallet no longer holds it", async () => {
    vi.stubEnv("NEXT_PUBLIC_NETWORK", "mainnet");
    const result = render(view([policy + "41"]));
    fireEvent.click(screen.getByRole("button",{name:"Refresh wallet quantities"}));
    await waitFor(()=>expect(screen.getByRole("combobox")).not.toBeDisabled());
    fireEvent.change(screen.getByRole("combobox"), { target: { value: policy + "41" } });
    fireEvent.click(screen.getByRole("button", { name: "Buy" }));
    expect(screen.getByTestId("reviewed-token")).toBeInTheDocument();
    result.rerender(view([policy + "42"]));
    fireEvent.click(screen.getByRole("button",{name:"Refresh wallet quantities"}));
    await waitFor(()=>expect(screen.getAllByRole("option")).toHaveLength(2));
    expect(screen.getByRole("combobox")).toHaveValue("");
    expect(screen.getByRole("button", { name: "Buy" })).toBeDisabled();
    expect(screen.queryByTestId("reviewed-token")).not.toBeInTheDocument();
  });
  it("keeps guest, missing-token and wrong-network states disabled", async () => {
    vi.stubEnv("NEXT_PUBLIC_NETWORK", "mainnet");
    const result = render(view([], null));
    expect(screen.getByRole("button", { name: "Connect wallet" })).toBeInTheDocument();
    expect(screen.getByRole("combobox")).toBeDisabled();
    expect(screen.getByRole("button", { name: "Buy" })).toBeDisabled();
    result.rerender(view(["ef".repeat(28) + "41"]));
    fireEvent.click(screen.getByRole("button",{name:"Refresh wallet quantities"}));
    await waitFor(()=>expect(screen.getByText(/no payment token under the required policy/i)).toBeInTheDocument());
    expect(screen.getByText(/no payment token under the required policy/i)).toBeInTheDocument();
    vi.stubEnv("NEXT_PUBLIC_NETWORK", "preview");
    result.rerender(view([policy], SERVICE_ADDRESS, 1));
    fireEvent.change(screen.getByRole("combobox"), { target: { value: policy } });
    expect(screen.getByRole("button", { name: "Buy" })).toBeDisabled();
    expect(screen.queryByTestId("reviewed-token")).not.toBeInTheDocument();
  });
});
