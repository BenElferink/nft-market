import { afterEach, describe, expect, it, vi } from "vitest";
import type { components, Validation } from "@aggro/api";
import { SERVICE_ADDRESS } from "@aggro/types";
import { submitRegistryTransaction } from "./registry-submit";

type Request = components["schemas"]["RegistryRequest"];
const hash = "1".repeat(64);
function validation(serviceLovelace = "0"): Validation {
  return { bodyHash: hash, expiresAtSlot: "400", requiredKeys: ["a".repeat(56)], confirmation: { serviceLovelace, sellerLovelace: "0", royaltyLovelace: "0", nftDepositLovelace: "0", askLovelace: "0", bidLovelace: "0" } };
}
function fixture(operation: Request["operation"] = { action: "initialize" }) {
  const request: Request = { feeQuoteId: operation.action === "initialize" ? undefined : "quote-registry", operation, wallet: { changeAddress: SERVICE_ADDRESS, addresses: [SERVICE_ADDRESS] }, cbor: "aabb", bodyHash: hash };
  const validate = vi.fn(async () => validation(operation.action === "initialize" ? "0" : "5000000"));
  const signTx = vi.fn(async () => "cafe");
  const submit = vi.fn(async () => ({ txHash: hash }));
  const input: Parameters<typeof submitRegistryTransaction>[0] = { request, reviewedServiceLovelace: operation.action === "initialize" ? "0" : "5000000", address: SERVICE_ADDRESS, addresses: [SERVICE_ADDRESS], networkId: 1, validate, signTx, submit };
  return { request, validate, signTx, submit, input };
}
afterEach(() => { vi.unstubAllEnvs(); sessionStorage.clear(); vi.restoreAllMocks(); });

describe("registry wallet transaction submission boundary", () => {
  it("validates the exact unsigned body before signing and submits only returned witnesses", async () => {
    vi.stubEnv("NEXT_PUBLIC_NETWORK", "mainnet");
    const f = fixture();
    const order: string[] = [];
    f.validate.mockImplementation(async () => { order.push("validate"); return validation(); });
    f.signTx.mockImplementation(async () => { order.push("sign"); return "cafe"; });
    f.submit.mockImplementation(async () => { order.push("submit"); return { txHash: hash }; });
    expect(await submitRegistryTransaction(f.input)).toEqual({ txHash: hash });
    expect(order).toEqual(["validate", "sign", "submit"]);
    expect(f.validate).toHaveBeenCalledWith(f.request);
    expect(f.signTx).toHaveBeenCalledWith("aabb", true);
    expect(f.submit).toHaveBeenCalledWith({ ...f.request, witnesses: "cafe" });
    expect(f.request.witnesses).toBeUndefined();
  });

  it("requires a quoted service fee for a collection operation", async () => {
    const f = fixture({ action: "update", policyId: "a".repeat(56), royaltyBps: "500", metadataHash: "b".repeat(64) });
    expect(await submitRegistryTransaction(f.input)).toEqual({ txHash: hash });
    f.validate.mockResolvedValue(validation("0"));
    f.signTx.mockClear();
    await expect(submitRegistryTransaction(f.input)).rejects.toThrow(/validation differs/);
    expect(f.signTx).not.toHaveBeenCalled();
  });

  for (const variant of ["wrong network", "missing wallet", "changed wallet", "removed wallet address", "signed body", "missing hash", "malformed hash"] as const) {
    it(`rejects ${variant} before contacting validation or opening CIP-30`, async () => {
      const f = fixture();
      if (variant === "wrong network") vi.stubEnv("NEXT_PUBLIC_NETWORK", "preview");
      else if (variant === "missing wallet") f.input.address = null;
      else if (variant === "changed wallet") f.request.wallet.changeAddress = "different-wallet";
      else if (variant === "removed wallet address") f.request.wallet.addresses = [SERVICE_ADDRESS, "removed-wallet-address"];
      else if (variant === "signed body") f.request.witnesses = "already-signed";
      else if (variant === "missing hash") delete f.request.bodyHash;
      else f.request.bodyHash = "invalid";
      await expect(submitRegistryTransaction(f.input)).rejects.toThrow();
      expect(f.validate).not.toHaveBeenCalled();
      expect(f.signTx).not.toHaveBeenCalled();
      expect(f.submit).not.toHaveBeenCalled();
    });
  }

  for (const variant of ["body hash", "empty required keys", "expiry", "service fee", "API rejection"] as const) {
    it(`rejects ${variant} before asking the wallet to sign`, async () => {
      const f = fixture();
      const value = validation();
      if (variant === "body hash") value.bodyHash = "2".repeat(64);
      else if (variant === "empty required keys") value.requiredKeys = [];
      else if (variant === "expiry") value.expiresAtSlot = "invalid";
      else if (variant === "service fee") value.confirmation.serviceLovelace = "2000000";
      else f.validate.mockRejectedValue(new Error("Registry predecessor changed."));
      if (variant !== "API rejection") f.validate.mockResolvedValue(value);
      await expect(submitRegistryTransaction(f.input)).rejects.toThrow();
      expect(f.signTx).not.toHaveBeenCalled();
      expect(f.submit).not.toHaveBeenCalled();
    });
  }

  it("does not submit after wallet rejection and rejects mismatched submitted hashes", async () => {
    const f = fixture();
    f.signTx.mockRejectedValueOnce(new Error("User declined."));
    await expect(submitRegistryTransaction(f.input)).rejects.toThrow("User declined.");
    expect(f.submit).not.toHaveBeenCalled();
    f.submit.mockResolvedValueOnce({ txHash: "2".repeat(64) });
    await expect(submitRegistryTransaction(f.input)).rejects.toThrow(/body hash changed/);
  });
});


describe("registry signed submission recovery",()=>{
 it("survives a lost response and checks the original hash without another wallet call",async()=>{
  const f=fixture();f.submit.mockRejectedValueOnce(new Error("response lost"));
  f.input.transactionStatus=vi.fn(async()=>({confirmed:false}));
  expect(await submitRegistryTransaction(f.input)).toEqual({txHash:hash,pending:true});
  expect(await submitRegistryTransaction(f.input)).toEqual({txHash:hash,pending:true});
  f.input.transactionStatus=vi.fn(async()=>({confirmed:true}));
  expect(await submitRegistryTransaction(f.input)).toEqual({txHash:hash});
  expect(f.signTx).toHaveBeenCalledTimes(1);expect(f.submit).toHaveBeenCalledTimes(1);expect(f.validate).toHaveBeenCalledTimes(1);
  expect(f.input.transactionStatus).toHaveBeenCalledWith(hash);
 });
});

it("rejects another valid ladder fee when it differs from the exact reviewed fee",async()=>{
 const f=fixture({action:"transfer",policyId:"aa".repeat(28),newOwnerAddress:SERVICE_ADDRESS});
 f.validate.mockResolvedValue(validation("4000000"));
 await expect(submitRegistryTransaction(f.input)).rejects.toThrow("reviewed browser transaction");
 expect(f.signTx).not.toHaveBeenCalled();
});
