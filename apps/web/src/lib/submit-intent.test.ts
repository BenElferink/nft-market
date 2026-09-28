import { describe, expect, it } from "vitest";
import { evaluateSubmit } from "./submit-intent";
import type { TxIntent } from "@aggro/types";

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
        address:
          "addr1q9p9yq4lz834729chxsdwa7utfp5wr754zkn6hltxz42m594guty04nldwlxnhw8xcgd5pndaaqzzu5qzyvnc8tlgdsqtazkyh",
        networkId: 1,
        appNetwork: "mainnet",
      }),
    ).toEqual({ status: "need-wallet" });
  });

  it("rejects a mainnet wallet on preview", async () => {
    const result = await evaluateSubmit({
      intent,
      connected: true,
      address:
        "addr1q9p9yq4lz834729chxsdwa7utfp5wr754zkn6hltxz42m594guty04nldwlxnhw8xcgd5pndaaqzzu5qzyvnc8tlgdsqtazkyh",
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
          submitSigned: async () => ({ hash: "22".repeat(32) }),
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
