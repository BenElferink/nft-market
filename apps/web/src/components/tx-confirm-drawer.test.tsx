import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import type { TxIntent } from "@aggro/types";
import type { SubmitIntentResult } from "@/lib/submit-intent";
import { MockWalletSession } from "./wallet-session";
import { ToastProvider } from "./toast";
import { TxConfirmDrawer } from "./tx-confirm-drawer";
const intent: TxIntent = { kind: "buy", venue: "aggro", chain: "cardano", description: "Buy NFT", aggroService: true, payouts: [], notes: [] };
afterEach(cleanup);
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
