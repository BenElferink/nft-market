import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { listIntent } from "@aggro/tx";
const mocks=vi.hoisted(()=>({quote:vi.fn(),status:vi.fn()}));
vi.mock("@/lib/public-api",()=>({publicAPI:{loyaltyQuote:mocks.quote,transactionStatus:mocks.status}}));
import { rememberPending } from "@/lib/pending-transaction";
import type { TxIntent } from "@aggro/types";
import { MockWalletSession } from "./wallet-session";
import { ToastProvider } from "./toast";
import { TxConfirmDrawer } from "./tx-confirm-drawer";
const intent=listIntent([{name:"NFT",unit:"aa".repeat(28)+"41",quantity:"1",priceLovelace:"50000000"}]);
const quote={id:"quote-a",programId:"program",network:"mainnet",releaseId:"release",changeAddress:"addr1buyer",action:"list",assetCount:1,confirmedCount:100,tier:1,serviceLovelace:"4000000",expiresAt:new Date(Date.now()+300000).toISOString(),expiresAtSlot:"9999999",identityVerified:true};
beforeEach(()=>{vi.clearAllMocks();mocks.quote.mockResolvedValue(quote);});
afterEach(cleanup);
function view(address="addr1buyer",submit=vi.fn(async()=>({status:"error" as const,message:"stop"})),open=true) {return <ToastProvider><MockWalletSession address={address} chain="cardano" networkId={1} submitIntent={submit}><TxConfirmDrawer open={open} onClose={()=>{}} intent={intent} confirmLabel="Confirm list"/></MockWalletSession></ToastProvider>;}
it("waits for the quote and submits exactly the fee displayed in review",async()=>{const submit=vi.fn(async()=>({status:"error" as const,message:"stop"}));render(view("addr1buyer",submit));expect(screen.getByTestId("tx-confirm")).toBeDisabled();expect(screen.queryByTestId("fee-breakdown")).not.toBeInTheDocument();await screen.findByText(/Current fee tier: 1/);expect(screen.getByText("Aggro service fee").closest("li")).toHaveTextContent("₳4");fireEvent.click(screen.getByTestId("tx-confirm"));await waitFor(()=>expect(submit).toHaveBeenCalledWith(expect.objectContaining({feeQuote:quote,payouts:expect.arrayContaining([expect.objectContaining({label:"Aggro service fee",lovelace:"4000000"})])})));});
it("blocks signing when quote availability fails",async()=>{mocks.quote.mockRejectedValue(new Error("Verified history unavailable"));render(view());expect(await screen.findByRole("alert")).toHaveTextContent("Verified history unavailable");expect(screen.getByTestId("tx-confirm")).toBeDisabled();});
it("discards a delayed quote after switching wallets",async()=>{let resolve!:(value:typeof quote)=>void;mocks.quote.mockImplementationOnce(()=>new Promise(done=>{resolve=done;}));const {rerender}=render(view());await waitFor(()=>expect(mocks.quote).toHaveBeenCalledTimes(1));mocks.quote.mockResolvedValue({...quote,id:"quote-b",changeAddress:"addr1second",confirmedCount:0,tier:0,serviceLovelace:"5000000",identityVerified:false});rerender(view("addr1second"));await screen.findByText(/Current fee tier: 0/);resolve(quote);await waitFor(()=>expect(screen.getByText(/Current fee tier:/)).toHaveTextContent("Current fee tier: 0"));});
it("does not reissue a quote for unrelated wallet session rerenders",async()=>{const {rerender}=render(view());await screen.findByText(/Current fee tier: 1/);expect(mocks.quote).toHaveBeenCalledTimes(1);rerender(view());await waitFor(()=>expect(screen.getByText(/Current fee tier: 1/)).toBeInTheDocument());expect(mocks.quote).toHaveBeenCalledTimes(1);});
it("offers explicit quote refresh after a submission rejects an expired quote",async()=>{const submit=vi.fn(async()=>({status:"error" as const,message:"Your service fee quote expired. Review again."}));render(view("addr1buyer",submit));await screen.findByText(/Current fee tier: 1/);fireEvent.click(screen.getByTestId("tx-confirm"));const refresh=await screen.findByRole("button",{name:"Refresh service fee and review again"});fireEvent.click(refresh);await waitFor(()=>expect(mocks.quote).toHaveBeenCalledTimes(2));});

