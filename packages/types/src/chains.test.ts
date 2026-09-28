import { describe, expect, it } from "vitest";
import {
  CHAIN_CURRENCY_SYMBOL,
  CHAIN_LABEL,
  CHAIN_TONE,
  DEFAULT_CHAIN,
  chainCurrencySymbol,
  chainLabel,
  isChainLive,
  matchesChain,
  parseChainParam,
  parseLiveChainParam,
  resolveChain,
  chainFromAddress,
} from "./chains.ts";

describe("chains", () => {
  it("defaults unset listings to Cardano and reserves Midnight", () => {
    expect(DEFAULT_CHAIN).toBe("cardano");
    expect(chainLabel(undefined)).toBe("Cardano");
    expect(CHAIN_LABEL.midnight).toBe("Midnight");
    expect(CHAIN_TONE.cardano).toBe("cardano");
    expect(CHAIN_TONE.midnight).toBe("midnight");
    expect(CHAIN_CURRENCY_SYMBOL.cardano).toBe("₳");
    expect(CHAIN_CURRENCY_SYMBOL.midnight).toBe("◆");
    expect(chainCurrencySymbol(undefined)).toBe("₳");
    expect(chainCurrencySymbol("midnight")).toBe("◆");
    expect(resolveChain(undefined)).toBe("cardano");
    expect(parseChainParam("midnight")).toBe("midnight");
    expect(parseChainParam("nope")).toBeUndefined();
    expect(parseChainParam(undefined)).toBeUndefined();
    expect(isChainLive("cardano")).toBe(true);
    expect(isChainLive("midnight")).toBe(false);
    expect(parseLiveChainParam("cardano")).toBe("cardano");
    expect(parseLiveChainParam("midnight")).toBeUndefined();
    expect(matchesChain(undefined, undefined)).toBe(true);
    expect(matchesChain("midnight", undefined)).toBe(true);
    expect(matchesChain("midnight", "cardano")).toBe(false);
    expect(matchesChain(undefined, "cardano")).toBe(true);
    expect(matchesChain("midnight", "midnight")).toBe(true);
    expect(chainFromAddress("addr1q9p9yq4lz8")).toBe("cardano");
    expect(chainFromAddress("addr_test1qz0")).toBe("cardano");
    expect(chainFromAddress("stake1u9abc")).toBe("cardano");
    expect(chainFromAddress("DdzFF123")).toBe("cardano");
    expect(chainFromAddress("bc1qaggro")).toBe("cardano");
    expect(chainFromAddress("DAggro")).toBe("cardano");
    expect(chainFromAddress("")).toBe("cardano");
  });
});
