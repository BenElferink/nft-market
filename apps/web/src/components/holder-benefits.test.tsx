import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { BASE_FEE_TIERS } from "@/test/loyalty-fixtures";
import { BAD_FOX_POLICY, clearHolderBenefits, holderWalletFields } from "@/lib/holder-benefits";
import { HolderBenefits } from "./holder-benefits";
import { forgetLoyaltyProof, loyaltyToken, verifyLoyalty } from "@/lib/loyalty";
import { MockWalletSession, type WalletSession } from "./wallet-session";
import { ToastProvider } from "./toast";
import type { components } from "@aggro/api";
const api = vi.hoisted(() => ({ stakeChallenge: vi.fn(), stakeVerify: vi.fn(), paymentChallenge: vi.fn(), paymentVerify: vi.fn(), quote: vi.fn(), summary: vi.fn() }));
vi.mock("@/lib/public-api", () => ({ publicAPI: { loyaltyChallenge: api.stakeChallenge, loyaltyVerify: api.stakeVerify, loyaltyPaymentChallenge: api.paymentChallenge, loyaltyPaymentVerify: api.paymentVerify, loyaltyQuote: api.quote, loyaltySummary: api.summary } }));
type Summary = components["schemas"]["LoyaltySummary"];
const summary: Summary = { network:"mainnet",programId:"fees",identityVerified:true,confirmedCount:100,pendingCount:0,tier:1,currentFeeLovelace:"4000000",currentBatchFeeLovelace:"20000000",nextTier:2,nextFeeLovelace:"3000000",nextBatchFeeLovelace:"15000000",remainingToNextTier:100,health:"healthy",stableThroughSlot:"1",stableThroughHash:"aa",tiers:BASE_FEE_TIERS,benefitCategories:[{id:"bad-fox-3d",policyId:BAD_FOX_POLICY,title:"Bad Fox 3D",eligibility:"unverified"}] };
const refresh = vi.fn();
const discover = vi.fn();
const sign = vi.fn(async()=>({signature:"sig",key:"key"}));
const wallet = {address:"addr1holder-ui",stakeAddress:"stake1u80fcwkvn0cdy2zn8hlw7vf4v4sq4q23khj4z39wtvflr5cmyn8n7",networkId:1} as const;
function view(data = summary, current = () => true, withProof = true, submitIntent?: WalletSession["submitIntent"], context: Partial<Pick<WalletSession, "address" | "stakeAddress" | "networkId">> = {}) { const connected = {...wallet,...context}; return <ToastProvider><MockWalletSession address={connected.address} stakeAddress={connected.stakeAddress} chain="cardano" networkId={connected.networkId} signLoyaltyData={withProof ? sign : undefined} discoverHolderHints={discover} submitIntent={submitIntent}><HolderBenefits summary={data} onRefresh={refresh} isCurrent={current} /></MockWalletSession></ToastProvider>; }
beforeEach(() => { vi.clearAllMocks();clearHolderBenefits();forgetLoyaltyProof(wallet);forgetLoyaltyProof({...wallet,stakeAddress:null});api.summary.mockResolvedValue(summary);discover.mockResolvedValue([{outRef:{txHash:"aa".repeat(32),index:0},unit:BAD_FOX_POLICY+"01",address:"addr1enterprise-holder"}]);api.stakeChallenge.mockResolvedValue({challengeId:"stake",address:"stake-address",message:"Stake proof"});api.stakeVerify.mockResolvedValue({sessionToken:"token",expiresAt:new Date(Date.now()+3600000).toISOString()});api.paymentChallenge.mockImplementation(async({body})=>({challengeId:body.address,address:body.address,message:"Bind this holding address"}));api.paymentVerify.mockResolvedValue({receiptId:"receipt"}); });
afterEach(cleanup);
it("only advertises the configured collection and neutral missing-art fallback", () => { render(view());expect(screen.getByText("BF3D")).toBeInTheDocument();expect(screen.getByRole("img",{name:"Bad Fox 3D collection"}).querySelector("img")).toBeNull();expect(screen.getByText(/Save 1 ADA/)).toHaveTextContent("5 ADA per batch");expect(screen.queryByText(/Motorcycle/)).not.toBeInTheDocument();expect(screen.getByRole("button",{name:"Buy lowest on Aggro"})).toBeDisabled();expect(discover).not.toHaveBeenCalled(); });
it("proves both active change and enterprise holding control only after explicit verification",async()=>{render(view());fireEvent.click(screen.getByRole("button",{name:"Verify holder benefit"}));await waitFor(()=>expect(refresh).toHaveBeenCalledTimes(1));expect(discover).toHaveBeenCalledTimes(1);expect(api.paymentChallenge.mock.calls.map(([arg])=>arg.body.address)).toEqual([wallet.address,"addr1enterprise-holder"]);expect(api.paymentVerify).toHaveBeenCalledTimes(2);expect(holderWalletFields(wallet)).toEqual({holderHints:[{outRef:{txHash:"aa".repeat(32),index:0},unit:BAD_FOX_POLICY+"01"}]});});
it("never prompts for payment proofs or retains discovery after the wallet changes",async()=>{let done!:(value:unknown)=>void;discover.mockImplementationOnce(()=>new Promise(resolve=>{done=resolve;}));let current=true;render(view(summary,()=>current));fireEvent.click(screen.getByRole("button",{name:"Verify holder benefit"}));await waitFor(()=>expect(discover).toHaveBeenCalledTimes(1));current=false;done([{outRef:{txHash:"aa".repeat(32),index:0},unit:BAD_FOX_POLICY+"01",address:wallet.address}]);await Promise.resolve();expect(api.paymentChallenge).not.toHaveBeenCalled();expect(refresh).not.toHaveBeenCalled();expect(holderWalletFields(wallet)).toEqual({});});
it("offers retry or explicit holder opt-out without clearing earned loyalty identity",async()=>{discover.mockRejectedValueOnce(new Error("Wallet response exceeded the verification limit."));render(view());fireEvent.click(screen.getByRole("button",{name:"Verify holder benefit"}));expect(await screen.findByRole("alert")).toHaveTextContent("Couldn't verify holdings");expect(api.stakeChallenge).not.toHaveBeenCalled();fireEvent.click(screen.getByRole("button",{name:"Continue at loyalty fee without holder benefit"}));expect(holderWalletFields(wallet)).toEqual({holderOptOut:true});expect(refresh).toHaveBeenCalled();});
it("makes unsupported proof wallets explicit and never starts discovery",async()=>{render(view(summary,()=>true,false));fireEvent.click(screen.getByRole("button",{name:"Verify holder benefit"}));expect(await screen.findByRole("alert")).toHaveTextContent("cannot sign holder proofs");expect(discover).not.toHaveBeenCalled();});
it("shows applied and unavailable states from the authoritative summary",()=>{const {rerender}=render(view({...summary,benefitCategories:[{...summary.benefitCategories![0],eligibility:"eligible"}]}));expect(screen.getByText("Applied")).toBeInTheDocument();expect(screen.queryByRole("button",{name:"Verify holder benefit"})).not.toBeInTheDocument();rerender(view({...summary,health:"suspended"}));expect(screen.getByText("Unavailable")).toBeInTheDocument();expect(screen.getByRole("button",{name:"Buy lowest on Aggro"})).toBeDisabled();});
it.each([true, false])("opens the authoritative listing for full-cost review without signing or choosing a replacement (stake address: %s)",async(hasStake)=>{
 const listing: components["schemas"]["Listing"]={id:"aggro:fox",venue:"aggro",chain:"cardano",utxo:{txHash:"bb".repeat(32),index:0},asset:{policyId:BAD_FOX_POLICY,assetName:"01",unit:BAD_FOX_POLICY+"01",quantity:"1"},name:"Fox #1",image:"",priceLovelace:"42000000",seller:"addr1seller",collectionPolicyId:BAD_FOX_POLICY};
 api.quote.mockResolvedValue({id:"fox-quote",programId:"fees",network:"mainnet",releaseId:"test",changeAddress:wallet.address,action:"buy",assetCount:1,confirmedCount:100,tier:1,serviceLovelace:"4000000",baseServiceLovelace:"4000000",holderDiscountLovelace:"0",holderCategories:[],holderEvidence:[],benefitsConfigVersion:"test",identityVerified:true,expiresAt:new Date(Date.now()+60000).toISOString(),expiresAtSlot:"99999"});
 const submit = vi.fn(async()=>({status:"pending" as const,hash:"cc".repeat(32),message:"Fox purchase pending confirmation"}));
 render(view({...summary,benefitCategories:[{...summary.benefitCategories![0],listing}]},()=>true,true,submit,{stakeAddress:hasStake ? wallet.stakeAddress : null}));
 fireEvent.click(screen.getByRole("button",{name:"Buy lowest on Aggro"}));
 await screen.findByText(/Current fee tier: 1/);
 expect(api.quote).toHaveBeenCalledWith({signal:expect.any(AbortSignal),body:expect.objectContaining({intent:expect.objectContaining({build:expect.objectContaining({action:"buy",listings:[listing]})})})});
 expect(screen.getByTestId("fee-breakdown")).toHaveTextContent("42");expect(screen.getByTestId("fee-breakdown")).toHaveTextContent("4");
 expect(sign).not.toHaveBeenCalled();expect(discover).toHaveBeenCalledTimes(hasStake ? 1 : 0);expect(screen.getByTestId("tx-confirm")).toHaveTextContent("Confirm Fox purchase");
 expect(submit).not.toHaveBeenCalled();fireEvent.click(screen.getByTestId("tx-confirm"));await screen.findByText("Fox purchase pending confirmation");expect(submit).toHaveBeenCalledTimes(1);fireEvent.click(screen.getByRole("button",{name:"Close drawer"}));expect(screen.getByText("Pending first acquisition")).toBeInTheDocument();expect(screen.getByRole("button",{name:"Buy lowest on Aggro"})).toBeDisabled();
});
it("discards a delayed payment challenge before signing when the wallet switches",async()=>{
 let resolve!:(value:unknown)=>void;let current=true;
 api.paymentChallenge.mockImplementationOnce(()=>new Promise(done=>{resolve=done;}));
 render(view(summary,()=>current));fireEvent.click(screen.getByRole("button",{name:"Verify holder benefit"}));await waitFor(()=>expect(api.paymentChallenge).toHaveBeenCalledTimes(1));
 const calls=sign.mock.calls.length;current=false;resolve({challengeId:"old",address:"old",message:"Old payment proof"});await Promise.resolve();await Promise.resolve();
 expect(sign).toHaveBeenCalledTimes(calls);expect(api.paymentVerify).not.toHaveBeenCalled();expect(refresh).not.toHaveBeenCalled();
});
it("does not claim an applied benefit during an outage and shows a verified non-holder state",()=>{
 const category=summary.benefitCategories![0];
 const {rerender}=render(view({...summary,health:"suspended",benefitCategories:[{...category,eligibility:"eligible"}]}));expect(screen.getByText("Unavailable")).toBeInTheDocument();expect(screen.queryByText("Applied",{exact:true})).not.toBeInTheDocument();
 rerender(view({...summary,benefitCategories:[{...category,eligibility:"not-held"}]}));expect(screen.getByText("Not held")).toBeInTheDocument();expect(screen.getByText("How savings work")).toBeInTheDocument();
});
it("aborts child verification on unmount even while the parent identity remains current",async()=>{
 let resolve!:(value:unknown)=>void;discover.mockImplementationOnce(()=>new Promise(done=>{resolve=done;}));
 const {unmount}=render(view(summary,()=>true));fireEvent.click(screen.getByRole("button",{name:"Verify holder benefit"}));await waitFor(()=>expect(discover).toHaveBeenCalledTimes(1));
 const signal=discover.mock.calls[0][0] as AbortSignal;unmount();expect(signal.aborted).toBe(true);
 resolve([{outRef:{txHash:"aa".repeat(32),index:0},unit:BAD_FOX_POLICY+"01",address:wallet.address}]);await Promise.resolve();await Promise.resolve();
 expect(api.stakeChallenge).not.toHaveBeenCalled();expect(api.paymentChallenge).not.toHaveBeenCalled();expect(refresh).not.toHaveBeenCalled();expect(holderWalletFields(wallet)).toEqual({});
});

