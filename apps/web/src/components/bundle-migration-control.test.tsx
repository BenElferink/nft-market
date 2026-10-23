import { cleanup,fireEvent,render,screen } from "@testing-library/react";
import { afterEach,describe,expect,it,vi } from "vitest";
import type { TxIntent } from "@aggro/types";
import { maker,alternate,valueListing } from "../../../../packages/tx/test-fixtures/value-offer-ui";
import { MockWalletSession } from "./wallet-session";
import { BundleMigrationControl } from "./bundle-migration-control";
vi.mock("@/lib/listing-access",()=>({listingAccessForSession:()=>({canMigrate:true})}));
vi.mock("./tx-confirm-drawer",()=>({TxConfirmDrawer:({open,intent}:{open:boolean;intent:TxIntent|null})=>open?<pre data-testid="migration-review">{JSON.stringify(intent)}</pre>:null}));
afterEach(cleanup);
function listing(){const l=valueListing(),unit=l.asset.unit;l.marketOrder!.source.value.assets=[{unit,quantity:"1"},{unit:unit.slice(0,56)+"45",quantity:"1"},{unit:"cd".repeat(28),quantity:"100"},{unit:"ef".repeat(28)+"000643b041",quantity:"1"}];return l;}
function view(l=listing(),address=maker){return <MockWalletSession address={address} chain="cardano" networkId={1}><BundleMigrationControl listing={l}/></MockWalletSession>;}
describe("explicit per-NFT migration control",()=>{
 it("requires separate chosen prices and keeps source totals unallocated",()=>{
  render(view());fireEvent.click(screen.getByRole("button",{name:"Migrate to Aggro"}));
  const inputs=screen.getAllByRole("textbox");expect(inputs).toHaveLength(2);expect(screen.getByRole("button",{name:"Review migration"})).toBeDisabled();
  fireEvent.change(inputs[0]!,{target:{value:"17"}});fireEvent.change(inputs[1]!,{target:{value:"29"}});
  fireEvent.click(screen.getByRole("button",{name:"Review migration"}));
  const intent=JSON.parse(screen.getByTestId("migration-review").textContent!) as TxIntent;
  expect(intent.build?.action==="migrate"&&intent.build.items?.map(item=>item.priceLovelace)).toEqual(["17000000","29000000"]);
  expect(intent.payouts.find(p=>p.label==="Aggro service fee")?.lovelace).toBe("25000000");
  expect(screen.getByText(/Every unselected unit and the complete source ADA/)).toBeVisible();
 });
 it("rejects zero/overprecision and closes the old review when a price changes",()=>{
  render(view());fireEvent.click(screen.getByRole("button",{name:"Migrate to Aggro"}));const input=screen.getAllByRole("textbox")[0]!;
  fireEvent.change(input,{target:{value:"0"}});expect(input).toHaveAttribute("aria-invalid","true");expect(screen.getByRole("button",{name:"Review migration"})).toBeDisabled();
  fireEvent.change(input,{target:{value:"1.0000001"}});expect(screen.getByRole("button",{name:"Review migration"})).toBeDisabled();
  fireEvent.change(input,{target:{value:"1"}});fireEvent.click(screen.getByRole("button",{name:"Review migration"}));expect(screen.getByTestId("migration-review")).toBeVisible();
  fireEvent.change(input,{target:{value:"2"}});expect(screen.queryByTestId("migration-review")).not.toBeInTheDocument();
 });
 it("clears selected prices and review when wallet or source changes",()=>{
  const l=listing(),result=render(view(l));fireEvent.click(screen.getByRole("button",{name:"Migrate to Aggro"}));fireEvent.change(screen.getAllByRole("textbox")[0]!,{target:{value:"17"}});fireEvent.click(screen.getByRole("button",{name:"Review migration"}));
  result.rerender(view(l,alternate));expect(screen.queryByTestId("migration-review")).not.toBeInTheDocument();expect(screen.queryByRole("textbox")).not.toBeInTheDocument();
  result.rerender(view({...l,utxo:{...l.utxo,index:2}},maker));fireEvent.click(screen.getByRole("button",{name:"Migrate to Aggro"}));expect(screen.getAllByRole("textbox")[0]).toHaveValue("");
 });
});
