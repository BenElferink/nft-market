import { describe, expect, it } from "vitest";
import {
  blockfrostProjectId,
  inferWalletNetwork,
  readAppNetwork,
  walletMatchesApp,
  walletNetworkError,
} from "./network.ts";

describe("app network", () => {
  it("defaults to preview", () => {
    expect(readAppNetwork()).toBe("preview");
    expect(readAppNetwork("nope")).toBe("preview");
    expect(readAppNetwork("mainnet")).toBe("mainnet");
  });
});

describe("blockfrost project id", () => {
  const env = {
    BLOCKFROST_PROJECT_ID_PREVIEW: "preview-key",
    BLOCKFROST_PROJECT_ID_MAINNET: "mainnet-key",
    BLOCKFROST_PROJECT_ID_PREPROD: "preprod-key",
    BLOCKFROST_PROJECT_ID: "generic-key",
    NEXT_PUBLIC_BLOCKFROST_PROJECT_ID: "public-key",
  };

  it("picks the key that matches the app network, not whichever is listed first", () => {
    expect(blockfrostProjectId("mainnet", env)).toBe("mainnet-key");
    expect(blockfrostProjectId("preview", env)).toBe("preview-key");
    expect(blockfrostProjectId("preprod", env)).toBe("preprod-key");
  });

  it("falls back to generic then public ids", () => {
    expect(blockfrostProjectId("mainnet", { NEXT_PUBLIC_BLOCKFROST_PROJECT_ID: "public-key" })).toBe(
      "public-key",
    );
    expect(
      blockfrostProjectId("mainnet", {
        BLOCKFROST_PROJECT_ID: "generic-key",
        NEXT_PUBLIC_BLOCKFROST_PROJECT_ID: "public-key",
      }),
    ).toBe("generic-key");
    expect(blockfrostProjectId("mainnet", {})).toBeUndefined();
  });
});

describe("wallet network", () => {
  it("reads mainnet from addr1", () => {
    expect(inferWalletNetwork("addr1q9p9yq4lz834729chxsdwa7utfp5wr754zkn6hltxz42m594guty04nldwlxnhw8xcgd5pndaaqzzu5qzyvnc8tlgdsqtazkyh")).toBe(
      "mainnet",
    );
  });

  it("reads testnet from addr_test1 even if CIP-30 is missing", () => {
    expect(inferWalletNetwork("addr_test1qz0", null)).toBe("testnet");
  });

  it("falls back to CIP-30 network id", () => {
    expect(inferWalletNetwork(null, 1)).toBe("mainnet");
    expect(inferWalletNetwork("", 0)).toBe("testnet");
  });

  it("accepts any test wallet on preview", () => {
    expect(walletMatchesApp("testnet", "preview")).toBe(true);
    expect(walletMatchesApp("preview", "preview")).toBe(true);
    expect(walletMatchesApp("mainnet", "preview")).toBe(false);
    expect(walletMatchesApp("testnet", "mainnet")).toBe(false);
  });

  it("explains a mainnet wallet on preview", () => {
    expect(walletNetworkError("mainnet", "preview")).toMatch(/preview/i);
    expect(walletNetworkError("mainnet", "preview")).toMatch(/mainnet/i);
    expect(walletNetworkError("testnet", "preview")).toBeNull();
  });

  it("trusts the bech32 prefix over a conflicting CIP-30 id", () => {
    expect(
      inferWalletNetwork(
        "addr1q9p9yq4lz834729chxsdwa7utfp5wr754zkn6hltxz42m594guty04nldwlxnhw8xcgd5pndaaqzzu5qzyvnc8tlgdsqtazkyh",
        0,
      ),
    ).toBe("mainnet");
  });

  it("accepts test wallets on preprod and preview, never on mainnet", () => {
    expect(walletMatchesApp("testnet", "preprod")).toBe(true);
    expect(walletMatchesApp("unknown", "preview")).toBe(false);
    expect(walletNetworkError("unknown", "preview")).toMatch(/could not detect/i);
    expect(walletNetworkError("testnet", "mainnet")).toMatch(/mainnet/i);
  });
});
