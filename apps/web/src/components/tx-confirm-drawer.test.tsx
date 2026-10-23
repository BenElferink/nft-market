import { afterEach, describe, expect, it, vi } from "vitest";
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import type { Listing, Offer, TxIntent } from "@aggro/types";
import * as feeQuote from "@/lib/use-fee-quote";
import type { SubmitIntentResult } from "@/lib/submit-intent";
import { MockWalletSession } from "./wallet-session";
import { ToastProvider } from "./toast";
import { publicAPI } from "@/lib/public-api";
import { rememberPending } from "@/lib/pending-transaction";
import { TxConfirmDrawer } from "./tx-confirm-drawer";
const intent: TxIntent = { kind: "buy", venue: "aggro", chain: "cardano", description: "Buy NFT", aggroService: true, payouts: [], notes: [] };
afterEach(()=>{cleanup();vi.useRealTimers();vi.restoreAllMocks();});

it("does not present unprepared foreign output amounts to a disconnected wallet", () => {
  const external: TxIntent = { ...intent, venue: "jpg-v3", payouts: [{ address: "seller", lovelace: "100000000", label: "Seller" }], build: { action: "buy", listings: [{ id: "ask", venue: "jpg-v3", utxo: { txHash: "bb", index: 0 }, asset: { policyId: "aa".repeat(28), assetName: "01", unit: "aa".repeat(28) + "01" }, name: "NFT", image: "", priceLovelace: "100000000", seller: "other", collectionPolicyId: "aa".repeat(28) }] } };
  render(<ToastProvider><MockWalletSession address={null} chain={null}><TxConfirmDrawer open onClose={() => {}} intent={external} confirmLabel="Confirm buy" /></MockWalletSession></ToastProvider>);
  expect(screen.getByText("Connect your wallet to load current transaction terms.")).toBeInTheDocument();
  expect(screen.queryByTestId("fee-breakdown")).not.toBeInTheDocument();
});
function review(submit: (intent: TxIntent) => Promise<SubmitIntentResult>) {
  render(<ToastProvider><MockWalletSession address="addr_buyer" chain="cardano" networkId={1} submitIntent={submit}><TxConfirmDrawer open onClose={() => {}} intent={intent} confirmLabel="Confirm buy" /></MockWalletSession></ToastProvider>);
}
describe("confirmation before wallet signing", () => {
  it.each(["jpg-legacy-buysell", "jpg-legacy-offers", "genesis-v2", "genesis-v3", "flipr-v1", "flipr-v2"])("discloses the persistent receipt for a reviewed %s purchase even with a zero service fee", (marketProfile) => {
    const listing: Listing = { id: "legacy", venue: marketProfile.startsWith("genesis-") ? "genesishouse" : marketProfile.startsWith("flipr-") ? "flipr" : "jpg-v2", marketProfile, utxo: { txHash: "ab".repeat(32), index: 0 }, asset: { policyId: "cd".repeat(28), assetName: "01", unit: "cd".repeat(28) + "01", quantity: "1" }, name: "Legacy NFT", image: "", priceLovelace: "1000000", seller: "addr_seller", collectionPolicyId: "cd".repeat(28) };
    const reviewed: TxIntent = { ...intent, venue: listing.venue, build: { action: "buy", listings: [listing] }, payouts: [{ label: "Aggro service fee", address: "addr_service", lovelace: "0" }, { label: "NFT output deposit", address: "addr_buyer", lovelace: "1500000" }] };
    vi.spyOn(feeQuote, "useFeeQuote").mockReturnValue({ intent: reviewed, refresh: vi.fn(), error: undefined, errorStage: undefined, needsWallet: false, loading: false });
    review(vi.fn());
    const note = screen.getByTestId("fee-receipt-notice");
    expect(note).toHaveTextContent("persistent Aggro fee receipt");
    expect(note).toHaveTextContent("Other wallets may display it");
    expect(note).toHaveTextContent("cannot be burned with your wallet signature alone");
    expect(note).toHaveClass("break-words");
    expect(screen.getByTestId("fee-breakdown")).toHaveTextContent("NFT output deposit");
    expect(screen.getByTestId("tx-confirm")).toBeEnabled();
  });

  it("keeps ordinary purchase confirmation free of receipt terms", () => {
    review(vi.fn());
    expect(screen.queryByTestId("fee-receipt-notice")).not.toBeInTheDocument();
  });

  it("does not attach a receipt disclosure to service-free foreign offer fills", () => {
    const reviewed: TxIntent = { ...intent, aggroService: false, kind: "accept-offer", venue: "jpg-v2", build: { action: "accept-offer", offer: { id: "legacy-offer", venue: "jpg-v2", marketProfile: "jpg-legacy-offers", utxo: { txHash: "ab".repeat(32), index: 1 }, kind: "asset", policyId: "cd".repeat(28), assetName: "01", offeror: "addr_offeror", amountLovelace: "1000000" }, assetUnit: "cd".repeat(28) + "01" } };
    vi.spyOn(feeQuote, "useFeeQuote").mockReturnValue({ intent: reviewed, refresh: vi.fn(), error: undefined, errorStage: undefined, needsWallet: false, loading: false });
    review(vi.fn());
    expect(screen.queryByTestId("fee-receipt-notice")).not.toBeInTheDocument();
  });

  it("latches a reentrant sign attempt before the disabled state paints", async () => {
    const submit = vi.fn(async () => {
      if (submit.mock.calls.length === 1) screen.getByTestId("tx-confirm").click();
      return { status: "error", message: "Build refused" } as SubmitIntentResult;
    });
    review(submit);
    fireEvent.click(screen.getByTestId("tx-confirm"));
    await waitFor(() => expect(submit).toHaveBeenCalledTimes(1));
    expect(await screen.findByTestId("tx-confirm-error")).toHaveTextContent("Build refused");
  });
  it("shows the exact live-price error inside the review instead of claiming success", async () => {
    const message = "Listing price changed. Live price: 120000000 lovelace.";
    review(async () => ({ status: "error", message }));
    fireEvent.click(screen.getByTestId("tx-confirm"));
    expect(await screen.findByTestId("tx-confirm-error")).toHaveTextContent(message);
    expect(screen.getByTestId("tx-confirm-drawer")).toBeInTheDocument();
  });
});