it("reopening a review hides the old quote until the new request finishes",async()=>{
 const submit=vi.fn(async()=>({status:"error" as const,message:"stop"}));const {rerender}=render(view("addr1buyer",submit));await screen.findByText(/Current fee tier: 1/);
 rerender(view("addr1buyer",submit,false));let resolve!:(value:typeof quote)=>void;mocks.quote.mockImplementationOnce(()=>new Promise(done=>{resolve=done;}));rerender(view("addr1buyer",submit,true));
 expect(screen.getByTestId("tx-confirm")).toBeDisabled();expect(screen.queryByTestId("fee-breakdown")).not.toBeInTheDocument();await waitFor(()=>expect(mocks.quote).toHaveBeenCalledTimes(2));resolve({...quote,id:"new"});await screen.findByText(/Current fee tier: 1/);
});

it("finishes a pending quoted action against the original unquoted review without another signature",async()=>{
 const close=vi.fn();const hash="11".repeat(32);mocks.status.mockResolvedValue({confirmed:true});
 const submit=vi.fn(async(quoted:TxIntent)=>{rememberPending({kind:"market",hash,wallet:"addr1buyer",request:{intent:quoted}});return {status:"pending" as const,hash,message:"Waiting for confirmation"};});
 render(<ToastProvider><MockWalletSession address="addr1buyer" chain="cardano" networkId={1} submitIntent={submit}><TxConfirmDrawer open onClose={close} intent={intent} confirmLabel="Confirm list"/></MockWalletSession></ToastProvider>);
 await screen.findByText(/Current fee tier: 1/);fireEvent.click(screen.getByTestId("tx-confirm"));fireEvent.click(await screen.findByRole("button",{name:"Check transaction status"}));await waitFor(()=>expect(close).toHaveBeenCalledTimes(1));expect(submit).toHaveBeenCalledTimes(1);
});
it("reconnecting the same wallet cannot revive its old review quote",async()=>{
 const submit=vi.fn(async()=>({status:"error" as const,message:"stop"}));const {rerender}=render(view("addr1buyer",submit));await screen.findByText(/Current fee tier: 1/);rerender(view("",submit));let resolve!:(value:typeof quote)=>void;mocks.quote.mockImplementationOnce(()=>new Promise(done=>{resolve=done;}));rerender(view("addr1buyer",submit));expect(screen.getByTestId("tx-confirm")).toBeDisabled();expect(screen.queryByTestId("fee-breakdown")).not.toBeInTheDocument();await waitFor(()=>expect(mocks.quote).toHaveBeenCalledTimes(2));resolve({...quote,id:"reconnected"});await screen.findByText(/Current fee tier: 1/);
});
it("disables an expired review until a new quote is explicitly requested",async()=>{
 const submit=vi.fn(async()=>({status:"error" as const,message:"stop"}));
 mocks.quote.mockImplementationOnce(async()=>({...quote,expiresAt:new Date(Date.now()+150).toISOString()}));
 render(view("addr1buyer",submit));await screen.findByText(/Current fee tier: 1/);
 expect(await screen.findByRole("alert")).toHaveTextContent("quote expired");expect(screen.getByTestId("tx-confirm")).toBeDisabled();expect(submit).not.toHaveBeenCalled();
 fireEvent.click(screen.getByRole("button",{name:"Refresh service fee and review again"}));await screen.findByText(/Current fee tier: 1/);expect(screen.getByTestId("tx-confirm")).toBeEnabled();expect(submit).not.toHaveBeenCalled();
});
