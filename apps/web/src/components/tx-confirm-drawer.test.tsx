import { afterEach, describe, expect, it, vi } from "vitest";
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import type { TxIntent } from "@aggro/types";
import type { SubmitIntentResult } from "@/lib/submit-intent";
import { MockWalletSession } from "./wallet-session";
import { ToastProvider } from "./toast";
import { publicAPI } from "@/lib/public-api";
import { rememberPending } from "@/lib/pending-transaction";
import { TxConfirmDrawer } from "./tx-confirm-drawer";
const intent: TxIntent = { kind: "buy", venue: "aggro", chain: "cardano", description: "Buy NFT", aggroService: true, payouts: [], notes: [] };
afterEach(()=>{cleanup();vi.useRealTimers();vi.restoreAllMocks();});
function review(submit: (intent: TxIntent) => Promise<SubmitIntentResult>) {
  render(<ToastProvider><MockWalletSession address="addr_buyer" chain="cardano" networkId={1} submitIntent={submit}><TxConfirmDrawer open onClose={() => {}} intent={intent} confirmLabel="Confirm buy" /></MockWalletSession></ToastProvider>);
}
describe("confirmation before wallet signing", () => {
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
