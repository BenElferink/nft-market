import {afterEach,describe,it,expect,vi} from "vitest";
import {cleanup,fireEvent,render,screen} from "@testing-library/react";
import type {TxIntent} from "@aggro/types";
import {jabRemainingFixture,buyer,owner,unit,incidental} from "../../../../packages/tx/test-fixtures/jab-remaining-ui";
import {ListingActions} from "./listing-actions";
import {MockWalletSession} from "./wallet-session";
import {ToastProvider} from "./toast";
import {CartProvider} from "@/lib/cart";
vi.mock("./tx-confirm-drawer",()=>({TxConfirmDrawer:({open,intent}:{open:boolean;intent:TxIntent|null})=>open?<output data-testid="job-review">{JSON.stringify(intent)}</output>:null}));
afterEach(()=>{cleanup();vi.unstubAllEnvs();});
function view(address:string|null=buyer,networkId:0|1=1){const f=jabRemainingFixture();return <ToastProvider><CartProvider><MockWalletSession address={address} chain={address?"cardano":null} networkId={address?networkId:null}><ListingActions listing={f.listing} buy={f.buy} unlist={f.unlist}/></MockWalletSession></CartProvider></ToastProvider>;}
describe("existing JOB source actions",()=>{
 it("reviews only the named NFT as merchandise and discloses all raw source refunds",()=>{vi.stubEnv("NEXT_PUBLIC_NETWORK","mainnet");render(view());fireEvent.click(screen.getByRole("button",{name:"Buy"}));const intent=JSON.parse(screen.getByTestId("job-review").textContent!) as TxIntent;if(intent.build?.action!=="buy")throw new Error("buy absent");expect(intent.build.listings[0]?.marketOrder?.offered).toEqual([{unit,quantity:"1"}]);expect(intent.build.listings[0]?.marketOrder?.source.value.assets).toContainEqual({unit:incidental,quantity:"18446744073709551615"});expect(intent.payouts.find(p=>p.label==="Native escrow returned to owner")).toMatchObject({address:owner,side:"info",assets:[{unit:incidental,quantity:"18446744073709551615"}]});});
 it("preserves authenticated pointer owner recovery and wrong-network guards",()=>{vi.stubEnv("NEXT_PUBLIC_NETWORK","mainnet");const result=render(view(owner));fireEvent.click(screen.getByRole("button",{name:"Unlist"}));const intent=JSON.parse(screen.getByTestId("job-review").textContent!) as TxIntent;expect(intent.payouts[0]?.address).toBe(owner);expect(intent.payouts[0]?.assets).toHaveLength(2);vi.stubEnv("NEXT_PUBLIC_NETWORK","preview");result.rerender(view(buyer));expect(screen.queryByTestId("job-review")).not.toBeInTheDocument();expect(screen.getByRole("button",{name:"Buy"})).toBeDisabled();});
});
