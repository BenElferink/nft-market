import { BASE_FEE_TIERS } from "@/test/loyalty-fixtures";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
const mocks = vi.hoisted(() => ({ summary: vi.fn(), challenge: vi.fn(), verify: vi.fn(), quote: vi.fn() }));
vi.mock("@/lib/public-api", () => ({ publicAPI: { loyaltySummary: mocks.summary, loyaltyChallenge: mocks.challenge, loyaltyVerify: mocks.verify, loyaltyQuote: mocks.quote } }));
import { MockWalletSession } from "./wallet-session";
import { LoyaltyFees } from "./loyalty-fees";
import { ToastProvider } from "./toast";
const summary = { tiers: BASE_FEE_TIERS, benefitCategories: [], network:"mainnet", programId:"fees-v1", identityVerified:false, confirmedCount:99, pendingCount:2, tier:0, currentFeeLovelace:"5000000",currentBatchFeeLovelace:"25000000",nextBatchFeeLovelace:"20000000", nextTier:1, nextFeeLovelace:"4000000", remainingToNextTier:1, health:"healthy", stableThroughSlot:"100", stableThroughHash:"aa" };
beforeEach(() => { vi.clearAllMocks(); mocks.summary.mockResolvedValue(summary); });
afterEach(cleanup);
function view(address:string|null="addr1mine", signLoyaltyData?: (address:string,message:string)=>Promise<{signature:string;key:string}>, stakeAddress?: string) { return <MockWalletSession address={address} stakeAddress={stakeAddress} networkId={1} chain="cardano" signLoyaltyData={signLoyaltyData}><LoyaltyFees /></MockWalletSession>; }

