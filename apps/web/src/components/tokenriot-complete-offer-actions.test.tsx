import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { Listing, Offer, TxIntent } from "@aggro/types";
import { ListingActions } from "./listing-actions";
import { CartProvider } from "@/lib/cart";
import { ToastProvider } from "./toast";
import { MockWalletSession } from "./wallet-session";
import { TokenRiotCompleteOfferActions } from "./tokenriot-complete-offer-actions";
import { actor, alternate, maker, unit, completePair, walletRow } from "../../../../packages/tx/test-fixtures/tokenriot-complete-ui";

vi.mock("./trading-status", () => ({ useTradingUnavailable: () => null }));
vi.mock("./tx-confirm-drawer", () => ({ TxConfirmDrawer: ({ open, intent }: { open: boolean; intent: TxIntent | null }) => open ? <pre data-testid="tr-complete-review">{JSON.stringify(intent)}</pre> : null }));
function view(offer: Offer, target: Listing | undefined, refresh: () => Promise<string[]>, address: string | null = actor, networkId: 0 | 1 = 1) {
  return <MockWalletSession address={address} addresses={address ? [address] : []} heldUnits={[unit]} chain={address ? "cardano" : null} networkId={networkId} refreshUtxos={refresh}><TokenRiotCompleteOfferActions offer={offer} target={target} /></MockWalletSession>;
}
afterEach(cleanup);
describe("complete bound Token Riot offer controls", () => {
  it("discloses all raw quantities and requires fresh ordinary fee funding", async () => {
    const { listing, offer } = completePair(), refresh = vi.fn(async () => [walletRow()]);
    render(view(offer, listing, refresh));
    expect(screen.getByRole("list", { name: "Complete bound target obligations" })).toHaveTextContent("18446744073709551615 raw units");
    expect(screen.getByRole("button", { name: "Review complete bound offer" })).toBeDisabled();
    fireEvent.click(screen.getByRole("button", { name: "Refresh wallet quantities" }));
    await waitFor(() => expect(screen.getByRole("button", { name: "Review complete bound offer" })).toBeEnabled());
    fireEvent.click(screen.getByRole("button", { name: "Review complete bound offer" }));
    const intent = JSON.parse(screen.getByTestId("tr-complete-review").textContent!) as TxIntent;
    expect(intent.aggroService).toBe(false);
    expect(intent.build?.action === "accept-offer" && intent.build.listing?.utxo).toEqual(listing.utxo);
    expect(intent.payouts.find(p=>p.label==="Complete target delivered to offeror")?.assets).toEqual(listing.marketOrder!.source.value.assets);
  });
  it("rejects wallet substitution, stale targets, changed quantities and foreign owners", async () => {
    const { listing, offer } = completePair(), refresh = vi.fn(async () => [walletRow()]);
    for (const target of [undefined, { ...listing, utxo: { ...listing.utxo, index: listing.utxo.index + 1 } }, { ...listing, marketOrder: { ...listing.marketOrder!, source: { ...listing.marketOrder!.source, value: { ...listing.marketOrder!.source.value, assets: [{ unit, quantity: "18" }] } } } }]) {
      const result = render(view(offer, target, refresh));
      fireEvent.click(screen.getByRole("button", { name: "Refresh wallet quantities" }));
      await waitFor(() => expect(refresh).toHaveBeenCalled());
      expect(screen.getByRole("button", { name: "Review complete bound offer" })).toBeDisabled();
      result.unmount();
    }
    render(view(offer, listing, refresh, alternate));
    expect(screen.getByRole("button", { name: "Review complete bound offer" })).toBeDisabled();
  });
  it("owner cancellation needs no original target and returns complete native plus ADA escrow", async () => {
    const { offer } = completePair(), refresh = vi.fn(async () => [walletRow(maker)]);
    render(view({ ...offer, recoveryOnly: true }, undefined, refresh, maker));
    fireEvent.click(screen.getByRole("button", { name: "Refresh wallet quantities" }));
    await waitFor(() => expect(screen.getByRole("button", { name: "Cancel complete offer" })).toBeEnabled());
    fireEvent.click(screen.getByRole("button", { name: "Cancel complete offer" }));
    const intent = JSON.parse(screen.getByTestId("tr-complete-review").textContent!) as TxIntent;
    expect(intent.kind).toBe("cancel-offer");
    expect(intent.payouts[0]!.lovelace).toBe("6000000");
    expect(intent.payouts[0]!.assets).toEqual(offer.marketOrder!.source.value.assets);
  });
  it("resets an open review and ignores obsolete async wallet balances", async () => {
    const { listing, offer } = completePair(); let resolve!: (rows: string[]) => void;
    const pending = new Promise<string[]>(r=>{ resolve=r; }), refresh = vi.fn(()=>pending);
    const result = render(view(offer, listing, refresh));
    fireEvent.click(screen.getByRole("button", { name: "Refresh wallet quantities" }));
    result.rerender(view(offer, listing, refresh, alternate));
    await act(async()=>{ resolve([walletRow()]); await pending; });
    result.rerender(view(offer, listing, refresh));
    expect(screen.getByRole("button", { name: "Review complete bound offer" })).toBeDisabled();
  });
  it("permits owner-bound fill of a zero-price source while direct C6 purchase stays disabled",async()=>{
    const { listing,offer }=completePair(false,true), refresh=vi.fn(async()=>[walletRow()]);
    const result=render(view(offer,listing,refresh));fireEvent.click(screen.getByRole("button",{name:"Refresh wallet quantities"}));
    await waitFor(()=>expect(screen.getByRole("button",{name:"Review complete bound offer"})).toBeEnabled());
    fireEvent.click(screen.getByRole("button",{name:"Review complete bound offer"}));
    const intent=JSON.parse(screen.getByTestId("tr-complete-review").textContent!) as TxIntent;
    expect(intent.build?.action==="accept-offer"&&intent.build.listing?.recoveryOnly).toBe(true);
    result.unmount();
    render(<ToastProvider><CartProvider><MockWalletSession address={maker} chain="cardano" networkId={1}><ListingActions listing={listing} buy={{...intent,kind:"buy",build:{action:"buy",listings:[listing]}}}/></MockWalletSession></CartProvider></ToastProvider>);
    const directBuy=screen.queryByRole("button",{name:"Buy",exact:true});expect(!directBuy||directBuy.hasAttribute("disabled")).toBe(true);
  });
  it("offers one source-bound native wildcard selector and rejects splitting its specific token", async () => {
    const { listing }=completePair(true), refresh=vi.fn(async()=>[walletRow(maker,true)]);
    const buy:TxIntent={kind:"buy",venue:"tokenriot",chain:"cardano",description:"Review complete source",aggroService:true,payouts:[],notes:[],build:{action:"buy",listings:[listing]}};
    render(<ToastProvider><CartProvider><MockWalletSession address={maker} addresses={[maker]} chain="cardano" networkId={1} refreshUtxos={refresh}><ListingActions listing={listing} buy={buy}/></MockWalletSession></CartProvider></ToastProvider>);
    fireEvent.click(screen.getByRole("button",{name:"Refresh wallet quantities"}));
    const empty=await screen.findByRole("textbox",{name:/Raw quantity of empty name/});
    const inputs=screen.getAllByRole("textbox",{name:/Raw quantity of/});const other=inputs.find(input=>input!==empty)!;
    expect(screen.queryByRole("combobox",{name:/payment/i})).not.toBeInTheDocument();
    fireEvent.change(empty,{target:{value:"60"}});fireEvent.change(other,{target:{value:"40"}});
    expect(screen.getByRole("button",{name:"Buy",exact:true})).toBeDisabled();
    expect(screen.getByText(/requires one asset name/)).toBeVisible();
    fireEvent.change(empty,{target:{value:""}});fireEvent.change(other,{target:{value:"100"}});
    expect(screen.getByRole("button",{name:"Buy",exact:true})).toBeEnabled();
  });
  it("keeps disconnected and wrong-network actions disabled", () => {
    const { listing, offer } = completePair(), refresh = vi.fn(async()=>[walletRow()]);
    const result = render(view(offer, listing, refresh, null));
    expect(screen.getByRole("button", { name: "Review complete bound offer" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Connect Cardano wallet" })).toBeEnabled();
    result.rerender(view(offer, listing, refresh, actor, 0));
    expect(screen.getByRole("button", { name: "Review complete bound offer" })).toBeDisabled();
  });
});
