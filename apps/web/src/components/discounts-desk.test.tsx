import { BASE_FEE_TIERS } from "@/test/loyalty-fixtures";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import DiscountsPage from "@/app/discounts/page";
import { guestFeeTiers } from "@/lib/guest-fee-tiers";
import { MockWalletSession } from "./wallet-session";

const mocks = vi.hoisted(() => ({ summary: vi.fn(), challenge: vi.fn(), verify: vi.fn() }));
vi.mock("@/lib/public-api", () => ({ publicAPI: { loyaltySummary: mocks.summary, loyaltyChallenge: mocks.challenge, loyaltyVerify: mocks.verify } }));
const summary = { tiers: BASE_FEE_TIERS, benefitCategories: [],
  network: "mainnet", programId: "fees-v1", identityVerified: true,
  confirmedCount: 123, pendingCount: 2, tier: 1, currentFeeLovelace: "4000000",
  currentBatchFeeLovelace: "20000000", remainingToNextTier: 77, health: "healthy",
};
function view(address: string | null = "addr1mine", networkId: 0 | 1 = 1) {
  return <MockWalletSession address={address} networkId={networkId} chain="cardano"><DiscountsPage /></MockWalletSession>;
}
beforeEach(() => { vi.clearAllMocks(); mocks.summary.mockResolvedValue(summary); });
afterEach(cleanup);

describe("Discounts page", () => {
  it("shows the base tier schedule to guests without requesting wallet data", () => {
    render(view(null));
    expect(screen.getByRole("heading", { name: "Discounts", level: 1 })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Connect to see your fees" })).toBeInTheDocument();
    expect(screen.queryByRole("heading", { name: "Your Aggro fees" })).not.toBeInTheDocument();
    expect(screen.queryByText("Your rate")).not.toBeInTheDocument();
    const rows = within(screen.getByRole("table")).getAllByRole("row").slice(1);
    const text = (row: HTMLElement) => [...row.querySelectorAll("th,td")].map(cell => cell.textContent?.replace(/\s+/g, " ").trim());
    expect(rows.map(text)).toEqual([
      ["0–99", "5 ADA", "25 ADA"], ["100–199", "4 ADA", "20 ADA"], ["200–299", "3 ADA", "15 ADA"], ["300+", "2 ADA", "10 ADA"],
    ]);
    expect(rows.map(text)).toEqual(guestFeeTiers().map((t, i, all) => [i === 3 ? `${t.minimumConfirmedCount}+` : `${t.minimumConfirmedCount}–${all[i + 1]!.minimumConfirmedCount - 1}`, `${Number(t.singleLovelace) / 1e6} ADA`, `${Number(t.batchLovelace) / 1e6} ADA`]));
    expect(mocks.summary).not.toHaveBeenCalled();
  });
  it("requests only the connected wallet and resets earned progress on wallet change", async () => {
    const { rerender } = render(view());
    expect(await screen.findByText("123")).toBeInTheDocument();
    expect(mocks.summary).toHaveBeenLastCalledWith({ signal:expect.any(AbortSignal), body: { wallet: { changeAddress: "addr1mine", addresses: ["addr1mine"], stakeAddress: null }, sessionToken: undefined } });
    mocks.summary.mockImplementationOnce(() => new Promise(() => {}));
    rerender(view("addr1other"));
    expect(screen.queryByText("123")).not.toBeInTheDocument();
    expect(screen.getByRole("status")).toHaveTextContent("Loading your fee history");
    await waitFor(() => expect(mocks.summary).toHaveBeenCalledTimes(2));
    expect(mocks.summary.mock.calls[1][0].body.wallet.changeAddress).toBe("addr1other");
  });
  it("unmounts history on disconnect and ignores late responses before reconnect", async () => {
    let resolve!: (value: typeof summary) => void;
    mocks.summary.mockImplementationOnce(() => new Promise(done => { resolve = done; }));
    const { rerender } = render(view());
    await waitFor(() => expect(mocks.summary).toHaveBeenCalledTimes(1));
    rerender(view(null));
    await act(async () => { resolve(summary); });
    expect(screen.queryByText("123")).not.toBeInTheDocument();
    expect(screen.queryByRole("heading", { name: "Your Aggro fees" })).not.toBeInTheDocument();
    rerender(view());
    expect(await screen.findByText("123")).toBeInTheDocument();
    expect(mocks.summary).toHaveBeenCalledTimes(2);
  });
  it("hides previous progress and stops requests on a wrong-network switch", async () => {
    const { rerender } = render(view());
    expect(await screen.findByText("123")).toBeInTheDocument();
    rerender(view("addr_test1other", 0));
    expect(screen.queryByText("123")).not.toBeInTheDocument();
    expect(screen.getByRole("alert")).toBeInTheDocument();
    expect(mocks.summary).toHaveBeenCalledTimes(1);
    expect(screen.queryByRole("button", { name: "Refresh fee history" })).not.toBeInTheDocument();
  });
});

for (const stage of ["challenge", "verification"] as const) {
  it(`discards a delayed ${stage} when the connected fee panel unmounts`, async () => {
    mocks.summary.mockResolvedValue({ ...summary, identityVerified: false });
    let finishChallenge!: (value: unknown) => void;
    let finishVerification!: (value: unknown) => void;
    const challenge = { challengeId: "challenge-id", address: "signing-address", message: "Ownership", expiresAt: new Date(Date.now() + 60000).toISOString() };
    mocks.challenge.mockImplementation(() => stage === "challenge" ? new Promise(done => { finishChallenge = done; }) : Promise.resolve(challenge));
    mocks.verify.mockImplementation(() => new Promise(done => { finishVerification = done; }));
    const sign = vi.fn(async () => ({ signature: "signature", key: "public-key" }));
    const address = `addr1delayed-${stage}`;
    const { rerender } = render(<MockWalletSession address={address} chain="cardano" networkId={1} signLoyaltyData={sign}><DiscountsPage /></MockWalletSession>);
    fireEvent.click(await screen.findByRole("button", { name: "Verify wallet for discounts" }));
    await waitFor(() => expect(mocks.challenge).toHaveBeenCalledTimes(1));
    if (stage === "verification") await waitFor(() => expect(mocks.verify).toHaveBeenCalledTimes(1));
    rerender(view(null));
    await act(async () => {
      if (stage === "challenge") finishChallenge(challenge);
      else finishVerification({ sessionToken: "abandoned-proof", expiresAt: new Date(Date.now() + 3600000).toISOString() });
    });
    if (stage === "challenge") expect(sign).not.toHaveBeenCalled();
    expect(screen.queryByRole("heading", { name: "Your Aggro fees" })).not.toBeInTheDocument();
    rerender(view(address));
    await screen.findByText("123");
    expect(mocks.summary).toHaveBeenLastCalledWith({ signal:expect.any(AbortSignal), body: expect.objectContaining({ sessionToken: undefined }) });
  });
}
