import { describe, expect, it } from "vitest";
import { formatTokenAmount, parseTokenAmount, tokenDecimalsOrDefault } from "./token-amount.ts";

describe("tokenDecimalsOrDefault", () => {
  it("defaults missing or invalid decimals to 0", () => {
    expect(tokenDecimalsOrDefault(undefined)).toBe(0);
    expect(tokenDecimalsOrDefault(null)).toBe(0);
    expect(tokenDecimalsOrDefault(-1)).toBe(0);
    expect(tokenDecimalsOrDefault(1.5)).toBe(1);
  });
});

describe("formatTokenAmount", () => {
  it("formats whole and fractional token amounts", () => {
    expect(formatTokenAmount("1000000000", 6)).toBe("1000");
    expect(formatTokenAmount("1500000", 6)).toBe("1.5");
    expect(formatTokenAmount("1", 0)).toBe("1");
    expect(formatTokenAmount(0n, 6)).toBe("0");
  });
});

describe("parseTokenAmount", () => {
  it("parses human amounts back to chain integers", () => {
    expect(parseTokenAmount("1000", 6)).toBe("1000000000");
    expect(parseTokenAmount("1.5", 6)).toBe("1500000");
    expect(parseTokenAmount("0", 6)).toBe("0");
  });
});
