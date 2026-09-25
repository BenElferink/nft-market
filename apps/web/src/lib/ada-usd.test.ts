import { describe, expect, it } from "vitest";
import { asUsdPerAda, readCoinbaseAdaUsd, readCoingeckoAdaUsd } from "./ada-usd";

describe("ADA/USD quote parsers", () => {
  it("accepts a live-looking rate and rejects junk", () => {
    expect(asUsdPerAda(0.42)).toBe(0.42);
    expect(asUsdPerAda("0.5")).toBe(0.5);
    expect(asUsdPerAda(0)).toBeNull();
    expect(asUsdPerAda(-1)).toBeNull();
    expect(asUsdPerAda(5000)).toBeNull();
  });

  it("reads CoinGecko and Coinbase payloads", () => {
    expect(readCoingeckoAdaUsd({ cardano: { usd: 0.37 } })).toBe(0.37);
    expect(readCoinbaseAdaUsd({ data: { amount: "0.41" } })).toBe(0.41);
    expect(readCoingeckoAdaUsd({})).toBeNull();
    expect(readCoinbaseAdaUsd({ data: {} })).toBeNull();
  });
});