it.each([false, true])("keeps the holder purchase open on quote refresh (summary failure: %s)", async summaryFailure => {
  const policy = "8804474d85430846883b804375b26b17c563df2338ea9b46652c3164";
  const listing = { id: "aggro:fox", venue: "aggro", chain: "cardano", utxo: { txHash: "bb".repeat(32), index: 0 }, asset: { policyId: policy, assetName: "01", unit: policy + "01", quantity: "1" }, name: "Fox #1", image: "", priceLovelace: "42000000", seller: "addr1seller", collectionPolicyId: policy };
  mocks.summary.mockResolvedValue({ ...summary, identityVerified: true, benefitCategories: [{ id: "bad-fox-3d", policyId: policy, title: "Bad Fox 3D", eligibility: "unverified", listing }] });
  const quote = { id: "quote", network: "mainnet", programId: "fees", releaseId: "test", changeAddress: "addr1mine", action: "buy", assetCount: 1, confirmedCount: 99, tier: 0, serviceLovelace: "5000000", expiresAt: new Date(Date.now() + 60000).toISOString(), expiresAtSlot: "999999", identityVerified: true };
  mocks.quote.mockResolvedValue(quote).mockResolvedValueOnce({ ...quote, expiresAt: new Date(Date.now() - 1000).toISOString() });
  render(<ToastProvider>{view("addr1mine", undefined, "stake1test")}</ToastProvider>);
  fireEvent.click(await screen.findByRole("button", { name: "Buy lowest on Aggro" }));
  await screen.findByText("Invalid or expired fee quote.");
  if (summaryFailure) mocks.summary.mockRejectedValueOnce(new Error("Summary unavailable during review"));
  fireEvent.click(screen.getByRole("button", { name: "Refresh service fee and review again" }));
  await waitFor(() => expect(screen.getByTestId("tx-confirm")).toBeEnabled());
  expect(screen.getByTestId("fee-breakdown")).toHaveTextContent("42");
  expect(mocks.quote).toHaveBeenLastCalledWith(expect.objectContaining({ body: expect.objectContaining({ intent: expect.objectContaining({ build: expect.objectContaining({ listings: [listing] }) }) }) }));
  if (summaryFailure) {
    await screen.findByText("Summary unavailable during review");
    expect(screen.queryByText("Your rate")).not.toBeInTheDocument();
    expect(screen.queryByText("Applied", { exact: true })).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Buy lowest on Aggro", hidden: true })).toBeDisabled();
  }
});
describe("wallet loyalty fee history", () => {
  it("reserves loading space without exposing fee values before the authoritative response", async () => {
    let resolve!: (value: typeof summary) => void;
    mocks.summary.mockImplementationOnce(() => new Promise(done => { resolve = done; }));
    render(view());
    expect(screen.getByTestId("fee-summary-loading")).toHaveTextContent("Loading your fee history");
    expect(screen.queryByRole("progressbar")).not.toBeInTheDocument();
    expect(screen.queryByText("Your rate")).not.toBeInTheDocument();
    await waitFor(() => expect(mocks.summary).toHaveBeenCalledTimes(1));
    resolve(summary);
    expect(await screen.findByRole("progressbar")).toBeInTheDocument();
    expect(screen.queryByTestId("fee-summary-loading")).not.toBeInTheDocument();
  });
  it("does not invent a personalized schedule before connecting", () => { render(view(null)); expect(screen.getByText("Connect to see your fees")).toBeInTheDocument(); expect(screen.queryByRole("cell")).not.toBeInTheDocument(); expect(mocks.summary).not.toHaveBeenCalled(); });
  it("distinguishes stable and pending progress and unsupported identity proofs", async () => { render(view()); expect(await screen.findByText(/confirmed transactions/, {selector:"p"})).toHaveTextContent("99 confirmed transactions · 2 pending"); expect(screen.getByText("1 more transaction")).toBeInTheDocument(); expect(screen.getByRole("progressbar")).toHaveAttribute("aria-valuenow","99"); expect(screen.getByText("Base rate")).toBeInTheDocument(); expect(screen.queryByText(/Next fees:/)).not.toBeInTheDocument(); expect(screen.queryByLabelText("Your current service fees")).not.toBeInTheDocument(); expect(screen.getByText(/This wallet does not support/)).toBeInTheDocument(); });
  it("does not present stale progress or an earned tier during index delay", async () => { mocks.summary.mockResolvedValue({...summary,confirmedCount:300,tier:3,identityVerified:true,currentFeeLovelace:"2000000",currentBatchFeeLovelace:"10000000",health:"suspended"}); render(view()); expect(await screen.findByText(/Fee history is delayed/)).toBeInTheDocument(); expect(screen.queryByRole("progressbar")).not.toBeInTheDocument(); expect(screen.queryByText("Your rate")).not.toBeInTheDocument(); expect(screen.queryByText("Lowest fees unlocked")).not.toBeInTheDocument(); });
  it("retries an API failure without displaying invented progress", async () => { mocks.summary.mockRejectedValueOnce(new Error("Indexer unavailable")); render(view()); expect(await screen.findByRole("alert")).toHaveTextContent("Indexer unavailable"); expect(screen.queryByRole("progressbar")).not.toBeInTheDocument(); fireEvent.click(screen.getByText("Retry fee history")); expect(await screen.findByRole("progressbar")).toBeInTheDocument(); });
  it("signs the exact challenge address and reuses the memory proof for history", async () => { const sign=vi.fn(async()=>({signature:"sig",key:"key"})); mocks.challenge.mockResolvedValue({challengeId:"id",address:"hex-address",message:"Review ownership",expiresAt:new Date(Date.now()+60000).toISOString()}); mocks.verify.mockResolvedValue({sessionToken:"token",expiresAt:new Date(Date.now()+3600000).toISOString()}); render(view("addr1proof",sign)); fireEvent.click(await screen.findByText("Verify wallet for discounts")); await waitFor(()=>expect(mocks.verify).toHaveBeenCalledWith({signal:expect.any(AbortSignal),body:{challengeId:"id",signature:"sig",key:"key"}})); expect(sign).toHaveBeenCalledWith("hex-address","Review ownership",JSON.stringify(["mainnet",1,"addr1proof",null])); await waitFor(()=>expect(mocks.summary).toHaveBeenLastCalledWith({signal:expect.any(AbortSignal),body:expect.objectContaining({sessionToken:"token"})})); });
  it("discards delayed history when wallet identity changes", async () => { let resolve!:(v:typeof summary)=>void; mocks.summary.mockImplementationOnce(()=>new Promise(done=>{resolve=done;})); const {rerender}=render(view("addr1first")); await waitFor(()=>expect(mocks.summary).toHaveBeenCalledTimes(1)); rerender(view("addr1second")); expect(await screen.findByRole("progressbar")).toHaveAttribute("aria-valuenow","99"); resolve({...summary,confirmedCount:299}); await waitFor(()=>expect(screen.getByRole("progressbar")).toHaveAttribute("aria-valuenow","99")); });
});

