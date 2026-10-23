import {cleanup,fireEvent,render,screen} from "@testing-library/react";
import {afterEach,describe,expect,it,vi} from "vitest";
import type {Offer,TxIntent} from "@aggro/types";
import {addressFromPaymentStake} from "@aggro/tx/scripts";
import {MockWalletSession} from "./wallet-session";
import {CnftEscrowBatchActions} from "./cnft-escrow-batch-actions";
const {drawer}=vi.hoisted(()=>({drawer:vi.fn()}));
vi.mock("@aggro/types",async original=>({...await original<typeof import("@aggro/types")>(),marketOrderCan:()=>true}));
vi.mock("./tx-confirm-drawer",()=>({TxConfirmDrawer:(p:{open:boolean;intent:TxIntent|null})=>{drawer(p);return p.open?<span data-testid="escrow-review">{p.intent?.kind}</span>:null;}}));
const owner=addressFromPaymentStake("11".repeat(28),null,"mainnet"),other=addressFromPaymentStake("22".repeat(28),null,"mainnet");
function offers(n=2):Offer[]{return Array.from({length:n},(_,i)=>({id:"escrow-"+i,utxo:{txHash:"cc".repeat(32),index:i},chain:"cardano",venue:"cnftio",marketProfile:"cnft-v3-escrow",marketAddress:"fixture",kind:"asset",offeror:owner,policyId:"aa".repeat(28),assetName:"41",amountLovelace:"100000000"}));}
function view(rows=offers(),address=owner){vi.stubEnv("NEXT_PUBLIC_NETWORK","mainnet");return render(<MockWalletSession address={address} chain="cardano" networkId={1}><CnftEscrowBatchActions offers={rows}/></MockWalletSession>);}
afterEach(()=>{cleanup();vi.clearAllMocks();vi.unstubAllEnvs();});
describe("explicit owned CNFT escrow cancellation selection",()=>{
 it("requires two explicit sources, preserves their order and creates a service-free review",()=>{view();const button=screen.getByRole("button",{name:"Review selected cancellations"});expect(button).toBeDisabled();for(const box of screen.getAllByRole("checkbox"))fireEvent.click(box);fireEvent.click(button);const p=drawer.mock.calls.at(-1)![0];expect(p.intent.aggroService).toBe(false);expect(p.intent.build.offers).toEqual(offers());expect(p.intent.build.offer).toEqual(offers()[0]);expect(screen.getByTestId("escrow-review")).toHaveTextContent("cancel-offer");fireEvent.click(screen.getAllByRole("checkbox")[0]!);expect(screen.queryByTestId("escrow-review")).not.toBeInTheDocument();});
 it("excludes another owner's sources and duplicate source projections",()=>{view([...offers(),{...offers()[0]!,id:"duplicate"},{...offers()[0]!,id:"other",utxo:{txHash:"dd".repeat(32),index:0},offeror:other}]);expect(screen.getAllByRole("checkbox")).toHaveLength(2);});
 it("clears old selections and review after a wallet switch",()=>{const result=view();for(const box of screen.getAllByRole("checkbox"))fireEvent.click(box);fireEvent.click(screen.getByRole("button",{name:"Review selected cancellations"}));result.rerender(<MockWalletSession address={other} chain="cardano" networkId={1}><CnftEscrowBatchActions offers={offers()}/></MockWalletSession>);expect(screen.queryByTestId("escrow-review")).not.toBeInTheDocument();expect(screen.queryByTestId("cnft-escrow-batch")).not.toBeInTheDocument();});
 it("retains the bounded selection cap",()=>{view(offers(17));for(const box of screen.getAllByRole("checkbox"))fireEvent.click(box);expect(screen.getByRole("button",{name:"Review selected cancellations"})).toBeDisabled();expect(screen.getByRole("status")).toHaveTextContent("sixteen");});
});