it("a status-only button never prompts again when the recovery record disappeared",async()=>{
 const submit=vi.fn(async()=>({status:"pending",hash:"11".repeat(32),message:"Signed transaction pending"} as SubmitIntentResult));
 review(submit);
 fireEvent.click(screen.getByTestId("tx-confirm"));
 await screen.findByRole("button",{name:"Check transaction status"});
 fireEvent.click(screen.getByTestId("tx-confirm"));
 expect(await screen.findByRole("alert")).toHaveTextContent("Recovery record is unavailable");
 expect(submit).toHaveBeenCalledTimes(1);
});
it("polls repeatedly without signing while a signed submission remains ambiguous",async()=>{
 vi.useFakeTimers();
 const status=vi.spyOn(publicAPI,"transactionStatus").mockResolvedValueOnce({confirmed:false}).mockResolvedValueOnce({confirmed:true});
 vi.spyOn(publicAPI,"recoverTransaction").mockResolvedValue({txHash:"11".repeat(32),expiredUnspent:false});
 const submit=vi.fn(async()=>{
  rememberPending({kind:"market",hash:"11".repeat(32),wallet:"addr_buyer",request:{intent}});
  return {status:"pending",hash:"11".repeat(32),message:"Signed transaction pending"} as SubmitIntentResult;
 });
 review(submit);
 await act(async()=>{fireEvent.click(screen.getByTestId("tx-confirm"));});
 await act(async()=>{await vi.advanceTimersByTimeAsync(5000);});
 expect(status).toHaveBeenCalledTimes(1);
 await act(async()=>{await vi.advanceTimersByTimeAsync(5000);});
 expect(status).toHaveBeenCalledTimes(2);expect(submit).toHaveBeenCalledTimes(1);
 expect(sessionStorage.getItem("aggro.pending.v1:addr_buyer")).toBeNull();
});