it("distinguishes bounded listing discovery exhaustion from a sold-out collection",()=>{render(view({...summary,benefitCategories:[{...summary.benefitCategories![0],listingAvailability:"unavailable"}]}));expect(screen.getByText(/Couldn’t verify available listings/)).toBeInTheDocument();expect(screen.queryByText(/No supported non-self listing/)).not.toBeInTheDocument();expect(screen.getByRole("button",{name:"Buy lowest on Aggro"})).toBeDisabled();});

it("reuses only freshly confirmed server payment control without another signing prompt", async () => {
  api.summary.mockResolvedValue({ ...summary, holderEligibility: "eligible", holderEvidence: [{ holderAddress: "addr1enterprise-holder" }] });
  render(view()); fireEvent.click(screen.getByRole("button", { name: "Verify holder benefit" }));
  await waitFor(() => expect(refresh).toHaveBeenCalled());
  expect(api.summary).toHaveBeenCalledWith({ signal: expect.any(AbortSignal), body: expect.objectContaining({ sessionToken: expect.any(String) }) });
  expect(api.paymentChallenge).not.toHaveBeenCalled(); expect(api.paymentVerify).not.toHaveBeenCalled();
});

it("explicit verification re-enables discovery after choosing holder opt-out", async () => {
  const { skipHolderBenefits } = await import("@/lib/holder-benefits");
  skipHolderBenefits(wallet as WalletSession);
  render(view({ ...summary, holderEligibility: "opted-out", benefitCategories: [{ ...summary.benefitCategories![0], eligibility: "opted-out" }] }));
  fireEvent.click(screen.getByRole("button", { name: "Verify holder benefit" }));
  await waitFor(() => expect(refresh).toHaveBeenCalled());
  expect(discover).toHaveBeenCalledTimes(1); expect(holderWalletFields(wallet)).toHaveProperty("holderHints");
  expect(holderWalletFields(wallet)).not.toHaveProperty("holderOptOut");
});

