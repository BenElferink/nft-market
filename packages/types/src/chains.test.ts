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
  it("defaults unset listings to Cardano and reserves other UTXO desks", () => {
    expect(DEFAULT_CHAIN).toBe("cardano");
    expect(chainLabel(undefined)).toBe("Cardano");
    expect(CHAIN_LABEL.bitcoin).toBe("Bitcoin");
    expect(CHAIN_LABEL.dogecoin).toBe("Dogecoin");
    expect(CHAIN_TONE.cardano).toBe("cardano");
    expect(CHAIN_TONE.bitcoin).toBe("bitcoin");
    expect(CHAIN_TONE.dogecoin).toBe("dogecoin");
    expect(CHAIN_CURRENCY_SYMBOL.cardano).toBe("₳");
    expect(CHAIN_CURRENCY_SYMBOL.bitcoin).toBe("₿");
    expect(CHAIN_CURRENCY_SYMBOL.dogecoin).toBe("Ð");
    expect(chainCurrencySymbol(undefined)).toBe("₳");
    expect(chainCurrencySymbol("bitcoin")).toBe("₿");
    expect(chainCurrencySymbol("dogecoin")).toBe("Ð");
    expect(resolveChain(undefined)).toBe("cardano");
    expect(parseChainParam("bitcoin")).toBe("bitcoin");
    expect(parseChainParam("dogecoin")).toBe("dogecoin");
    expect(parseChainParam("nope")).toBeUndefined();
    expect(parseChainParam(undefined)).toBeUndefined();
    expect(isChainLive("cardano")).toBe(true);
    expect(isChainLive("bitcoin")).toBe(false);
    expect(parseLiveChainParam("cardano")).toBe("cardano");
    expect(parseLiveChainParam("bitcoin")).toBeUndefined();
    expect(matchesChain(undefined, undefined)).toBe(true);
    expect(matchesChain("bitcoin", undefined)).toBe(true);
    expect(matchesChain("bitcoin", "cardano")).toBe(false);
    expect(matchesChain(undefined, "cardano")).toBe(true);
    expect(matchesChain("dogecoin", "dogecoin")).toBe(true);
    expect(chainFromAddress("addr1q9p9yq4lz8")).toBe("cardano");
    expect(chainFromAddress("addr_test1qz0")).toBe("cardano");
    expect(chainFromAddress("stake1u9abc")).toBe("cardano");
    expect(chainFromAddress("DdzFF123")).toBe("cardano");
    expect(chainFromAddress("bc1qaggro")).toBe("bitcoin");
    expect(chainFromAddress("DAggro")).toBe("dogecoin");
    expect(chainFromAddress("")).toBe("cardano");
  });
});