it("links the connected wallet fee review to Discounts", () => {
  review(vi.fn());
  expect(screen.getByRole("link", { name: "Your Aggro fees and progress" })).toHaveAttribute("href", "/discounts");
});

function scopedReview(address: string | null, submit: (intent: TxIntent) => Promise<SubmitIntentResult>, onClose = () => {}, open = true) {
  return <ToastProvider><MockWalletSession address={address} chain={address ? "cardano" : null} networkId={address ? 1 : null} submitIntent={submit}><TxConfirmDrawer open={open} onClose={onClose} intent={intent} confirmLabel="Confirm buy" /></MockWalletSession></ToastProvider>;
}
function saveRecovery(wallet = "addr_buyer") {
  rememberPending({ kind: "market", wallet, hash: "11".repeat(32), request: { intent, cbor: "00", witnesses: "00" } });
}

it("scopes pending recovery to its wallet and restores it after closing or reconnecting", async () => {
  sessionStorage.clear();
  saveRecovery();
  const submit = vi.fn();
  const { rerender } = render(scopedReview("addr_buyer", submit));
  await screen.findByRole("button", { name: "Check transaction status" });
  rerender(scopedReview("addr_other", submit));
  await waitFor(() => expect(screen.queryByRole("button", { name: "Check transaction status" })).not.toBeInTheDocument());
  expect(screen.queryByRole("button", { name: "Retry previous signed transaction" })).not.toBeInTheDocument();
  rerender(scopedReview("addr_buyer", submit));
  await screen.findByRole("button", { name: "Check transaction status" });
  rerender(scopedReview("addr_buyer", submit, undefined, false));
  rerender(scopedReview("addr_buyer", submit));
  await screen.findByRole("button", { name: "Check transaction status" });
  expect(submit).not.toHaveBeenCalled();
  sessionStorage.clear();
});

it("ignores an old submit error after switching away and back to the same wallet", async () => {
  sessionStorage.clear();
  let resolve!: (result: SubmitIntentResult) => void;
  const submit = vi.fn(() => new Promise<SubmitIntentResult>(done => { resolve = done; }));
  const { rerender } = render(scopedReview("addr_buyer", submit));
  fireEvent.click(screen.getByTestId("tx-confirm"));
  rerender(scopedReview("addr_other", submit));
  rerender(scopedReview("addr_buyer", submit));
  await act(async () => { resolve({ status: "error", message: "Old wallet rejected" }); });
  expect(screen.queryByText("Old wallet rejected")).not.toBeInTheDocument();
  expect(screen.getByTestId("tx-confirm")).toBeEnabled();
});

it("ignores an old retry response and preserves the reconnected wallet recovery", async () => {
  sessionStorage.clear();
  saveRecovery();
  let resolve!: (result: { txHash: string; pending: boolean }) => void;
  vi.spyOn(publicAPI, "submitTransaction").mockImplementationOnce(() => new Promise(done => { resolve = done; }));
  const submit = vi.fn();
  const { rerender } = render(scopedReview("addr_buyer", submit));
  fireEvent.click(await screen.findByRole("button", { name: "Retry previous signed transaction" }));
  rerender(scopedReview("addr_other", submit));
  rerender(scopedReview("addr_buyer", submit));
  await screen.findByRole("button", { name: "Check transaction status" });
  await act(async () => { resolve({ txHash: "11".repeat(32), pending: true }); });
  expect(screen.queryByText(/Signed transaction resent/)).not.toBeInTheDocument();
  expect(screen.getByRole("button", { name: "Check transaction status" })).toBeEnabled();
  expect(sessionStorage.getItem("aggro.pending.v1:addr_buyer")).not.toBeNull();
  expect(submit).not.toHaveBeenCalled();
  sessionStorage.clear();
});