it("gives the collection artwork a valid named image role",()=>{
 render(view(summary));
 expect(screen.getByRole("img",{name:"Bad Fox 3D collection"})).toBeInTheDocument();
});

const logoCid = "QmSRFNTxHizrcoXuNb2oKbkSgKpt6npXw8PN7WEh6hLSbQ";
const withCollection = (extra: Record<string, unknown>) => ({ ...summary, benefitCategories: [{ ...summary.benefitCategories![0], collection: { policyId: BAD_FOX_POLICY, chain: "cardano", title: "Bad Fox 3D", description: "", logo: `ipfs://${logoCid}/logo.png`, banner: "", socials: {}, ownerAddress: "addr", royaltyBps: 500, assetCount: 1, nftCount: 1, floorLovelace: "1", volumeLovelace: "1", ...extra } }] }) as unknown as Summary;

it("loads an IPFS collection logo by its catalogue unit and never builds an /ipfs/{cid} URL", () => {
  const unit = `${BAD_FOX_POLICY}01`;
  render(view(withCollection({ logoUnit: unit })));
  const src = screen.getByRole("img", { name: "Bad Fox 3D collection" }).querySelector("img")?.getAttribute("src") ?? "";
  expect(src).toMatch(new RegExp(`/ipfs/asset/${unit}/thumb512$`));
  expect(src).not.toContain(logoCid);
});

