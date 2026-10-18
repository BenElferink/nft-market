import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import type { Validation } from "@aggro/api";
import { SERVICE_ADDRESS } from "@aggro/types";

const mocks = vi.hoisted(() => ({ build: vi.fn(), validate: vi.fn(), status: vi.fn(), quote: vi.fn() }));
vi.mock("@/lib/browser-tx", () => ({ buildBrowserRegistryTransaction: mocks.build }));
vi.mock("@/lib/public-api", () => ({ publicAPI: { validateRegistry: mocks.validate, transactionStatus: mocks.status, loyaltyQuote: mocks.quote } }));
vi.mock("@/lib/site", () => ({ pageMetadata: vi.fn(async () => ({ title: "Registry operator" })) }));

import { rememberPending } from "@/lib/pending-transaction";
import { RegistryOperator } from "./registry-operator";
import { MockWalletSession, type WalletSession } from "./wallet-session";
import RegistryPage from "@/app/operator/registry/page";

const policy = "a".repeat(56), secondPolicy = "b".repeat(56), hash = "1".repeat(64), metadata = "c".repeat(64);
function validation(serviceLovelace = "0"): Validation {
  return { bodyHash: hash, expiresAtSlot: "400", requiredKeys: ["a".repeat(56)], confirmation: { serviceLovelace, sellerLovelace: "0", royaltyLovelace: "0", nftDepositLovelace: "0", askLovelace: "0", bidLovelace: "0" } };
}
function view(address: string | null = SERVICE_ADDRESS, submitRegistry = vi.fn(async () => ({ txHash: hash })), content = <RegistryOperator />, discoverHolderHints?: WalletSession["discoverHolderHints"]) {
  return <MockWalletSession address={address} stakeAddress={discoverHolderHints ? "stake1u80fcwkvn0cdy2zn8hlw7vf4v4sq4q23khj4z39wtvflr5cmyn8n7" : undefined} networkId={1} chain="cardano" submitRegistry={submitRegistry} discoverHolderHints={discoverHolderHints}>{content}</MockWalletSession>;
}
function choose(action: string) { fireEvent.change(screen.getByLabelText("Operation"), { target: { value: action } }); }
function fill(label: string, value: string) { fireEvent.change(screen.getByLabelText(label), { target: { value } }); }
function build() { fireEvent.click(screen.getByRole("button", { name: "Build unsigned transaction" })); }
beforeEach(() => {
  vi.clearAllMocks();
  mocks.quote.mockResolvedValue({id:"quote-registry",serviceLovelace:"5000000"});
  mocks.build.mockResolvedValue({ cbor: "aabb", hash });
  mocks.validate.mockImplementation(async ({ body }) => validation(body.operation.action === "initialize" ? "0" : "5000000"));
});
afterEach(cleanup);

