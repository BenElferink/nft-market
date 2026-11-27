import {cleanup,render,screen} from "@testing-library/react";
import {afterEach,describe,expect,it,vi} from "vitest";
import type {Listing,Offer} from "@aggro/types";
import {VENUE_ADDRESSES} from "@aggro/types";
import AssetPage from "./page";
import type { ActivityEvent } from "@aggro/api";
import { rawPeerOffer,rawPeerStub,unit as rawUnit } from "../../../../../../../packages/tx/test-fixtures/tokenriot-raw-peer-ui";
const{load}=vi.hoisted(()=>({load:vi.fn()}));
vi.mock("@/lib/catalog-loaders",()=>({loadAssetPage:load}));
vi.mock("next/navigation",()=>({notFound:()=>{throw new Error("not-found");}}));
vi.mock("@/components/asset-market-controls",()=>({AssetMarketControls:()=> <div data-testid="live-source-controls"/>}));
vi.mock("@/components/asset-offers",()=>({AssetOffers:({existingOnly}:{existingOnly?:boolean})=><div data-testid="raw-existing-only" data-existing-only={existingOnly}/> }));
vi.mock("@/components/asset-owner",()=>({AssetOwner:()=>null}));
vi.mock("@/components/asset-media-gallery",()=>({AssetMediaGallery:()=>null}));
vi.mock("@/components/asset-traits",()=>({AssetTraits:()=>null}));
vi.mock("@/components/market-activity",()=>({MarketActivity:()=>null}));
vi.mock("@/components/ada-usd",()=>({UsdHint:()=>null}));
vi.mock("@/components/favorite-button",()=>({FavoriteButton:()=>null}));
const unit="aa".repeat(28)+"41",ref={txHash:"cc".repeat(32),index:0};
const listing:Listing={id:"jpg-v3-ask:"+ref.txHash+"#0",venue:"jpg-v3",chain:"cardano",marketProfile:"jpg-v3-ask",marketAddress:VENUE_ADDRESSES["jpg-v3"],utxo:ref,seller:"seller",priceLovelace:"10000000",name:"Raw asset",image:"",asset:{unit,policyId:unit.slice(0,56),assetName:"41",quantity:"7"},collectionPolicyId:unit.slice(0,56),marketOrder:{version:1,orderId:"jpg-v3-ask:"+ref.txHash+"#0",network:"mainnet",profile:"jpg-v3-ask",source:{ref,address:VENUE_ADDRESSES["jpg-v3"],datumHash:"dd".repeat(32),value:{lovelace:"3000000",assets:[{unit,quantity:"7"}]}},makerAuthority:"11".repeat(28),refundAddress:"owner",offered:[{unit,quantity:"7"}],obligations:[{payoutIndex:0,address:"owner",exact:{lovelace:"10000000"}}]}};
const props={params:Promise.resolve({chain:"cardano",unit}),searchParams:Promise.resolve({})};
const marketIds=["raw-source-order-label","raw-peer-offering-label","raw-offer-target-label","recorded-raw-order-label","raw-offer-target-details","asset-market-state","asset-listing","asset-ask"];
const expectNoMarketInPanel=()=>{const panel=screen.getByTestId("asset-info-panel");for(const id of marketIds)for(const el of screen.queryAllByTestId(id))expect(panel).not.toContainElement(el);for(const label of ["Recorded raw order","Existing raw bound exchanges","Raw offer target quantities"])for(const el of screen.queryAllByLabelText(label))expect(panel).not.toContainElement(el);};
afterEach(()=>{cleanup();vi.clearAllMocks();});
describe("raw complete-Value asset page entry",()=>{
 it("renders a fungible source order and actual market controls without an NFT label",async()=>{load.mockResolvedValue({catalog:{listings:[listing],offers:[],sales:[],collections:[]},resolved:{listing,listed:true},story:{events:[],headline:""}});render(await AssetPage(props));expectNoMarketInPanel();expect(screen.getByTestId("live-source-controls")).toBeInTheDocument();expect(screen.getByTestId("raw-source-order-label")).toHaveTextContent("Raw source order");expect(screen.getByRole("heading",{name:"Raw asset"})).toBeInTheDocument();});
 it("retains404 for unrelated fungible catalog rows",async()=>{load.mockResolvedValue({catalog:{listings:[],offers:[],sales:[],collections:[]},resolved:{listing:{...listing,seller:"",marketOrder:undefined},listed:false},story:{events:[],headline:""}});await expect(AssetPage(props)).rejects.toThrow("not-found");});
});

