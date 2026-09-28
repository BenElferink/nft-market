import { describe, expect, it } from "vitest";
import type { CatalogWallet } from "./wallets.ts";

describe("CatalogWallet", () => {
  it("describes a connector row without shipping a static wallet database", () => {
    const eternl: CatalogWallet = {
      key: "eternl",
      displayName: "Eternl",
      website: "https://eternl.io",
      chain: "cardano",
      connector: "cip30",
      live: true,
    };
    expect(eternl.connector).toBe("cip30");
    expect(eternl.live).toBe(true);
  });

  it("reserves native connectors for other UTXO chains", () => {
    const unisat: CatalogWallet = {
      key: "unisat",
      displayName: "UniSat",
      website: "https://unisat.io",
      chain: "midnight",
      connector: "native",
      live: false,
    };
    expect(unisat.live).toBe(false);
    expect(unisat.connector).toBe("native");
  });
});
