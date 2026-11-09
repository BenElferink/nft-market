import {cleanup,fireEvent,render,screen} from "@testing-library/react";
import {afterEach,describe,expect,it,vi} from "vitest";
import type {Listing,Offer,MarketOrderManifest,TxIntent} from "@aggro/types";
import {addressFromPaymentStake} from "@aggro/tx/scripts";
import {MockWalletSession} from "./wallet-session";
import {CnftValueActions} from "./cnft-value-actions";
import {cnftReceiveSelectionReady} from "./cnft-receive-selection";
import {ListingActions} from "./listing-actions";
import {OfferRowActions} from "./offer-row-actions";
const {refresh,drawer}=vi.hoisted(()=>({refresh:vi.fn().mockResolvedValue(undefined),drawer:vi.fn()}));
vi.mock("@aggro/types",async original=>({...await original<typeof import("@aggro/types")>(),marketOrderCan:()=>true}));
vi.mock("@/lib/use-market-order-wallet",()=>({useMarketOrderWallet:()=>({value:{lovelace:"100000000",assets:[{unit:"77".repeat(28),quantity:"100"}]},busy:false,refresh})}));
vi.mock("./tx-confirm-drawer",()=>({TxConfirmDrawer:(p:{open:boolean;intent:TxIntent|null})=>{drawer(p);return p.open?<span data-testid="cnft-value-confirm">{p.intent?.kind}</span>:null;}}));
const owner=addressFromPaymentStake("11".repeat(28),null,"mainnet"),buyer=addressFromPaymentStake("22".repeat(28),null,"mainnet"),unit="aa".repeat(28)+"41",token="ab".repeat(28),payment="77".repeat(28),ref={txHash:"cc".repeat(32),index:0};
const manifest:MarketOrderManifest={version:1,orderId:"cnft-v3-direct:"+ref.txHash+"#0",network:"mainnet",profile:"cnft-v3-direct",source:{ref,address:"addr1w89s3lfv7gkugker5llecq6x3k2vjvfnvp4692laeqe6w6s93vj3j",datumHash:"dd".repeat(32),value:{lovelace:"100000000",assets:[{unit,quantity:"2"},{unit:token,quantity:"9"}]}},makerAuthority:"11".repeat(28),refundAddress:owner,offered:[{unit,quantity:"2"},{unit:token,quantity:"9"}],obligations:[{payoutIndex:0,address:owner,exact:{lovelace:"2000000",assets:[{unit:payment,quantity:"4"}]}},{payoutIndex:1,address:buyer,exact:{lovelace:"1000000",assets:[{unit:payment,quantity:"3"}]}}]};
const listing:Listing={id:manifest.orderId,venue:"cnftio",chain:"cardano",marketProfile:"cnft-v3-direct",utxo:ref,asset:{unit,policyId:unit.slice(0,56),assetName:"41",quantity:"2"},collectionPolicyId:unit.slice(0,56),seller:owner,name:"Raw source",image:"",priceLovelace:"3000000",marketOrder:manifest};
const offer:Offer={id:manifest.orderId,venue:"cnftio",chain:"cardano",marketProfile:"cnft-v3-direct",utxo:ref,kind:"asset",policyId:unit.slice(0,56),assetName:"41",offeror:owner,amountLovelace:"97000000",marketOrder:manifest};
function view(order:Listing|Offer=listing){vi.stubEnv("NEXT_PUBLIC_NETWORK","mainnet");return render(<MockWalletSession address={buyer} chain="cardano" networkId={1}><CnftValueActions order={order}/></MockWalletSession>);}
afterEach(()=>{cleanup();vi.clearAllMocks();vi.unstubAllEnvs();});
describe("CNFT explicit complete Value review",()=>{
 it.each([true,false])("exposes no Exchanger controls or generic fallbacks (manifest: %s)",withManifest=>{
  vi.stubEnv("NEXT_PUBLIC_NETWORK","mainnet");
  const id=`cnft-v3-exchanger:${ref.txHash}#${ref.index}`;
  const marketOrder:MarketOrderManifest|undefined=withManifest?{...manifest,orderId:id,profile:"cnft-v3-exchanger"}:undefined;
  const sourceListing:Listing={...listing,id,marketProfile:"cnft-v3-exchanger",marketOrder};
  const sourceOffer:Offer={...offer,id,marketProfile:"cnft-v3-exchanger",marketOrder};
  const callback=vi.fn();
  const buy:TxIntent={kind:"buy",chain:"cardano",venue:"cnftio",aggroService:false,description:"Existing source",payouts:[],notes:[]};
  const {container}=render(<MockWalletSession address={buyer} chain="cardano" networkId={1}>
   <ListingActions listing={sourceListing} buy={buy}/>
   <OfferRowActions venue="cnftio" chain="cardano" offer={sourceOffer} onAccept={callback} onReject={callback} onCancel={callback}/>
  </MockWalletSession>);
  expect(container).toBeEmptyDOMElement();
  expect(drawer).not.toHaveBeenCalled();
  expect(callback).not.toHaveBeenCalled();
 });
 it("requires exact raw purchase choices and discloses every ordered recipient",()=>{view();expect(screen.getByRole("button",{name:"Review selected purchase"})).toBeDisabled();expect(screen.getByLabelText("Ordered fixed CNFT obligations")).toHaveTextContent(owner);expect(screen.getByLabelText("Ordered fixed CNFT obligations")).toHaveTextContent("4 raw units");const boxes=screen.getAllByRole("checkbox");fireEvent.click(boxes[0]!);fireEvent.change(screen.getByLabelText("Raw quantity to receive"),{target:{value:"1"}});fireEvent.click(screen.getByRole("button",{name:"Review selected purchase"}));const p=drawer.mock.calls.at(-1)![0];expect(p.intent.build.selectedReceives).toEqual([{unit,quantity:"1"}]);expect(p.intent.aggroService).toBe(true);expect(screen.getByTestId("cnft-value-confirm")).toHaveTextContent("buy");});
 it("preserves an explicit empty selection for ADA-only existing-offer proceeds",()=>{view(offer);fireEvent.click(screen.getByRole("button",{name:"Review selected offer proceeds"}));const p=drawer.mock.calls.at(-1)![0];expect(p.intent.build.selectedReceives).toEqual([]);expect(p.intent.aggroService).toBe(false);expect(p.intent.build.action).toBe("accept-offer");});
 it("clears choices and review on fresh wallet quantity refresh",()=>{view();fireEvent.click(screen.getAllByRole("checkbox")[0]!);fireEvent.click(screen.getByRole("button",{name:"Review selected purchase"}));fireEvent.click(screen.getByRole("button",{name:"Refresh wallet quantities"}));expect(refresh).toHaveBeenCalledOnce();expect(screen.getAllByRole("checkbox")[0]).not.toBeChecked();expect(screen.queryByTestId("cnft-value-confirm")).not.toBeInTheDocument();});
 it("rejects zero, oversized, duplicate and non-source choices",()=>{for(const value of [[{unit,quantity:"0"}],[{unit,quantity:"3"}],[{unit,quantity:"1"},{unit,quantity:"1"}],[{unit:payment,quantity:"1"}]])expect(cnftReceiveSelectionReady(manifest,value,false)).toBe(false);expect(cnftReceiveSelectionReady(manifest,[],true)).toBe(true);expect(cnftReceiveSelectionReady(manifest,[],false)).toBe(false);});
});