it("allows an unsupported proof wallet to explicitly choose base fees after proof failure",async()=>{
 mocks.summary.mockRejectedValueOnce(new Error("Your fee identity proof expired."));render(view("addr1-base-choice"));
 expect(await screen.findByRole("alert")).toHaveTextContent("proof expired");expect(screen.queryByRole("button",{name:"Verify wallet again"})).not.toBeInTheDocument();
 fireEvent.click(screen.getByRole("button",{name:"Use base fees (5 / 25 ADA)"}));await screen.findByRole("progressbar");expect(mocks.summary).toHaveBeenLastCalledWith({signal:expect.any(AbortSignal),body:expect.objectContaining({sessionToken:undefined})});
});

it.each([
  [0, "0–99", 5, 25, 0],
  [100, "100–199", 4, 20, 20],
  [200, "200–299", 3, 15, 40],
  [300, "300+", 2, 10, 60],
])("identifies the current fees once at %i confirmed transactions", async (count, range, single, batch, reduction) => {
  mocks.summary.mockResolvedValue({ ...summary, identityVerified:true, confirmedCount:count, tier:Math.min(3,count/100), currentFeeLovelace:String(single*1_000_000), currentBatchFeeLovelace:String(batch*1_000_000), remainingToNextTier:count >= 300 ? null : 100 });
  render(view());
  const marker = await screen.findByText("Your rate");
  const row = marker.closest("tr")!;
  expect(row).toHaveAttribute("aria-current","true");
  expect(within(row).getByText(range)).toBeInTheDocument();
  expect(within(row).getByRole("cell",{name:`${single} ADA`})).toBeInTheDocument();
  expect(within(row).getByRole("cell",{name:`${batch} ADA`})).toBeInTheDocument();
  expect(screen.getAllByText("Your rate")).toHaveLength(1);
  expect(screen.getByRole("table",{name:"Aggro service fee tiers"})).toBeInTheDocument();
  if (count >= 300) {
    expect(screen.getByText("Lowest fees unlocked")).toBeInTheDocument();
    expect(screen.queryByRole("progressbar")).not.toBeInTheDocument();
  } else {
    expect(screen.getByRole("progressbar")).toHaveAttribute("aria-valuenow","0");
    expect(screen.getByRole("progressbar")).toHaveAttribute("aria-valuetext","0 of 100 confirmed transactions in this tier");
  }
  expect(screen.getByText(reduction ? `${reduction}% lower fees` : "Base rate")).toBeInTheDocument();
});