it("does not close a new wallet review after an old explicit status request resolves", async () => {
  sessionStorage.clear();
  saveRecovery();
  let resolve!: (result: { confirmed: boolean }) => void;
  vi.spyOn(publicAPI, "transactionStatus").mockImplementationOnce(() => new Promise(done => { resolve = done; }));
  const close = vi.fn();
  const submit = vi.fn();
  const { rerender } = render(scopedReview("addr_buyer", submit, close));
  fireEvent.click(await screen.findByRole("button", { name: "Check transaction status" }));
  rerender(scopedReview("addr_other", submit, close));
  await act(async () => { resolve({ confirmed: true }); });
  expect(close).not.toHaveBeenCalled();
  expect(screen.getByTestId("tx-confirm-drawer")).toBeInTheDocument();
  expect(screen.getByTestId("tx-confirm")).toBeEnabled();
  sessionStorage.clear();
});

it("clears transient errors when an externally closed drawer reopens", async () => {
  sessionStorage.clear();
  const submit = vi.fn(async () => ({ status: "error", message: "Review failed" }) as SubmitIntentResult);
  const { rerender } = render(scopedReview("addr_buyer", submit));
  fireEvent.click(screen.getByTestId("tx-confirm"));
  await screen.findByTestId("tx-confirm-error");
  rerender(scopedReview("addr_buyer", submit, undefined, false));
  rerender(scopedReview("addr_buyer", submit));
  await waitFor(() => expect(screen.queryByTestId("tx-confirm-error")).not.toBeInTheDocument());
});

it("does not offer another signature when restored recovery is malformed", async () => {
  sessionStorage.setItem("aggro.pending.v1:addr_buyer", "invalid-json");
  const submit = vi.fn();
  render(scopedReview("addr_buyer", submit));
  fireEvent.click(await screen.findByRole("button", { name: "Check transaction status" }));
  await screen.findByTestId("tx-confirm-error");
  expect(submit).not.toHaveBeenCalled();
  sessionStorage.clear();
});

it("maps every escrow cancellation source to its complete refund and burn in the real drawer",()=>{
 const policy="aa".repeat(28),unit=policy+"41",witness="bb".repeat(28)+"42",address="addr_owner";
 const offers:Offer[]=[0,1].map(index=>({id:`bid-${index}`,venue:"cnftio",chain:"cardano",marketProfile:"cnft-v3-escrow",marketAddress:"addr_script",utxo:{txHash:"cc".repeat(32),index},kind:"asset",policyId:policy,assetName:"41",offeror:address,amountLovelace:"100000000",marketOrder:{version:1,orderId:`cnft-v3-escrow:${"cc".repeat(32)}#${index}`,profile:"cnft-v3-escrow",network:"mainnet",source:{ref:{txHash:"cc".repeat(32),index},address:"addr_script",datumHash:"dd".repeat(32),value:{lovelace:"100000000",assets:[{unit,quantity:"17"},{unit:witness,quantity:"1"}]}},makerAuthority:"11".repeat(28),refundAddress:address,offered:[],obligations:[],sourceAllocations:[{role:"maker",address,value:{lovelace:"100000000",assets:[{unit,quantity:"17"}]}},{role:"burn",value:{lovelace:"0",assets:[{unit:witness,quantity:"1"}]}}]}}));
 const reviewed:TxIntent={kind:"cancel-offer",chain:"cardano",venue:"cnftio",description:"Cancel two existing escrow sources",aggroService:false,notes:[],payouts:offers.map(()=>({address,lovelace:"100000000",assets:[{unit,quantity:"17"}],label:"Returned to you",side:"info"})),build:{action:"cancel-offer",offer:offers[0]!,offers}};
 vi.spyOn(feeQuote,"useFeeQuote").mockReturnValue({intent:reviewed,refresh:vi.fn(),error:undefined,errorStage:undefined,needsWallet:false,loading:false});
 review(vi.fn());const section=screen.getByTestId("cnft-escrow-source-review");
 expect(section).toHaveTextContent(`${"cc".repeat(32)}#0`);expect(section).toHaveTextContent(`${"cc".repeat(32)}#1`);expect(section).toHaveTextContent("Complete owner refund");expect(section).toHaveTextContent("Bid witness tokens burned");expect(section).toHaveTextContent("17 raw units");expect(section).toHaveTextContent(address);expect(screen.getByTestId("fee-breakdown")).toHaveTextContent("Returned to you");expect(screen.getByTestId("tx-confirm")).toBeEnabled();
});
