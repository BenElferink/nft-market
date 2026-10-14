import { SERVICE_ADDRESS } from "@aggro/types";
import { describe, expect, it } from "vitest";
import {
  inferWalletNetwork,
  readAppNetwork,
  walletMatchesApp,
  walletNetworkError,
} from "./network.ts";

describe("app network", () => {
  it("refuses an unset or invalid network", () => {
    const previous = process.env.NEXT_PUBLIC_NETWORK;
    delete process.env.NEXT_PUBLIC_NETWORK;
    expect(() => readAppNetwork()).toThrow(/Set NEXT_PUBLIC_NETWORK/);
    expect(() => readAppNetwork("nope")).toThrow(/Set NEXT_PUBLIC_NETWORK/);
    expect(readAppNetwork("mainnet")).toBe("mainnet");
    if (previous === undefined) delete process.env.NEXT_PUBLIC_NETWORK;
    else process.env.NEXT_PUBLIC_NETWORK = previous;
  });

  it("uses NEXT_PUBLIC_NETWORK when the caller does not pass one", () => {
    const previous = process.env.NEXT_PUBLIC_NETWORK;
    process.env.NEXT_PUBLIC_NETWORK = "mainnet";
    expect(readAppNetwork()).toBe("mainnet");
    if (previous === undefined) delete process.env.NEXT_PUBLIC_NETWORK;
    else process.env.NEXT_PUBLIC_NETWORK = previous;
  });
});

describe("wallet network", () => {
  it("reads mainnet from addr1", () => {
    expect(inferWalletNetwork(SERVICE_ADDRESS)).toBe("mainnet");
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
    expect(inferWalletNetwork(SERVICE_ADDRESS, 0)).toBe("mainnet");
  });

  it("accepts test wallets on preprod and preview, never on mainnet", () => {
    expect(walletMatchesApp("testnet", "preprod")).toBe(true);
    expect(walletMatchesApp("unknown", "preview")).toBe(false);
    expect(walletNetworkError("unknown", "preview")).toMatch(/could not detect/i);
    expect(walletNetworkError("testnet", "mainnet")).toMatch(/mainnet/i);
  });
});