it.each([1, 2])("shows original, applied deduction and final prices for %i eligible categories", async categories => {
  const ids = ["bad-fox-3d", "synthetic-second"].slice(0, categories);
  mocks.summary.mockResolvedValue({ ...summary, identityVerified: true, holderEligibility: "eligible", holderCategories: ids, tiers: BASE_FEE_TIERS.map(row => ({ ...row, singleLovelace: String(Math.max(0, Number(row.singleLovelace) - categories * 1_000_000)), batchLovelace: String(Math.max(0, Number(row.batchLovelace) - categories * 5_000_000)) })) });
  render(view(undefined, undefined, "stake1u80fcwkvn0cdy2zn8hlw7vf4v4sq4q23khj4z39wtvflr5cmyn8n7")); await screen.findByText("Your rate");
  expect(screen.getByLabelText(`Original 5 ADA, holder discount ${categories} ADA, final ${5-categories} ADA`)).toBeInTheDocument();
  expect(screen.getByLabelText(`Original 25 ADA, holder discount ${categories*5} ADA, final ${25-categories*5} ADA`)).toBeInTheDocument();
  if (categories === 2) expect(screen.getByLabelText("Original 2 ADA, holder discount 2 ADA, final 0 ADA")).toBeInTheDocument();
});
it.each(["suspended", "unverified", "opted-out"])("never advertises green deductions for %s eligibility", async state => {
  mocks.summary.mockResolvedValue({ ...summary, health: state === "suspended" ? "suspended" : "healthy", identityVerified: state !== "unverified", holderEligibility: state, holderCategories: [] });
  const { container } = render(view()); await screen.findByRole("table"); await waitFor(() => expect(mocks.summary).toHaveBeenCalled());
  expect(container.querySelector("s")).not.toBeInTheDocument(); expect(screen.queryByLabelText(/holder discount/)).not.toBeInTheDocument();
});

it("explicit base fees also opt out of existing holder hints without changing earned progress", async () => {
  const { saveHolderHints, holderWalletFields, clearHolderBenefits } = await import("@/lib/holder-benefits");
  const wallet = { address: "addr1-base-holder", stakeAddress: null, networkId: 1 } as import("./wallet-session").WalletSession;
  clearHolderBenefits(); saveHolderHints(wallet, [{ outRef: { txHash: "aa".repeat(32), index: 0 }, unit: "bb".repeat(28) + "01" }]);
  mocks.summary.mockRejectedValueOnce(new Error("Your fee identity proof expired.")); render(view(wallet.address));
  fireEvent.click(await screen.findByRole("button", { name: "Use base fees (5 / 25 ADA)" })); await screen.findByRole("progressbar");
  expect(holderWalletFields(wallet)).toEqual({ holderOptOut: true });
  expect(mocks.summary).toHaveBeenLastCalledWith({ signal: expect.any(AbortSignal), body: expect.objectContaining({ sessionToken: undefined, wallet: expect.objectContaining({ holderOptOut: true }) }) });
  clearHolderBenefits();
});

it("keeps payment-only loyalty pricing and never renders stale eligible holder deductions", async () => {
  mocks.summary.mockResolvedValue({...summary,identityVerified:true,confirmedCount:100,tier:1,currentFeeLovelace:"4000000",currentBatchFeeLovelace:"20000000",holderEligibility:"eligible",holderCategories:["bad-fox-3d"]});
  const {container} = render(view());
  await screen.findByText("Your rate");
  expect(screen.getByText(/confirmed transactions/, {selector:"p"})).toHaveTextContent("100 confirmed transactions");
  expect(screen.queryByLabelText(/holder discount/)).not.toBeInTheDocument();
  expect(container.querySelector("s")).not.toBeInTheDocument();
  expect(screen.getByRole("cell",{name:"4 ADA"})).toBeInTheDocument();
});

it("withholds an old holder-discounted schedule for a payment-only wallet", async () => {
  mocks.summary.mockResolvedValue({...summary,identityVerified:true,holderEligibility:"eligible",holderCategories:["bad-fox-3d"],tiers:BASE_FEE_TIERS.map(row=>({...row,singleLovelace:String(Number(row.singleLovelace)-1_000_000),batchLovelace:String(Number(row.batchLovelace)-5_000_000)}))});
  const {container} = render(view());
  await screen.findByText(/Fee history is delayed/);
  expect(screen.queryByLabelText(/holder discount/)).not.toBeInTheDocument();
  expect(container.querySelector("s")).not.toBeInTheDocument();
  expect(screen.queryByText("Your rate")).not.toBeInTheDocument();
});