it.each([false,true])("renders raw native offer targets without catalog supply in wildcard mode %s",async wildcard=>{
 const m={...listing.marketOrder!,profile:"jpg-v2-swap",orderId:"jpg-v2-swap:"+ref.txHash+"#0",source:{...listing.marketOrder!.source,address:VENUE_ADDRESSES["jpg-v2"]},offered:[],obligations:[{payoutIndex:0,address:"maker",exact:{lovelace:"0",...wildcard?{}:{assets:[{unit,quantity:"7"}]}},...wildcard?{wildcards:[{policyId:unit.slice(0,56),quantity:"3"}]}:{}}]};
 const offer:Offer={id:m.orderId,venue:"jpg-v2",chain:"cardano",marketProfile:"jpg-v2-swap",marketAddress:VENUE_ADDRESSES["jpg-v2"],utxo:ref,kind:"asset",offeror:"maker",policyId:unit.slice(0,56),assetName:"41",amountLovelace:"100000000",marketOrder:m};
 const stub:Listing={...listing,id:"asset:"+unit,venue:"aggro",seller:"",priceLovelace:"0",marketOrder:undefined,marketProfile:undefined,marketAddress:undefined,asset:{...listing.asset,quantity:undefined}};
 load.mockResolvedValue({catalog:{listings:[stub],offers:[offer],sales:[],collections:[]},resolved:{listing:stub,listed:false},story:{events:[],headline:""}});
 render(await AssetPage(props));expectNoMarketInPanel();expect(screen.getByTestId("raw-offer-target-label")).toHaveTextContent("Raw offer target");expect(screen.getByTestId("raw-offer-target-details")).toHaveTextContent("Global supply unavailable.");expect(screen.getByTestId("raw-offer-target-details")).toHaveTextContent(unit);
 if(wildcard)expect(screen.getByTestId("raw-offer-target-details")).toHaveTextContent("Plus 3 raw units under this policy");else expect(screen.getByLabelText("Exact requested target quantity")).toHaveTextContent("7 raw units");
 expect(screen.queryByText("Burned")).not.toBeInTheDocument();expect(screen.queryByText("NFT")).not.toBeInTheDocument();expect(screen.queryByTestId("asset-ask")).not.toBeInTheDocument();
});


it.each([false,true])("renders native offered-member raw peer access or recorded-only state %s",async historical=>{
 const offer=rawPeerOffer(),stub=rawPeerStub();const event:ActivityEvent={id:"accept:raw",kind:"accept",venue:"tokenriot",chain:"cardano",label:"Raw exchange",at:"2026-10-23T00:00:00Z",ago:"1m",policyId:rawUnit.slice(0,56),unit:rawUnit,amountLovelace:"0",amountAssets:offer.amountAssets,priceScope:"order",marketOrder:offer.marketOrder,targetSourceOrder:offer.targetSourceOrder};
 load.mockResolvedValue({catalog:{listings:[stub],offers:historical?[]:[offer],sales:[],collections:[]},resolved:{listing:stub,listed:false},story:{events:historical?[event]:[],headline:""}});
 render(await AssetPage({params:Promise.resolve({chain:"cardano",unit:rawUnit}),searchParams:Promise.resolve({})}));expectNoMarketInPanel();
 expect(screen.getByTestId(historical?"recorded-raw-order-label":"raw-peer-offering-label")).toHaveTextContent(historical?"Recorded raw order":"Raw bound exchange");expect(screen.getByText(/Global supply unavailable/)).toBeInTheDocument();expect(screen.getByTestId("raw-existing-only")).toHaveAttribute("data-existing-only","true");expect(screen.queryByTestId("asset-ask")).not.toBeInTheDocument();expect(screen.queryByText("NFT")).not.toBeInTheDocument();expect(screen.queryByText(/Burned/)).not.toBeInTheDocument();if(historical)expect(screen.getByText(/No current offer is available/)).toBeInTheDocument();
});

it.each([true,false])("keeps market data and actions below the info panel and above offers (listed %s)",async listed=>{
 const row=listed?listing:{...listing,id:"asset:"+unit,venue:"aggro" as const,seller:"",marketOrder:undefined,marketProfile:undefined,marketAddress:undefined,asset:{...listing.asset,quantity:"1"}};
 load.mockResolvedValue({catalog:{listings:[row],offers:[],sales:[],collections:[]},resolved:{listing:row,listed},story:{events:[],headline:""}});
 render(await AssetPage(props));
 const panel=screen.getByTestId("asset-info-panel"),market=screen.getByTestId("asset-market"),offers=screen.getByTestId("raw-existing-only");
 expect(panel).not.toContainElement(market);
 for(const id of ["asset-listing","asset-ask","live-source-controls"])for(const el of screen.queryAllByTestId(id))expect(panel).not.toContainElement(el);
 expect(panel.compareDocumentPosition(market)&Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
 expect(market.compareDocumentPosition(offers)&Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
 expect(market).toContainElement(screen.getByTestId("live-source-controls"));
 if(listed)expect(market).toContainElement(screen.getByTestId("asset-listing"));
});