describe("registry operator fields and reviewed wallet actions", () => {
  it("uses labeled operation-specific fields and normalized exact wire values", async () => {
    render(view());
    expect(screen.queryByLabelText("Collection policy")).not.toBeInTheDocument();
    choose("publish");
    fill("Collection policy", policy.toUpperCase());
    fill("Royalty basis points", "00500");
    fill("Metadata hash (32 bytes)", metadata.toUpperCase());
    fill("Live predecessor outref", "D".repeat(64) + "#0002");
    build();
    await screen.findByRole("heading", { name: "Review publish" });
    expect(mocks.build).toHaveBeenCalledWith(expect.objectContaining({ operation: { action: "publish", policyId: policy, royaltyBps: "500", metadataHash: metadata, predecessor: { txHash: "d".repeat(64), index: 2 } }, changeAddress: SERVICE_ADDRESS }));
    expect(mocks.validate).toHaveBeenCalledWith({ body: expect.objectContaining({ cbor: "aabb", bodyHash: hash, wallet: expect.objectContaining({ changeAddress: SERVICE_ADDRESS, addresses: [SERVICE_ADDRESS] }) }) });
    choose("transfer");
    expect(screen.getByLabelText("New owner payment address")).toBeInTheDocument();
    expect(screen.queryByLabelText("Royalty basis points")).not.toBeInTheDocument();
    expect(screen.queryByRole("heading", { name: "Review publish" })).not.toBeInTheDocument();
  });

  for (const variant of ["policy", "royalty overflow", "royalty decimal", "metadata", "predecessor", "output index overflow"] as const) {
    it(`rejects malformed ${variant} before loading transaction construction`, async () => {
      render(view());
      choose("publish");
      fill("Collection policy", variant === "policy" ? "invalid" : policy);
      fill("Royalty basis points", variant === "royalty overflow" ? "10001" : variant === "royalty decimal" ? "1.5" : "500");
      fill("Metadata hash (32 bytes)", variant === "metadata" ? "invalid" : metadata);
      fill("Live predecessor outref", variant === "predecessor" ? "invalid" : "d".repeat(64) + (variant === "output index overflow" ? "#65536" : "#0"));
      build();
      await screen.findByRole("alert");
      expect(mocks.build).not.toHaveBeenCalled();
      expect(mocks.validate).not.toHaveBeenCalled();
    });
  }

  it("blocks repeated unsigned build requests while one is pending", async () => {
    let resolve!: (value: { cbor: string; hash: string }) => void;
    mocks.build.mockImplementationOnce(() => new Promise(done => { resolve = done; }));
    render(view());
    const form = screen.getByRole("button", { name: "Build unsigned transaction" }).closest("form")!;
    fireEvent.submit(form);
    fireEvent.submit(form);
    await waitFor(() => expect(mocks.build).toHaveBeenCalledTimes(1));
    expect(screen.getByRole("button", { name: "Working…" })).toBeDisabled();
    await act(async () => resolve({ cbor: "aabb", hash }));
    await screen.findByRole("heading", { name: "Review initialize" });
  });

  it("revalidates before submitting and blocks repeated wallet prompts", async () => {
    let resolve!: (value: { txHash: string }) => void;
    const submit = vi.fn(() => new Promise<{ txHash: string }>(done => { resolve = done; }));
    render(view(SERVICE_ADDRESS, submit));
    build();
    const button = await screen.findByRole("button", { name: "Review in wallet and submit" });
    fireEvent.click(button); fireEvent.click(button);
    await waitFor(() => expect(submit).toHaveBeenCalledTimes(1));
    expect(mocks.validate).toHaveBeenCalledTimes(2);
    await act(async () => resolve({ txHash: hash }));
    expect(await screen.findByRole("status")).toHaveTextContent("Submitted: " + hash);
    expect(screen.queryByRole("button", { name: "Review in wallet and submit" })).not.toBeInTheDocument();
  });

  it("does not sign stale registry inputs or a changed wallet", async () => {
    const submit = vi.fn(async () => ({ txHash: hash }));
    const { rerender } = render(view(SERVICE_ADDRESS, submit));
    build();
    await screen.findByRole("heading", { name: "Review initialize" });
    mocks.validate.mockResolvedValueOnce(validation("2000000"));
    fireEvent.click(screen.getByRole("button", { name: "Review in wallet and submit" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("Registry inputs changed");
    expect(submit).not.toHaveBeenCalled();
    rerender(view(null, submit));
    expect(screen.queryByRole("button", { name: "Review in wallet and submit" })).not.toBeInTheDocument();
    expect(submit).not.toHaveBeenCalled();
  });

  it("shows validation outages and wallet rejection without claiming success", async () => {
    const submit = vi.fn(async () => { throw new Error("Wallet rejected."); });
    render(view(SERVICE_ADDRESS, submit));
    mocks.validate.mockRejectedValueOnce(new Error("Registry API unavailable."));
    build();
    expect(await screen.findByRole("alert")).toHaveTextContent("Registry API unavailable.");
    expect(screen.queryByRole("heading", { name: "Review initialize" })).not.toBeInTheDocument();
    build();
    fireEvent.click(await screen.findByRole("button", { name: "Review in wallet and submit" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("Wallet rejected.");
    expect(screen.queryByRole("status")).not.toBeInTheDocument();
  });

  it("resets the draft when navigation selects another collection policy", async () => {
    const first = await RegistryPage({ searchParams: Promise.resolve({ policy }) });
    const { rerender } = render(view(SERVICE_ADDRESS, undefined, first));
    expect(screen.getByLabelText("Collection policy")).toHaveValue(policy);
    fill("Royalty basis points", "999");
    const second = await RegistryPage({ searchParams: Promise.resolve({ policy: secondPolicy }) });
    rerender(view(SERVICE_ADDRESS, undefined, second));
    expect(screen.getByLabelText("Collection policy")).toHaveValue(secondPolicy);
    expect(screen.getByLabelText("Royalty basis points")).toHaveValue("0");
  });
});

it("checks pending registry status without revalidating or opening the wallet again",async()=>{
 const submit=vi.fn(async()=>{
  rememberPending({kind:"registry",hash,wallet:SERVICE_ADDRESS,request:{cbor:"aabb",witnesses:"cafe"}});
  return {txHash:hash,pending:true};
 });
 render(view(SERVICE_ADDRESS,submit));build();
 fireEvent.click(await screen.findByRole("button",{name:"Review in wallet and submit"}));
 const button=await screen.findByRole("button",{name:"Check transaction status"});
 expect(screen.getByRole("button",{name:"Build unsigned transaction"})).toBeDisabled();
 mocks.validate.mockRejectedValue(new Error("Inputs already spent"));
 mocks.status.mockResolvedValueOnce({confirmed:false}).mockResolvedValueOnce({confirmed:true});
 fireEvent.click(button);
 await waitFor(()=>expect(mocks.status).toHaveBeenCalledTimes(1));
 await waitFor(()=>expect(button).toBeEnabled());
 fireEvent.click(button);
 await waitFor(()=>expect(mocks.status).toHaveBeenCalledTimes(2));
 expect(await screen.findByRole("status")).toHaveTextContent("Submitted: "+hash);
 expect(submit).toHaveBeenCalledTimes(1);expect(mocks.validate).toHaveBeenCalledTimes(2);
});
it("requires a fresh review before signing an expired holder-aware registry quote",async()=>{
 const submit=vi.fn(async()=>({txHash:hash}));
 mocks.quote.mockResolvedValue({id:"expired",serviceLovelace:"5000000",tier:1,holderCategories:["bad-fox-3d"],expiresAt:new Date(Date.now()-1).toISOString()});
 render(view(SERVICE_ADDRESS,submit));choose("update");fill("Collection policy",policy);fill("Royalty basis points","500");fill("Metadata hash (32 bytes)",metadata);build();
 await screen.findByRole("heading",{name:"Review update"});expect(screen.getByText(/Holder benefits applied/)).toHaveTextContent("bad-fox-3d");
 fireEvent.click(screen.getByRole("button",{name:"Review in wallet and submit"}));expect(await screen.findByRole("alert")).toHaveTextContent("quote expired");expect(submit).not.toHaveBeenCalled();expect(screen.queryByRole("heading",{name:"Review update"})).not.toBeInTheDocument();
});

it.each(["retry", "opt-out"])("recovers a generic wallet discovery failure through explicit %s", async recovery => {
  const { clearHolderBenefits } = await import("@/lib/holder-benefits"); clearHolderBenefits();
  const discover = vi.fn().mockRejectedValueOnce(new Error("Wallet response unavailable")).mockResolvedValue([]);
  render(view(SERVICE_ADDRESS, undefined, <RegistryOperator />, discover)); choose("update"); fill("Collection policy", policy); fill("Royalty basis points", "500"); fill("Metadata hash (32 bytes)", metadata); build();
  expect(await screen.findByRole("alert")).toHaveTextContent("Couldn't verify holdings. Wallet response unavailable"); expect(mocks.quote).not.toHaveBeenCalled();
  fireEvent.click(screen.getByRole("button", { name: recovery === "retry" ? "Retry holder discovery" : "Continue at loyalty fee without holder benefit" })); build();
  await screen.findByRole("heading", { name: "Review update" });
  expect(discover).toHaveBeenCalledTimes(recovery === "retry" ? 2 : 1);
  if (recovery === "opt-out") expect(mocks.quote).toHaveBeenCalledWith({ body: expect.objectContaining({ wallet: expect.objectContaining({ holderOptOut: true }) }) });
  clearHolderBenefits();
});

it("discards prepared registry state and late validation before signing across an away-and-back switch", async () => {
  const submit = vi.fn(async () => ({ txHash: hash }));
  const { rerender } = render(view(SERVICE_ADDRESS, submit));
  build();
  await screen.findByRole("heading", { name: "Review initialize" });
  let resolve!: (value: Validation) => void;
  mocks.validate.mockImplementationOnce(() => new Promise(done => { resolve = done; }));
  fireEvent.click(screen.getByRole("button", { name: "Review in wallet and submit" }));
  rerender(view("addr_other", submit));
  rerender(view(SERVICE_ADDRESS, submit));
  await act(async () => { resolve(validation()); });
  expect(submit).not.toHaveBeenCalled();
  expect(screen.queryByRole("heading", { name: "Review initialize" })).not.toBeInTheDocument();
  expect(screen.getByRole("button", { name: "Build unsigned transaction" })).toBeEnabled();
});

it("ignores an old registry submission result after switching away and back", async () => {
  let resolve!: (value: { txHash: string; pending?: boolean }) => void;
  const submit = vi.fn(() => new Promise<{ txHash: string; pending?: boolean }>(done => { resolve = done; }));
  const { rerender } = render(view(SERVICE_ADDRESS, submit));
  build();
  await screen.findByRole("heading", { name: "Review initialize" });
  fireEvent.click(screen.getByRole("button", { name: "Review in wallet and submit" }));
  await waitFor(() => expect(submit).toHaveBeenCalledOnce());
  rerender(view("addr_other", submit));
  rerender(view(SERVICE_ADDRESS, submit));
  await act(async () => { resolve({ txHash: hash, pending: true }); });
  expect(screen.queryByRole("status")).not.toBeInTheDocument();
  expect(screen.queryByRole("button", { name: "Retry previous signed transaction" })).not.toBeInTheDocument();
  expect(screen.getByRole("button", { name: "Build unsigned transaction" })).toBeEnabled();
});
