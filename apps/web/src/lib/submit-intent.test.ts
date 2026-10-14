import { SERVICE_ADDRESS, type TxIntent } from "@aggro/types";
import { describe, expect, it, vi } from "vitest";
import type { Validation } from "@aggro/api";
import { evaluateSubmit } from "./submit-intent";

const intent: TxIntent = {
  kind: "buy",
  venue: "aggro",
  description: "Buy Hero",
  aggroService: true,
  payouts: [],
  notes: [],
};

describe("evaluateSubmit", () => {
  it("asks a guest to connect even if a mainnet address is sitting on the form", async () => {
    expect(
      await evaluateSubmit({
        intent,
        connected: false,
        address: SERVICE_ADDRESS,
        networkId: 1,
        appNetwork: "mainnet",
      }),
    ).toEqual({ status: "need-wallet" });
  });

  it("rejects a mainnet wallet on preview", async () => {
    const result = await evaluateSubmit({
      intent,
      connected: true,
      address: SERVICE_ADDRESS,
      networkId: 1,
      appNetwork: "preview",
    });
    expect(result.status).toBe("error");
    expect(result.status === "error" && result.message).toMatch(/preview/i);
    expect(result.status === "error" && result.message).toMatch(/mainnet/i);
  });

  it("needs a CIP-30 sign API after the network matches", async () => {
    const result = await evaluateSubmit({
      intent,
      connected: true,
      address: "addr_test1qz0",
      networkId: 0,
      appNetwork: "preview",
    });
    expect(result.status).toBe("error");
    expect(result.status === "error" && result.message).toMatch(/cannot sign/i);
  });

  it("signs list/buy/offer when Evolution build and CIP-30 are injected", async () => {
    for (const kind of ["buy", "list", "offer"] as const) {
      const result = await evaluateSubmit({
        intent: { ...intent, kind },
        connected: true,
        address: "addr_test1qz0",
        networkId: 0,
        appNetwork: "preview",
        walletApi: {
          signTx: async () => "aabb",
        },
        hooks: {
          buildUnsigned: async () => ({ cbor: "deadbeef", hash: "11".repeat(32) }),
          validateUnsigned: async () => validValidation(),
          submitSigned: async () => ({ hash: "11".repeat(32) }),
        },
      });
      expect(result).toMatchObject({ status: "ok" });
      expect(result.status === "ok" && result.message).toMatch(/submitted/i);
    }
  });

  it("rejects a preview wallet on mainnet", async () => {
    const result = await evaluateSubmit({
      intent,
      connected: true,
      address: "addr_test1qz0",
      networkId: 0,
      appNetwork: "mainnet",
    });
    expect(result.status).toBe("error");
    expect(result.status === "error" && result.message).toMatch(/mainnet/i);
  });

  it("rejects an undetectable wallet network", async () => {
    const result = await evaluateSubmit({
      intent,
      connected: true,
      address: "not-an-address",
      networkId: null,
      appNetwork: "preview",
    });
    expect(result.status).toBe("error");
    expect(result.status === "error" && result.message).toMatch(
      /could not detect/i,
    );
  });

  it("refuses to sign a non-Cardano UTXO intent with CIP-30", async () => {
    const result = await evaluateSubmit({
      intent: { ...intent, chain: "midnight" },
      connected: true,
      address: "addr_test1qz0",
      networkId: 0,
      appNetwork: "preview",
    });
    expect(result.status).toBe("error");
    expect(result.status === "error" && result.message).toMatch(/native/i);
    expect(result.status === "error" && result.message).toMatch(/cannot sign/i);
  });
});

