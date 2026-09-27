import { describe, expect, it } from "vitest";
import { chainIndexerReady, readyIndexerChains } from "./chain-index.ts";

describe("chain indexer ports", () => {
  it("only treats Cardano as ready until another UTXO port exists", () => {
    expect(readyIndexerChains().every((chain) => chain === "cardano")).toBe(true);
    expect(chainIndexerReady("bitcoin")).toBe(false);
    expect(chainIndexerReady("dogecoin")).toBe(false);
  });
});
