import { act,cleanup,fireEvent,render,screen,waitFor } from "@testing-library/react";
import { afterEach,describe,expect,it,vi } from "vitest";
import type { Listing,TxIntent } from "@aggro/types";
import { MockWalletSession } from "./wallet-session";
import { JpgPairedValueActions } from "./jpg-paired-value-actions";
import { actor,alternate,unit,walletRow,jpgPairFixture } from "../../../../packages/tx/test-fixtures/jpg-paired-value-ui";
const loader=vi.hoisted(()=>vi.fn());
vi.mock("@aggro/tx",async importOriginal=>({...await importOriginal<typeof import("@aggro/tx")>(),loadJpgPairedListing:loader}));
vi.mock("./trading-status",()=>({useTradingUnavailable:()=>null}));
vi.mock("./tx-confirm-drawer",()=>({TxConfirmDrawer:({open,intent}:{open:boolean;intent:TxIntent|null})=>open?<pre data-testid="paired-source-review">{JSON.stringify(intent)}</pre>:null}));
afterEach(()=>{cleanup();loader.mockReset();});
function view(listing:Listing,refresh:()=>Promise<string[]>,address:string|null=actor){const f=jpgPairFixture();return <MockWalletSession address={address} addresses={address?[address]:[]} heldUnits={[unit]} chain={address?"cardano":null} networkId={1} refreshUtxos={refresh}><JpgPairedValueActions offer={f.offer} target={listing}/></MockWalletSession>;}
describe("listed JPG source offer controls",()=>{
 it("requires fresh complete source and explicit selection, combines source with raw wallet funding",async()=>{
  const f=jpgPairFixture();loader.mockResolvedValue(f.listing);const refresh=vi.fn(async()=>[walletRow(3n)]);render(view(f.listing,refresh));
  expect(screen.getByRole("button",{name:"Review offer with listed source"})).toBeDisabled();fireEvent.click(screen.getByRole("button",{name:"Refresh listed source and wallet"}));
  const selection=await screen.findByRole("textbox",{name:/Raw quantity of empty name/});fireEvent.change(selection,{target:{value:"3"}});
  expect(screen.getByRole("button",{name:"Review offer with listed source"})).toBeDisabled();fireEvent.click(screen.getByRole("checkbox",{name:"Use this listed source and ordinary wallet supplements"}));
  expect(screen.getByRole("button",{name:"Review offer with listed source"})).toBeEnabled();fireEvent.click(screen.getByRole("button",{name:"Review offer with listed source"}));
  const intent=JSON.parse(screen.getByTestId("paired-source-review").textContent!)as TxIntent;expect(intent.aggroService).toBe(false);expect(intent.build?.action==="accept-offer"&&intent.build.listing?.utxo).toEqual(f.listing.utxo);expect(intent.payouts.find(p=>p.label==="Source escrow returned to owner")?.assets).toContainEqual({unit:f.incidental,quantity:"18446744073709551615"});
 });
 it("rejects a combined exact/wildcard shortfall and does not count heldUnits",async()=>{const f=jpgPairFixture();loader.mockResolvedValue(f.listing);render(view(f.listing,async()=>[walletRow(2n)]));fireEvent.click(screen.getByRole("button",{name:"Refresh listed source and wallet"}));const selection=await screen.findByRole("textbox",{name:/Raw quantity of empty name/});fireEvent.change(selection,{target:{value:"3"}});fireEvent.click(screen.getByRole("checkbox"));expect(screen.getByRole("button",{name:"Review offer with listed source"})).toBeDisabled();expect(screen.getByText(/does not hold every requested raw quantity/)).toBeVisible();});
 it("ignores source and wallet results after switching away and back",async()=>{const f=jpgPairFixture();let resolve!:(listing:Listing)=>void;loader.mockImplementation(()=>new Promise<Listing>(r=>{resolve=r;}));const result=render(view(f.listing,async()=>[walletRow(3n)]));fireEvent.click(screen.getByRole("button",{name:"Refresh listed source and wallet"}));result.rerender(view(f.listing,async()=>[walletRow(3n)],alternate));await act(async()=>resolve(f.listing));result.rerender(view(f.listing,async()=>[walletRow(3n)]));expect(screen.getByRole("button",{name:"Review offer with listed source"})).toBeDisabled();expect(screen.getByRole("checkbox")).not.toBeChecked();});
 it("reports source refresh errors accessibly",async()=>{const f=jpgPairFixture();loader.mockRejectedValue(new Error("Original source is no longer live"));render(view(f.listing,async()=>[walletRow(3n)]));fireEvent.click(screen.getByRole("button",{name:"Refresh listed source and wallet"}));await waitFor(()=>expect(screen.getByText("Original source is no longer live")).toBeVisible());expect(screen.getByRole("button",{name:"Review offer with listed source"})).toBeDisabled();});
});