it("shows stock art, not an /ipfs/{cid} request, for an IPFS collection logo without a usable unit", () => {
  for (const extra of [{}, { logoUnit: `${"b".repeat(56)}01` }]) {
    const { unmount } = render(view(withCollection(extra)));
    const src = screen.getByRole("img", { name: "Bad Fox 3D collection" }).querySelector("img")?.getAttribute("src") ?? "";
    expect(src).toBe("/art/logo.svg");
    expect(src).not.toMatch(/\/ipfs\//);
    unmount();
  }
});

it("keeps payment-identity loyalty without futile holder proofs or stale applied savings", async () => {
  const paymentWallet = { ...wallet, stakeAddress: null, canSignData: true, signLoyaltyData: sign } as unknown as WalletSession;
  await verifyLoyalty(paymentWallet);
  expect(loyaltyToken(paymentWallet)).toBe("token");
  vi.clearAllMocks();
  render(view({ ...summary, benefitCategories: [{ ...summary.benefitCategories![0], eligibility: "eligible" }] }, () => true, true, undefined, { stakeAddress: null }));
  expect(screen.getByText("Stake identity required")).toBeInTheDocument();
  expect(screen.getByText(/Your payment-identity loyalty fees and progress still apply/)).toBeInTheDocument();
  expect(screen.queryByText("Applied", { exact: true })).not.toBeInTheDocument();
  expect(screen.queryByRole("button", { name: /holder verification|Verify holder benefit/ })).not.toBeInTheDocument();
  expect(screen.getByRole("link", { name: "View collection" })).toHaveAttribute("href", expect.stringContaining(BAD_FOX_POLICY));
  expect(discover).not.toHaveBeenCalled(); expect(sign).not.toHaveBeenCalled();
  expect(api.stakeChallenge).not.toHaveBeenCalled(); expect(api.paymentChallenge).not.toHaveBeenCalled();
  expect(loyaltyToken(paymentWallet)).toBe("token"); expect(holderWalletFields(paymentWallet)).toEqual({});
});

it("requires authoritative verification even with a stake address and eligible category", () => {
  render(view({ ...summary, identityVerified: false, benefitCategories: [{ ...summary.benefitCategories![0], eligibility: "eligible" }] }));
  expect(screen.queryByText("Applied", { exact: true })).not.toBeInTheDocument();
  expect(screen.getByRole("button", { name: "Verify holder benefit" })).toBeEnabled();
});

it.each([{ stakeAddress: null }, { address: "addr1other-holder-ui" }, { networkId: 0 as const }])("aborts delayed holder verification when wallet context changes: %j", async context => {
  let resolve!: (rows: unknown[]) => void;
  discover.mockImplementationOnce(() => new Promise(done => { resolve = done; }));
  const { rerender } = render(view());
  fireEvent.click(screen.getByRole("button", { name: "Verify holder benefit" }));
  await waitFor(() => expect(discover).toHaveBeenCalledTimes(1));
  const signal = discover.mock.calls[0][0] as AbortSignal;
  rerender(view(summary, () => true, true, undefined, context));
  expect(signal.aborted).toBe(true);
  resolve([{ outRef: { txHash: "aa".repeat(32), index: 0 }, unit: BAD_FOX_POLICY + "01", address: wallet.address }]);
  await Promise.resolve(); await Promise.resolve();
  expect(sign).not.toHaveBeenCalled(); expect(api.paymentChallenge).not.toHaveBeenCalled(); expect(refresh).not.toHaveBeenCalled();
  expect(screen.queryByText("Verifying…")).not.toBeInTheDocument();
});