function validValidation(): Validation { return { bodyHash: "11".repeat(32), expiresAtSlot: "400", requiredKeys: ["aa".repeat(28)], confirmation: { serviceLovelace: "0", sellerLovelace: "0", royaltyLovelace: "0", nftDepositLovelace: "0", askLovelace: "0", bidLovelace: "0" } }; }
function submitFixture() {
 const signTx = vi.fn(async () => "aabb"), submitSigned = vi.fn(async () => ({ hash: "11".repeat(32) })), validateUnsigned = vi.fn(async () => validValidation());
 return { signTx, submitSigned, validateUnsigned, opts: { intent, connected: true, address: SERVICE_ADDRESS, networkId: 1 as const, appNetwork: "mainnet" as const, walletApi: { signTx }, hooks: { buildUnsigned: async () => ({ cbor: "deadbeef", hash: "11".repeat(32) }), validateUnsigned, submitSigned } } };
}
describe("browser validation before CIP-30 signing", () => {
 it("validates the exact unsigned request before opening wallet signing", async () => {
  const f = submitFixture(); const order: string[] = []; f.validateUnsigned.mockImplementation(async () => { order.push("validate"); return validValidation(); }); f.signTx.mockImplementation(async () => { order.push("sign"); return "aabb"; }); f.submitSigned.mockImplementation(async () => { order.push("submit"); return { hash: "11".repeat(32) }; });
  expect((await evaluateSubmit(f.opts)).status).toBe("ok"); expect(order).toEqual(["validate", "sign", "submit"]); expect(f.validateUnsigned).toHaveBeenCalledWith(expect.objectContaining({ cbor: "deadbeef", bodyHash: "11".repeat(32), intent, wallet: expect.objectContaining({ changeAddress: SERVICE_ADDRESS }) })); expect(f.signTx).toHaveBeenCalledWith("deadbeef", true); expect(f.submitSigned).toHaveBeenCalledWith(expect.objectContaining({ unsignedCbor: "deadbeef", witnessCbor: "aabb", request: expect.objectContaining({ bodyHash: "11".repeat(32) }) }));
 });
 for (const mismatch of ["body hash", "service", "seller", "royalty", "NFT deposit", "expiry", "required keys"] as const) it(`rejects ${mismatch} mismatch before wallet signing`, async () => {
  const f = submitFixture(); const result = validValidation(); if (mismatch === "body hash") result.bodyHash = "22".repeat(32); else if (mismatch === "service") result.confirmation.serviceLovelace = "1"; else if (mismatch === "seller") result.confirmation.sellerLovelace = "1"; else if (mismatch === "royalty") result.confirmation.royaltyLovelace = "1"; else if (mismatch === "NFT deposit") result.confirmation.nftDepositLovelace = "1"; else if (mismatch === "expiry") result.expiresAtSlot = "invalid"; else result.requiredKeys = []; f.validateUnsigned.mockResolvedValue(result);
  expect((await evaluateSubmit(f.opts)).status).toBe("error"); expect(f.signTx).not.toHaveBeenCalled(); expect(f.submitSigned).not.toHaveBeenCalled();
 });
 it("does not sign after API validation rejection or stale expiry", async () => { const f = submitFixture(); f.validateUnsigned.mockRejectedValue(new Error("transaction expired")); expect(await evaluateSubmit(f.opts)).toEqual({ status: "error", message: "transaction expired" }); expect(f.signTx).not.toHaveBeenCalled(); });
 it("reports submit-time expiry after validation/signing without claiming submission", async () => { const f = submitFixture(); f.submitSigned.mockRejectedValue(new Error("transaction expired")); expect(await evaluateSubmit(f.opts)).toEqual({ status: "error", message: "transaction expired" }); expect(f.signTx).toHaveBeenCalledTimes(1); expect(f.submitSigned).toHaveBeenCalledTimes(1); });
 it("reports wallet rejection without submitting", async () => { const f = submitFixture(); f.signTx.mockRejectedValue(new Error("user rejected")); expect(await evaluateSubmit(f.opts)).toEqual({ status: "error", message: "user rejected" }); expect(f.submitSigned).not.toHaveBeenCalled(); });
});

import { publicAPI } from "./public-api";
describe("default public API submission boundary", () => {
 it("sends unsigned CBOR, validated intent and key witnesses then verifies submitted body hash", async () => {
  const f = submitFixture(); const validate = vi.spyOn(publicAPI, "validateTransaction").mockResolvedValue(validValidation()), submit = vi.spyOn(publicAPI, "submitTransaction").mockResolvedValue({ txHash: "11".repeat(32) });
  try {
   expect((await evaluateSubmit({ ...f.opts, hooks: { buildUnsigned: f.opts.hooks.buildUnsigned } })).status).toBe("ok");
   expect(validate).toHaveBeenCalledWith({ body: expect.objectContaining({ cbor: "deadbeef", bodyHash: "11".repeat(32) }) }); expect(submit).toHaveBeenCalledWith({ body: expect.objectContaining({ cbor: "deadbeef", witnesses: "aabb", bodyHash: "11".repeat(32), intent }) });
  } finally { validate.mockRestore(); submit.mockRestore(); }
 });
 it("reports a submitted hash mismatch and never claims success", async () => {
  const f = submitFixture(); const validate = vi.spyOn(publicAPI, "validateTransaction").mockResolvedValue(validValidation()), submit = vi.spyOn(publicAPI, "submitTransaction").mockResolvedValue({ txHash: "22".repeat(32) });
  try { expect(await evaluateSubmit({ ...f.opts, hooks: { buildUnsigned: f.opts.hooks.buildUnsigned } })).toEqual({ status: "error", message: "Submitted transaction body hash changed." }); } finally { validate.mockRestore(); submit.mockRestore(); }
 });
});
